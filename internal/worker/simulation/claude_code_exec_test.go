package simulation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
)

// fakeClaudeToken is the OAuth token the fake CLI's environment carries.
const fakeClaudeToken = "tok-secret-123"

// fakeClaudeSuccess is the json result the recording fake prints.
const fakeClaudeSuccess = `{"type":"result","subtype":"success","is_error":false,"result":"done","num_turns":2,"total_cost_usd":0.5,"usage":{"input_tokens":7,"output_tokens":3}}`

// Bounds of the polling loops that wait for the fake CLI's processes.
const (
	fakeClaudePollAttempts = 500
	fakeClaudePollInterval = 10 * time.Millisecond
)

// fakeClaude writes body as an executable /bin/sh script and returns a
// runner for it whose environment carries recordDir as TMPDIR: TMPDIR is
// one of the few variables claudeCodeEnv lets through, so it is how the
// script learns where to record what it saw.
func fakeClaude(t *testing.T, body string) (ExecClaudeCodeRunner, string) {
	t.Helper()
	dir := t.TempDir()
	recordDir := filepath.Join(dir, "record")
	require.NoError(t, os.Mkdir(recordDir, 0o700))
	bin := filepath.Join(dir, "claude")
	writeExecutable(t, bin, "#!/bin/sh\n"+body)
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"TMPDIR=" + recordDir,
		claudeCodeCredentialEnv + "=" + fakeClaudeToken,
		"PUCKDB_SECRET=db-password",
	}
	return ExecClaudeCodeRunner{Binary: bin, Environ: func() []string { return env }}, recordDir
}

// writeExecutable writes an executable file holding syscall.ForkLock for
// reading, as the standard library does around creating a descriptor; a fork
// (os/exec) holds it for writing. Otherwise a parallel test forking while the file
// is still open for writing would leak the descriptor into its child, and
// executing the file would then fail with ETXTBSY ("text file busy") until
// that child execs (golang/go#22315).
func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o700))
}

// recordingScript records argv (one per line), cwd, its listing, stdin,
// env, the mcp config's path, mode and content, then prints a success.
const recordingScript = `rec="$TMPDIR"
printf '%s\n' "$@" > "$rec/argv"
pwd > "$rec/cwd"
ls -A > "$rec/ls"
cat > "$rec/stdin"
env > "$rec/env"
prev=""
for a in "$@"; do
  if [ "$prev" = "--mcp-config" ]; then
    echo "$a" > "$rec/mcppath"; stat -c %a "$a" > "$rec/mode"; cp "$a" "$rec/mcp"
  fi
  prev="$a"
done
echo '` + fakeClaudeSuccess + `'
`

func readRecord(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(b)
}

func fakeRequest() ClaudeCodeRequest {
	return ClaudeCodeRequest{
		Model: "sonnet", SystemPrompt: "sys", Prompt: "pick a player\nnow",
		MCPConfig:    []byte(`{"mcpServers":{}}`),
		AllowedTools: []string{"mcp__sim__a", "mcp__sim__b"},
		MaxTurns:     5, MaxBudgetUSD: 2,
	}
}

func TestExecClaudeCodeRunnerRunsTheCLI(t *testing.T) {
	t.Parallel()
	runner, rec := fakeClaude(t, recordingScript)
	req := fakeRequest()
	res, err := runner.Run(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "done", res.Text)
	assert.Equal(t, 2, res.NumTurns)

	mcpPath := strings.TrimSpace(readRecord(t, rec, "mcppath"))
	wantArgs := strings.Join(claudeCodeArgs(req, mcpPath), "\n") + "\n"
	assert.Equal(t, wantArgs, readRecord(t, rec, "argv"))
	assert.Equal(t, filepath.Join(filepath.Dir(mcpPath), "work")+"\n", readRecord(t, rec, "cwd"))
	assert.Equal(t, "", readRecord(t, rec, "ls"), "the working directory is empty")
	assert.Equal(t, req.Prompt, readRecord(t, rec, "stdin"))
	assert.Equal(t, "600\n", readRecord(t, rec, "mode"))
	assert.Equal(t, string(req.MCPConfig), readRecord(t, rec, "mcp"))

	env := readRecord(t, rec, "env")
	assert.Contains(t, env, claudeCodeCredentialEnv+"="+fakeClaudeToken+"\n")
	assert.Contains(t, env, "DISABLE_AUTOUPDATER=1\n")
	assert.Contains(t, env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1\n")
	assert.NotContains(t, env, "PUCKDB_SECRET")

	_, statErr := os.Stat(filepath.Dir(mcpPath))
	assert.True(t, os.IsNotExist(statErr), "the temp root is removed after the run")
}

func TestExecClaudeCodeRunnerReturnsTheRunErrorOfAFailedExit(t *testing.T) {
	t.Parallel()
	runner, _ := fakeClaude(t, "echo '"+notLoggedInOutput+"'\nexit 1\n")
	res, err := runner.Run(context.Background(), fakeRequest())
	var runErr *ClaudeCodeRunError
	require.ErrorAs(t, err, &runErr)
	assert.Equal(t, "Not logged in · Please run /login", runErr.Detail)
	assert.Equal(t, 1, res.NumTurns)
}

func TestExecClaudeCodeRunnerRedactsTheTokenFromStderr(t *testing.T) {
	t.Parallel()
	runner, _ := fakeClaude(t, "echo garbage\necho \"bad token $"+claudeCodeCredentialEnv+"\" >&2\nexit 2\n")
	res, err := runner.Run(context.Background(), fakeRequest())
	require.EqualError(t, err, "claude code exited: exit status 2; stderr: bad token [redacted]\n")
	assert.Equal(t, ClaudeCodeResult{}, res)
}

func TestExecClaudeCodeRunnerUnparsableSuccessfulExit(t *testing.T) {
	t.Parallel()
	runner, _ := fakeClaude(t, "echo garbage\n")
	_, err := runner.Run(context.Background(), fakeRequest())
	require.ErrorContains(t, err, "claude code output: invalid character")
}

// processGone reports whether pid no longer runs: it does not exist, or
// it is a zombie nobody reaped yet (an orphan in a container whose init
// does not reap).
func processGone(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	return len(fields) > 0 && fields[0] == "Z"
}

// waitFor polls cond up to fakeClaudePollAttempts times.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for range fakeClaudePollAttempts {
		if cond() {
			return
		}
		time.Sleep(fakeClaudePollInterval)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestExecClaudeCodeRunnerKillsTheProcessGroupOnCancel(t *testing.T) {
	t.Parallel()
	runner, rec := fakeClaude(t, `sleep 1000 &
echo $! > "$TMPDIR/child"
echo $$ > "$TMPDIR/self"
touch "$TMPDIR/ready"
wait
`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx, fakeRequest())
		errCh <- err
	}()
	waitFor(t, "the fake CLI to start", func() bool {
		_, err := os.Stat(filepath.Join(rec, "ready"))
		return err == nil
	})
	cancel()
	select {
	case err := <-errCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(claudeCodeWaitDelay + time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	for _, name := range []string{"self", "child"} {
		pid, err := strconv.Atoi(strings.TrimSpace(readRecord(t, rec, name)))
		require.NoError(t, err)
		waitFor(t, name+" to die", func() bool { return processGone(pid) })
	}
}

func TestExecClaudeCodeRunnerTimesOut(t *testing.T) {
	t.Parallel()
	runner, _ := fakeClaude(t, "exec sleep 1000\n")
	req := fakeRequest()
	req.Timeout = 100 * time.Millisecond
	_, err := runner.Run(context.Background(), req)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestCappedBuffer(t *testing.T) {
	t.Parallel()
	head := &cappedBuffer{limit: 5}
	for _, p := range []string{"abc", "defg", "hij"} {
		n, err := head.Write([]byte(p))
		require.NoError(t, err)
		assert.Equal(t, len(p), n, "a write never fails short")
	}
	assert.Equal(t, "abcde", head.String())

	tail := &cappedBuffer{limit: 5, keepTail: true}
	for _, p := range []string{"abc", "defg", "hij"} {
		_, _ = tail.Write([]byte(p))
	}
	assert.Equal(t, "fghij", tail.String())
}

func TestClaudeCodeEnv(t *testing.T) {
	t.Parallel()
	got := claudeCodeEnv([]string{
		"PATH=/bin", "HOME=/home/x", "PUCKDB_PG_URL=postgres://secret", "PUCKDB_ANTHROPIC_API_KEY=k",
		claudeCodeCredentialEnv + "=tok", "malformed", "https_proxy=http://p",
	})
	assert.Equal(t, []string{
		"PATH=/bin", "HOME=/home/x", claudeCodeCredentialEnv + "=tok", "https_proxy=http://p",
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	}, got)
}

func TestRedactCredential(t *testing.T) {
	t.Parallel()
	env := []string{"HOME=/h", claudeCodeCredentialEnv + "=tok"}
	assert.Equal(t, "a [redacted] b [redacted]", redactCredential("a tok b tok", env))
	assert.Equal(t, "a tok", redactCredential("a tok", []string{claudeCodeCredentialEnv + "="}), "an empty token redacts nothing")
	assert.Equal(t, "/h stays", redactCredential("/h stays", env))
}

// heartbeatTestTimeout bounds the fake CLI's wait for the first heartbeat,
// so a runner that never heartbeats fails the test instead of hanging it.
const heartbeatTestTimeout = 10 * time.Second

// Inside an activity the runner heartbeats while the CLI runs: the fake
// CLI waits for the first heartbeat before it answers, so the run ends
// only once one was recorded.
func TestExecClaudeCodeRunnerHeartbeatsInsideAnActivity(t *testing.T) {
	t.Parallel()
	runner, rec := fakeClaude(t, `while [ ! -f "$TMPDIR/heartbeat" ]; do sleep 0.01; done
echo '`+fakeClaudeSuccess+`'
`)
	runner.HeartbeatInterval = 10 * time.Millisecond
	var heartbeats atomic.Int32
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.SetOnActivityHeartbeatListener(func(*activity.Info, converter.EncodedValues) {
		if heartbeats.Add(1) == 1 {
			assert.NoError(t, os.WriteFile(filepath.Join(rec, "heartbeat"), nil, 0o600))
		}
	})
	run := func(ctx context.Context) (string, error) {
		req := fakeRequest()
		req.Timeout = heartbeatTestTimeout
		res, err := runner.Run(ctx, req)
		return res.Text, err
	}
	env.RegisterActivity(run)

	val, err := env.ExecuteActivity(run)
	require.NoError(t, err)
	var text string
	require.NoError(t, val.Get(&text))
	assert.Equal(t, "done", text)
	assert.Positive(t, heartbeats.Load())
}
