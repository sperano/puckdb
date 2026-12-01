package simulation

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
)

func TestClaudeCodeArgs(t *testing.T) {
	t.Parallel()
	got := claudeCodeArgs(ClaudeCodeRequest{
		Model:        "sonnet",
		SystemPrompt: "be a GM",
		Prompt:       "never in argv",
		MCPConfig:    []byte(`{"secret":"never in argv"}`),
		AllowedTools: []string{"mcp__sim__draft_player", "mcp__sim__update_notes"},
		MaxTurns:     13,
		MaxBudgetUSD: 2.5,
	}, "/tmp/x/mcp.json")
	assert.Equal(t, []string{
		"-p",
		"--model", "sonnet",
		"--tools", "",
		"--strict-mcp-config",
		"--mcp-config", "/tmp/x/mcp.json",
		"--allowedTools", "mcp__sim__draft_player,mcp__sim__update_notes",
		"--setting-sources", "",
		"--system-prompt", "be a GM",
		"--no-session-persistence",
		"--output-format", "json",
		"--max-turns", "13",
		"--max-budget-usd", "2.5",
	}, got)
}

func TestParseClaudeCodeOutputSuccess(t *testing.T) {
	t.Parallel()
	res, err := parseClaudeCodeOutput([]byte(`{"type":"result","subtype":"success","is_error":false,
		"result":"Drafted.","num_turns":3,"total_cost_usd":0.0421,"duration_ms":1500,
		"usage":{"input_tokens":120,"output_tokens":45,"cache_creation_input_tokens":900,"cache_read_input_tokens":3000}}`))
	require.NoError(t, err)
	assert.Equal(t, ClaudeCodeResult{
		Text: "Drafted.",
		Usage: llm.Usage{
			PromptTokens: 120, CompletionTokens: 45, TotalTokens: 165,
			CacheCreationInputTokens: 900, CacheReadInputTokens: 3000, CacheReported: true,
		},
		NumTurns: 3,
		CostUSD:  0.0421,
		Duration: 1500 * time.Millisecond,
		Subtype:  "success",
	}, res)
}

func TestParseClaudeCodeOutputCapStopsAreNotErrors(t *testing.T) {
	t.Parallel()
	for _, subtype := range []string{claudeCodeSubtypeMaxTurns, claudeCodeSubtypeMaxBudgetUSD} {
		t.Run(subtype, func(t *testing.T) {
			t.Parallel()
			res, err := parseClaudeCodeOutput([]byte(`{"type":"result","subtype":"` + subtype +
				`","is_error":true,"num_turns":9,"total_cost_usd":1.25,"usage":{"input_tokens":10,"output_tokens":2}}`))
			require.NoError(t, err)
			assert.Equal(t, subtype, res.Subtype)
			assert.Equal(t, 9, res.NumTurns)
			assert.InDelta(t, 1.25, res.CostUSD, 1e-9)
		})
	}
}

// notLoggedInOutput is the CLI's real output (Claude Code 2.1.319) when no
// credential is configured, trimmed of fields the parser ignores.
const notLoggedInOutput = `{"duration_api_ms":0,"stop_reason":"stop_sequence","session_id":"b9184bb7-25ac-4860-8f4b-4f7aae8f20f4","total_cost_usd":0,"usage":{"output_tokens_details":{"thinking_tokens":0},"input_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0,"server_tool_use":{"web_search_requests":0,"web_fetch_requests":0},"service_tier":"standard"},"modelUsage":{},"permission_denials":[],"terminal_reason":"api_error","is_error":true,"num_turns":1,"subtype":"success","api_error_status":null,"result":"Not logged in · Please run /login","type":"result","duration_ms":78}`

func TestParseClaudeCodeOutputRunError(t *testing.T) {
	t.Parallel()
	res, err := parseClaudeCodeOutput([]byte(notLoggedInOutput))
	var runErr *ClaudeCodeRunError
	require.ErrorAs(t, err, &runErr)
	assert.Equal(t, "Not logged in · Please run /login", runErr.Detail)
	assert.Equal(t, "claude code run failed: Not logged in · Please run /login", err.Error())
	assert.False(t, errors.Is(err, ErrClaudeCodeRateLimited))
	assert.Equal(t, "", res.Text, "a failed run has no reply text")
	assert.Equal(t, 1, res.NumTurns)
	assert.Equal(t, 78*time.Millisecond, runErr.Result.Duration)
}

func TestParseClaudeCodeOutputRunErrorJoinsErrorsAndTruncates(t *testing.T) {
	t.Parallel()
	_, err := parseClaudeCodeOutput([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"","errors":["boom"," ","bang"]}`))
	var runErr *ClaudeCodeRunError
	require.ErrorAs(t, err, &runErr)
	assert.Equal(t, "boom; bang", runErr.Detail)

	long := strings.Repeat("é", maxClaudeCodeErrorDetail+10)
	_, err = parseClaudeCodeOutput([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"` + long + `"}`))
	require.ErrorAs(t, err, &runErr)
	assert.Equal(t, strings.Repeat("é", maxClaudeCodeErrorDetail), runErr.Detail)

	_, err = parseClaudeCodeOutput([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}`))
	require.ErrorAs(t, err, &runErr)
	assert.Equal(t, "error_during_execution", runErr.Detail, "no text: the subtype")
}

func TestParseClaudeCodeOutputRateLimit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		output   string
		resetsAt time.Time
	}{
		{"api status 429", `{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"API Error","total_cost_usd":0.01}`, time.Time{}},
		{"usage limit text", `{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached"}`, time.Time{}},
		{"reset suffix", `{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached|1767225600"}`, time.Unix(1767225600, 0)},
		{"terminal reason", `{"type":"result","subtype":"success","is_error":true,"result":"stopped","terminal_reason":"rate_limit"}`, time.Time{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseClaudeCodeOutput([]byte(tc.output))
			require.ErrorIs(t, err, ErrClaudeCodeRateLimited)
			var limitErr *ClaudeCodeRateLimitError
			require.ErrorAs(t, err, &limitErr)
			assert.True(t, tc.resetsAt.Equal(limitErr.ResetsAt), "resets at %v, want %v", limitErr.ResetsAt, tc.resetsAt)
		})
	}
}

func TestClaudeCodeRateLimitErrorMessage(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "claude code usage or rate limit reached", (&ClaudeCodeRateLimitError{}).Error())
	assert.Equal(t, "claude code usage or rate limit reached (resets at 2026-01-01T00:00:00Z)",
		(&ClaudeCodeRateLimitError{ResetsAt: time.Unix(1767225600, 0)}).Error())
}

func TestParseClaudeCodeOutputRejectsMalformedOutput(t *testing.T) {
	t.Parallel()
	_, err := parseClaudeCodeOutput([]byte(`not json`))
	require.ErrorContains(t, err, "claude code output: invalid character")

	_, err = parseClaudeCodeOutput([]byte(`{"type":"assistant"}`))
	require.EqualError(t, err, `claude code output: type "assistant", want result`)
}

func TestClaudeCodeRetryDelay(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	limited := func(resets time.Time) error { return &ClaudeCodeRateLimitError{ResetsAt: resets} }

	assert.Equal(t, DefaultClaudeCodeRateLimitRetryDelay, claudeCodeRetryDelay(limited(time.Time{}), now))
	assert.Equal(t, DefaultClaudeCodeRateLimitRetryDelay, claudeCodeRetryDelay(errors.New("other"), now))
	assert.Equal(t, 2*time.Hour+claudeCodeRateLimitResetMargin, claudeCodeRetryDelay(limited(now.Add(2*time.Hour)), now))
	assert.Equal(t, minClaudeCodeRateLimitRetryDelay, claudeCodeRetryDelay(limited(now.Add(-time.Hour)), now))
	assert.Equal(t, maxClaudeCodeRateLimitRetryDelay, claudeCodeRetryDelay(limited(now.Add(24*time.Hour)), now))
}

func TestClaudeCodeRetryErrorIsARetryableApplicationError(t *testing.T) {
	t.Parallel()
	err := claudeCodeRetryError(&ClaudeCodeRateLimitError{})
	var appErr *temporal.ApplicationError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, ClaudeCodeRateLimitErrorType, appErr.Type())
	assert.False(t, appErr.NonRetryable())
	assert.Equal(t, DefaultClaudeCodeRateLimitRetryDelay, appErr.NextRetryDelay())
	assert.ErrorIs(t, err, ErrClaudeCodeRateLimited)
}

func TestClaudeCodeRetryErrorWaitsForTheAnnouncedReset(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	err := claudeCodeRetryErrorAt(&ClaudeCodeRateLimitError{ResetsAt: now.Add(2 * time.Hour)}, now)
	var appErr *temporal.ApplicationError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, 2*time.Hour+claudeCodeRateLimitResetMargin, appErr.NextRetryDelay())
}

func TestValidateClaudeCodeModel(t *testing.T) {
	t.Parallel()
	for _, model := range []string{"sonnet", "opus", "claude-sonnet-5-5", "opus[1m]", "claude-opus-5-5[1m]", "a.b_c"} {
		assert.NoError(t, ValidateClaudeCodeModel(model), model)
	}
	for _, model := range []string{"", "-x", "--model", "son net", "sonnet\n", strings.Repeat("a", maxClaudeCodeModelLen+1)} {
		assert.ErrorIs(t, ValidateClaudeCodeModel(model), ErrInvalidClaudeCodeModel, "%q", model)
	}
	assert.NoError(t, ValidateClaudeCodeModel(strings.Repeat("a", maxClaudeCodeModelLen)))
}

func TestClaudeCodeProviderContract(t *testing.T) {
	t.Parallel()
	assert.NoError(t, ValidateProvider("claude-code"))
	assert.NoError(t, ValidateProvider(" Claude-Code "))

	assert.NoError(t, ValidateAPIBase("claude-code", ""))
	assert.EqualError(t, ValidateAPIBase("claude-code", "https://api.anthropic.com"),
		"must be empty for claude-code: the CLI chooses its endpoint")

	assert.NoError(t, ValidateModelPricing("claude-code", "sonnet"), "claude-code needs no pricing entry")
	assert.ErrorIs(t, ValidateModelPricing("claude-code", "-x"), ErrInvalidClaudeCodeModel)
}
