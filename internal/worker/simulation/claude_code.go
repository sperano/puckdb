package simulation

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/llm"
	"go.temporal.io/sdk/temporal"
)

// ProviderClaudeCode is the agent provider whose turns run the Claude Code
// CLI (`claude -p`) instead of an API client and agentloop.Run (wiki
// puckdb/simulation.md > "Claude Code agents"). Its turn activities run on
// TaskQueueSim, polled only by workers that have the `claude` binary.
const ProviderClaudeCode = "claude-code"

// claudeCodeMCPServerName is the name the per-turn MCP server has in the
// --mcp-config; Claude Code exposes its tools as mcp__<name>__<tool>.
const claudeCodeMCPServerName = "sim"

// claudeCodeToolPrefix prefixes every sim tool name as Claude Code sees it.
const claudeCodeToolPrefix = "mcp__" + claudeCodeMCPServerName + "__"

// MaxClaudeCodeTurnCostUSD is every claude-code turn's --max-budget-usd:
// a runaway turn stops there. The pool's cost cap is checked before each
// turn, as for every provider.
const MaxClaudeCodeTurnCostUSD = 2.0

// DefaultClaudeCodeTurnTimeout bounds one `claude -p` run when the agent
// sets no timeoutSeconds.
const DefaultClaudeCodeTurnTimeout = 10 * time.Minute

// MaxClaudeCodeTurnTimeout is the longest timeoutSeconds a claude-code
// agent may set (ValidateAgentTimeout): its run, with the turn's setup
// and commit around it, must end before the activity's
// claudeCodeActivityTimeout, or Temporal would cut it and retry it.
const MaxClaudeCodeTurnTimeout = 25 * time.Minute

// claudeCodeFinalReplyTurns is the model turn after the last tool round,
// added to the phase's round cap in --max-turns so the model can still
// reply in text after using every tool round (agentloop's cap counts only
// rounds that call tools).
const claudeCodeFinalReplyTurns = 1

// maxClaudeCodeModelLen bounds an agent's claude-code model name.
const maxClaudeCodeModelLen = 100

// claudeCodeModelPattern is a model alias (sonnet, opus) or a full model
// ID (claude-sonnet-5-5, claude-opus-5-5[1m]). It never starts with '-',
// so the value cannot be read as another CLI flag.
var claudeCodeModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-\[\]]*$`)

// ErrInvalidClaudeCodeModel marks a claude-code agent model the CLI must
// not be given.
var ErrInvalidClaudeCodeModel = errors.New("invalid claude-code model")

// ValidateClaudeCodeModel accepts a Claude Code model alias or full model
// ID: letters, digits, '.', '-', '_', '[' and ']', starting with a letter
// or digit, at most maxClaudeCodeModelLen bytes.
func ValidateClaudeCodeModel(model string) error {
	if len(model) > maxClaudeCodeModelLen || !claudeCodeModelPattern.MatchString(model) {
		return fmt.Errorf("%w: want a model alias such as sonnet or a full model ID (letters, digits, '.', '-', '_', '[', ']'; at most %d characters)",
			ErrInvalidClaudeCodeModel, maxClaudeCodeModelLen)
	}
	return nil
}

// isClaudeCodeProvider reports whether provider names ProviderClaudeCode.
func isClaudeCodeProvider(provider string) bool {
	return canonicalProviderName(provider) == ProviderClaudeCode
}

// ClaudeCodeRequest is one `claude -p` run: a whole turn.
type ClaudeCodeRequest struct {
	Model        string
	SystemPrompt string
	// Prompt goes to the process's stdin.
	Prompt string
	// MCPConfig is the --mcp-config JSON (the per-turn server, its URL
	// and bearer token); written to a private file, never to argv.
	MCPConfig []byte
	// AllowedTools are the full mcp__sim__<tool> names.
	AllowedTools []string
	MaxTurns     int
	MaxBudgetUSD float64
	Timeout      time.Duration
}

// claudeCodeArgs builds the argv after the binary name. mcpConfigPath is
// the private file holding req.MCPConfig.
func claudeCodeArgs(req ClaudeCodeRequest, mcpConfigPath string) []string {
	return []string{
		"-p",
		"--model", req.Model,
		"--tools", "",
		"--strict-mcp-config",
		"--mcp-config", mcpConfigPath,
		"--allowedTools", strings.Join(req.AllowedTools, ","),
		"--setting-sources", "",
		"--system-prompt", req.SystemPrompt,
		"--no-session-persistence",
		"--output-format", "json",
		"--max-turns", strconv.Itoa(req.MaxTurns),
		"--max-budget-usd", strconv.FormatFloat(req.MaxBudgetUSD, 'f', -1, 64),
	}
}

// ClaudeCodeResult is what one run reported (its --output-format json
// result object).
type ClaudeCodeResult struct {
	Text     string
	Usage    llm.Usage
	NumTurns int
	CostUSD  float64
	Duration time.Duration
	// Subtype is success, error_max_turns, error_max_budget_usd or
	// error_during_execution.
	Subtype string
}

// claudeCodeOutput is the subset of the CLI's json result we read.
type claudeCodeOutput struct {
	Type           string   `json:"type"`
	Subtype        string   `json:"subtype"`
	IsError        bool     `json:"is_error"`
	Result         string   `json:"result"`
	NumTurns       int      `json:"num_turns"`
	TotalCostUSD   float64  `json:"total_cost_usd"`
	DurationMs     int64    `json:"duration_ms"`
	APIErrorStatus *int     `json:"api_error_status"`
	TerminalReason string   `json:"terminal_reason"`
	Errors         []string `json:"errors"`
	Usage          struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

// Result subtypes that end a run at one of its caps: like agentloop's
// round cap, the turn keeps the tool calls it made.
const (
	claudeCodeSubtypeSuccess      = "success"
	claudeCodeSubtypeMaxTurns     = "error_max_turns"
	claudeCodeSubtypeMaxBudgetUSD = "error_max_budget_usd"
)

// httpStatusTooManyRequests is the API status of a rate-limited request.
const httpStatusTooManyRequests = 429

// ErrClaudeCodeRateLimited marks a run refused by a usage or rate limit:
// the activity fails with a retryable error instead of recording a pass.
var ErrClaudeCodeRateLimited = errors.New("claude code usage or rate limit reached")

// ClaudeCodeRateLimitError is a rate-limited run. ResetsAt is when the
// CLI said the limit resets, zero when it did not say.
type ClaudeCodeRateLimitError struct {
	ResetsAt time.Time
	Result   ClaudeCodeResult
}

func (e *ClaudeCodeRateLimitError) Error() string {
	if e.ResetsAt.IsZero() {
		return ErrClaudeCodeRateLimited.Error()
	}
	return fmt.Sprintf("%v (resets at %s)", ErrClaudeCodeRateLimited, e.ResetsAt.UTC().Format(time.RFC3339))
}

func (e *ClaudeCodeRateLimitError) Unwrap() error { return ErrClaudeCodeRateLimited }

// ClaudeCodeRunError is a run that reported an error other than a limit.
// Result carries what it billed.
type ClaudeCodeRunError struct {
	Detail string
	Result ClaudeCodeResult
}

func (e *ClaudeCodeRunError) Error() string { return "claude code run failed: " + e.Detail }

// maxClaudeCodeErrorDetail bounds the CLI text an error carries.
const maxClaudeCodeErrorDetail = 500

// rateLimitPhrases are the lower-case texts the CLI's result or errors
// carry when a usage or rate limit refused the run.
var rateLimitPhrases = []string{"usage limit", "rate limit", "rate_limit", "hit your limit", "limit reached"}

// rateLimitResetPattern is the "|<unix seconds>" suffix some CLI versions
// append to a usage-limit message.
var rateLimitResetPattern = regexp.MustCompile(`\|(\d{9,11})\s*$`)

// parseClaudeCodeOutput reads the CLI's json result. A run that reported
// an error returns a *ClaudeCodeRateLimitError or *ClaudeCodeRunError
// along with the result (what it billed); a max-turns or max-budget stop
// is not an error.
func parseClaudeCodeOutput(stdout []byte) (ClaudeCodeResult, error) {
	var out claudeCodeOutput
	if err := json.Unmarshal(stdout, &out); err != nil {
		return ClaudeCodeResult{}, fmt.Errorf("claude code output: %w", err)
	}
	if out.Type != "result" {
		return ClaudeCodeResult{}, fmt.Errorf("claude code output: type %q, want result", out.Type)
	}
	res := ClaudeCodeResult{
		Text: out.Result,
		Usage: llm.Usage{
			PromptTokens:             out.Usage.InputTokens,
			CompletionTokens:         out.Usage.OutputTokens,
			TotalTokens:              out.Usage.InputTokens + out.Usage.OutputTokens,
			CacheCreationInputTokens: out.Usage.CacheCreationInputTokens,
			CacheReadInputTokens:     out.Usage.CacheReadInputTokens,
			CacheReported:            true,
		},
		NumTurns: out.NumTurns,
		CostUSD:  out.TotalCostUSD,
		Duration: time.Duration(out.DurationMs) * time.Millisecond,
		Subtype:  out.Subtype,
	}
	switch {
	case out.Subtype == claudeCodeSubtypeMaxTurns || out.Subtype == claudeCodeSubtypeMaxBudgetUSD:
		return res, nil
	case !out.IsError && out.Subtype == claudeCodeSubtypeSuccess:
		return res, nil
	}
	detail := claudeCodeErrorDetail(out)
	res.Text = ""
	if isRateLimited(out, detail) {
		return res, &ClaudeCodeRateLimitError{ResetsAt: rateLimitResetsAt(detail), Result: res}
	}
	if detail == "" {
		detail = out.Subtype
	}
	return res, &ClaudeCodeRunError{Detail: truncateRunes(detail, maxClaudeCodeErrorDetail), Result: res}
}

// claudeCodeErrorDetail joins a failed run's result text and errors,
// leaving out empty ones.
func claudeCodeErrorDetail(out claudeCodeOutput) string {
	var parts []string
	for _, p := range append([]string{out.Result}, out.Errors...) {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "; ")
}

// isRateLimited reports whether a failed run was refused by a limit.
func isRateLimited(out claudeCodeOutput, detail string) bool {
	if out.APIErrorStatus != nil && *out.APIErrorStatus == httpStatusTooManyRequests {
		return true
	}
	text := strings.ToLower(detail + " " + out.TerminalReason)
	for _, phrase := range rateLimitPhrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

// rateLimitResetsAt reads the reset time a usage-limit message carries,
// zero when it carries none.
func rateLimitResetsAt(detail string) time.Time {
	m := rateLimitResetPattern.FindStringSubmatch(detail)
	if m == nil {
		return time.Time{}
	}
	secs, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(secs, 0)
}

// truncateRunes cuts s to at most n runes.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ClaudeCodeRateLimitErrorType is the Temporal application error type of
// a turn refused by a claude-code usage or rate limit.
const ClaudeCodeRateLimitErrorType = "ClaudeCodeRateLimited"

// Retry delays of a rate-limited turn: DefaultClaudeCodeRateLimitRetryDelay
// when the CLI did not say when the limit resets, else until the reset
// plus claudeCodeRateLimitResetMargin, within the min and max bounds.
const (
	DefaultClaudeCodeRateLimitRetryDelay = 15 * time.Minute
	claudeCodeRateLimitResetMargin       = time.Minute
	minClaudeCodeRateLimitRetryDelay     = time.Minute
	maxClaudeCodeRateLimitRetryDelay     = 6 * time.Hour
)

// claudeCodeRetryError is the activity error of a rate-limited turn: a
// retryable application error whose next retry waits for the limit.
func claudeCodeRetryError(err error) error {
	return claudeCodeRetryErrorAt(err, time.Now())
}

// claudeCodeRetryErrorAt is claudeCodeRetryError at now.
func claudeCodeRetryErrorAt(err error, now time.Time) error {
	return temporal.NewApplicationErrorWithOptions(err.Error(), ClaudeCodeRateLimitErrorType,
		temporal.ApplicationErrorOptions{NextRetryDelay: claudeCodeRetryDelay(err, now), Cause: err})
}

// claudeCodeRetryDelay is how long a rate-limited turn waits at now.
func claudeCodeRetryDelay(err error, now time.Time) time.Duration {
	var limitErr *ClaudeCodeRateLimitError
	if !errors.As(err, &limitErr) || limitErr.ResetsAt.IsZero() {
		return DefaultClaudeCodeRateLimitRetryDelay
	}
	delay := limitErr.ResetsAt.Sub(now) + claudeCodeRateLimitResetMargin
	return min(max(delay, minClaudeCodeRateLimitRetryDelay), maxClaudeCodeRateLimitRetryDelay)
}
