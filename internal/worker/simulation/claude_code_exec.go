package simulation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.temporal.io/sdk/activity"
)

// ClaudeCodeRunner runs one `claude -p` turn. ExecClaudeCodeRunner runs
// the real CLI; tests use a fake that drives the turn's MCP server.
type ClaudeCodeRunner interface {
	Run(ctx context.Context, req ClaudeCodeRequest) (ClaudeCodeResult, error)
}

// DefaultClaudeCodeBinary is the CLI ExecClaudeCodeRunner runs, looked up
// in PATH.
const DefaultClaudeCodeBinary = "claude"

// DefaultClaudeCodeHeartbeatInterval is how often a running turn
// heartbeats its activity; well inside claudeCodeHeartbeatTimeout.
const DefaultClaudeCodeHeartbeatInterval = 10 * time.Second

// claudeCodeWaitDelay is how long Wait waits for the output pipes after
// the process group is killed.
const claudeCodeWaitDelay = 5 * time.Second

// maxClaudeCodeStdoutBytes bounds the json result read from the CLI.
const maxClaudeCodeStdoutBytes = 4 << 20

// maxClaudeCodeStderrBytes bounds the stderr kept for an error message.
const maxClaudeCodeStderrBytes = 2000

// claudeCodeCredentialEnv carries the subscription OAuth token.
const claudeCodeCredentialEnv = "CLAUDE_CODE_OAUTH_TOKEN"

// claudeCodeInheritedEnv are the only worker environment variables the
// CLI gets: what it needs to run and authenticate, nothing of the
// worker's own secrets (database, Redis, API keys).
var claudeCodeInheritedEnv = []string{
	"PATH", "HOME", "USER", "LANG", "LC_ALL", "TZ", "TMPDIR",
	claudeCodeCredentialEnv, "CLAUDE_CONFIG_DIR",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
	"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR",
}

// claudeCodeFixedEnv turns off what a one-shot sim turn does not need.
var claudeCodeFixedEnv = []string{
	"DISABLE_AUTOUPDATER=1",
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
}

// ExecClaudeCodeRunner runs the Claude Code CLI in an empty temporary
// working directory, prompt on stdin, in its own process group, which is
// killed when ctx ends or the request's timeout passes. Its zero value
// runs DefaultClaudeCodeBinary with only the allowlisted worker
// environment variables (claudeCodeInheritedEnv) plus claudeCodeFixedEnv.
type ExecClaudeCodeRunner struct {
	// Binary overrides DefaultClaudeCodeBinary.
	Binary string
	// Environ overrides os.Environ (tests).
	Environ func() []string
	// HeartbeatInterval overrides DefaultClaudeCodeHeartbeatInterval.
	HeartbeatInterval time.Duration
}

// Run implements ClaudeCodeRunner.
func (r ExecClaudeCodeRunner) Run(ctx context.Context, req ClaudeCodeRequest) (ClaudeCodeResult, error) {
	root, err := os.MkdirTemp("", "puckdb-claude-code-")
	if err != nil {
		return ClaudeCodeResult{}, fmt.Errorf("claude code temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(root) }()
	workDir, mcpPath, err := prepareClaudeCodeDir(root, req.MCPConfig)
	if err != nil {
		return ClaudeCodeResult{}, err
	}

	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	environ := r.environ()
	cmd := exec.CommandContext(ctx, r.binary(), claudeCodeArgs(req, mcpPath)...)
	cmd.Dir = workDir
	cmd.Env = claudeCodeEnv(environ)
	cmd.Stdin = strings.NewReader(req.Prompt)
	stdout := &cappedBuffer{limit: maxClaudeCodeStdoutBytes}
	stderr := &cappedBuffer{limit: maxClaudeCodeStderrBytes, keepTail: true}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killProcessGroup(cmd) }
	cmd.WaitDelay = claudeCodeWaitDelay

	if err := cmd.Start(); err != nil {
		return ClaudeCodeResult{}, fmt.Errorf("claude code start: %w", err)
	}
	stopHeartbeat := r.heartbeat(ctx)
	waitErr := cmd.Wait()
	stopHeartbeat()
	// The CLI may have left children in its group; never leave them
	// running past the turn.
	_ = killProcessGroup(cmd)

	if ctxErr := ctx.Err(); ctxErr != nil {
		return ClaudeCodeResult{}, fmt.Errorf("claude code run stopped: %w", ctxErr)
	}
	return claudeCodeRunResult(stdout.Bytes(), waitErr, redactCredential(stderr.String(), environ))
}

// prepareClaudeCodeDir makes the run's empty working directory and its
// private MCP config file (beside it, so the working directory stays
// empty) under root.
func prepareClaudeCodeDir(root string, mcpConfig []byte) (workDir, mcpPath string, err error) {
	workDir = filepath.Join(root, "work")
	if err := os.Mkdir(workDir, 0o700); err != nil {
		return "", "", fmt.Errorf("claude code work dir: %w", err)
	}
	mcpPath = filepath.Join(root, "mcp.json")
	if err := os.WriteFile(mcpPath, mcpConfig, 0o600); err != nil {
		return "", "", fmt.Errorf("claude code mcp config: %w", err)
	}
	return workDir, mcpPath, nil
}

// claudeCodeRunResult reads a finished run: its json result whatever the
// exit status (a failed run still reports what it billed); otherwise the
// exit error with the (redacted) stderr when the run exited non-zero,
// else the parse error.
func claudeCodeRunResult(stdout []byte, waitErr error, stderr string) (ClaudeCodeResult, error) {
	res, parseErr := parseClaudeCodeOutput(stdout)
	var runErr *ClaudeCodeRunError
	var limitErr *ClaudeCodeRateLimitError
	switch {
	case parseErr == nil, errors.As(parseErr, &runErr), errors.As(parseErr, &limitErr):
		return res, parseErr
	case waitErr != nil:
		return ClaudeCodeResult{}, fmt.Errorf("claude code exited: %w; stderr: %s", waitErr, stderr)
	default:
		return ClaudeCodeResult{}, parseErr
	}
}

func (r ExecClaudeCodeRunner) binary() string {
	if r.Binary != "" {
		return r.Binary
	}
	return DefaultClaudeCodeBinary
}

func (r ExecClaudeCodeRunner) environ() []string {
	if r.Environ != nil {
		return r.Environ()
	}
	return os.Environ()
}

// heartbeat records an activity heartbeat every interval until the
// returned stop is called; outside an activity it does nothing.
func (r ExecClaudeCodeRunner) heartbeat(ctx context.Context) (stop func()) {
	if !activity.IsActivity(ctx) {
		return func() {}
	}
	interval := r.HeartbeatInterval
	if interval <= 0 {
		interval = DefaultClaudeCodeHeartbeatInterval
	}
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				activity.RecordHeartbeat(ctx)
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// killProcessGroup kills the command's whole process group.
func killProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// claudeCodeEnv keeps claudeCodeInheritedEnv from environ and adds
// claudeCodeFixedEnv.
func claudeCodeEnv(environ []string) []string {
	keep := make(map[string]bool, len(claudeCodeInheritedEnv))
	for _, name := range claudeCodeInheritedEnv {
		keep[name] = true
	}
	var env []string
	for _, kv := range environ {
		name, _, ok := strings.Cut(kv, "=")
		if ok && keep[name] {
			env = append(env, kv)
		}
	}
	return append(env, claudeCodeFixedEnv...)
}

// redactCredential removes the OAuth token's value from s, so an error
// quoting the CLI's stderr never carries it.
func redactCredential(s string, environ []string) string {
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if ok && name == claudeCodeCredentialEnv && value != "" {
			s = strings.ReplaceAll(s, value, "[redacted]")
		}
	}
	return s
}

// cappedBuffer keeps at most limit bytes of what is written to it: the
// first ones, or with keepTail the last ones. Writes never fail, so the
// process is never blocked on a full pipe.
type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	keepTail bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.keepTail {
		b.buf.Write(p)
		if over := b.buf.Len() - b.limit; over > 0 {
			b.buf.Next(over)
		}
		return n, nil
	}
	if room := b.limit - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return n, nil
}

func (b *cappedBuffer) Bytes() []byte  { return b.buf.Bytes() }
func (b *cappedBuffer) String() string { return b.buf.String() }
