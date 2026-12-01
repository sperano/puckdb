package simulation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcptransport "github.com/mark3labs/mcp-go/client/transport"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
)

// claudeCodeTestModel is the claude-code agents' model in these tests.
const claudeCodeTestModel = "sonnet"

// scriptedMCPCall is one tool call the fake CLI makes.
type scriptedMCPCall struct {
	name string
	args string
}

// mcpCallResult is what the per-turn MCP server answered to one call.
type mcpCallResult struct {
	text    string
	isError bool
}

// fakeClaudeCodeRunner stands in for the CLI: it connects to the turn's
// real MCP server with the URL and Authorization header of the request's
// --mcp-config, makes the scripted calls, records the answers, then
// returns the scripted result and error.
type fakeClaudeCodeRunner struct {
	t       *testing.T
	calls   []scriptedMCPCall
	result  ClaudeCodeResult
	err     error
	reqs    []ClaudeCodeRequest
	results []mcpCallResult
	// cancel, when set, ends the activity context after the scripted
	// calls and the run reports nothing, as the exec runner does for a
	// run killed with its activity.
	cancel context.CancelFunc
}

func (f *fakeClaudeCodeRunner) Run(ctx context.Context, req ClaudeCodeRequest) (ClaudeCodeResult, error) {
	f.reqs = append(f.reqs, req)
	if len(f.calls) > 0 {
		f.drive(ctx, req.MCPConfig)
	}
	if f.cancel != nil {
		f.cancel()
		return ClaudeCodeResult{}, fmt.Errorf("claude code run stopped: %w", ctx.Err())
	}
	return f.result, f.err
}

// drive makes the scripted calls through the server named in config.
func (f *fakeClaudeCodeRunner) drive(ctx context.Context, config []byte) {
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	require.NoError(f.t, json.Unmarshal(config, &cfg))
	srv, ok := cfg.MCPServers[claudeCodeMCPServerName]
	require.True(f.t, ok, "the config names the sim server")
	require.Equal(f.t, "http", srv.Type)

	c, err := mcpclient.NewStreamableHttpClient(srv.URL, mcptransport.WithHTTPHeaders(srv.Headers))
	require.NoError(f.t, err)
	defer func() { _ = c.Close() }()
	_, err = c.Initialize(ctx, mcpgo.InitializeRequest{})
	require.NoError(f.t, err)
	for _, call := range f.calls {
		req := mcpgo.CallToolRequest{}
		req.Params.Name = call.name
		req.Params.Arguments = json.RawMessage(call.args)
		res, err := c.CallTool(ctx, req)
		require.NoError(f.t, err)
		var text strings.Builder
		for _, content := range res.Content {
			if tc, ok := mcpgo.AsTextContent(content); ok {
				text.WriteString(tc.Text)
			}
		}
		f.results = append(f.results, mcpCallResult{text: text.String(), isError: res.IsError})
	}
}

// claudeCodeBilled is a run's reported spend.
func claudeCodeBilled(text string) ClaudeCodeResult {
	return ClaudeCodeResult{
		Text: text,
		Usage: llm.Usage{
			PromptTokens: 1500, CompletionTokens: 120, TotalTokens: 1620,
			CacheCreationInputTokens: 300, CacheReadInputTokens: 900, CacheReported: true,
		},
		NumTurns: 3,
		CostUSD:  0.125,
		Subtype:  claudeCodeSubtypeSuccess,
	}
}

// claudeCodeAgentConfig is a claude-code agent's config.
func claudeCodeAgentConfig() AgentConfig {
	return AgentConfig{Provider: ProviderClaudeCode, Model: claudeCodeTestModel, Strategy: "balanced"}
}

// claudeCodeActivities builds the Activities whose agents are claude-code
// agents running through runner.
func claudeCodeActivities(t *testing.T, runner *fakeClaudeCodeRunner) *Activities {
	return &Activities{
		AgentFactory: func(agentID int32, cfg AgentConfig, _ map[llm.Provider]llm.ProviderConfig, numTeams int) (*Agent, error) {
			a, err := newClaudeCodeAgent(agentID, cfg, numTeams, runner)
			require.NoError(t, err)
			return a, nil
		},
	}
}

// prefixedToolNames lists tools as Claude Code names them.
func prefixedToolNames(tools []llm.Tool) []string {
	names := toolNames(tools)
	for i, n := range names {
		names[i] = claudeCodeToolPrefix + n
	}
	return names
}

// requireRateLimitRetry asserts err is the retryable rate-limit
// application error.
func requireRateLimitRetry(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var appErr *temporal.ApplicationError
	require.True(t, errors.As(err, &appErr), "want a temporal application error, got %v", err)
	assert.Equal(t, ClaudeCodeRateLimitErrorType, appErr.Type())
	assert.False(t, appErr.NonRetryable())
	assert.Equal(t, DefaultClaudeCodeRateLimitRetryDelay, appErr.NextRetryDelay())
}

// ---------------------------------------------------------------------------
// ManageRoster
// ---------------------------------------------------------------------------

// claudeCodeManageSetup returns a ManageRoster activity over fakes whose
// agents run through runner, and the base input.
func claudeCodeManageSetup(t *testing.T, runner *fakeClaudeCodeRunner) (*ManageRosterTestSuite, ManageRosterInput) {
	s := &ManageRosterTestSuite{}
	s.SetT(t)
	s.SetupTest()
	s.agents = claudeCodeActivities(t, runner)
	s.acts.agents = s.agents
	s.env.RegisterActivity(s.acts.ManageRoster)
	in := s.validInput()
	in.AgentConfig = claudeCodeAgentConfig()
	return s, in
}

func TestClaudeCodeManageRoster_RunsToolsThroughDailyExecutor(t *testing.T) {
	runner := &fakeClaudeCodeRunner{t: t, result: claudeCodeBilled("added MacKinnon"), calls: []scriptedMCPCall{
		{ToolAddPlayer, `{"player_id":999}`},
		{ToolAddPlayer, `{"player_id":8480039,"reason":"hot streak"}`},
	}}
	s, in := claudeCodeManageSetup(t, runner)

	future, err := s.env.ExecuteActivity(s.acts.ManageRoster, in)
	require.NoError(t, err)
	var got ManageRosterResult
	require.NoError(t, future.Get(&got))
	assert.Equal(t, ManageRosterResult{ActionsApplied: 1, CostUsd: 0.125}, got)

	// The invalid call's validation error went back to the CLI as a
	// tool error; the valid one was accepted.
	require.Len(t, runner.results, 2)
	assert.True(t, runner.results[0].isError)
	assert.True(t, strings.HasPrefix(runner.results[0].text, "error: "), runner.results[0].text)
	assert.False(t, runner.results[1].isError)

	require.Len(t, s.queries.insertAddCalls, 1)
	assert.Equal(t, int64(8480039), s.queries.insertAddCalls[0].PlayerID.Int64)
	assert.Equal(t, "hot streak", s.queries.insertAddCalls[0].Reasoning)
	require.Len(t, s.queries.insertDailyTurnDoneCalls, 1)

	require.Len(t, s.queries.insertTurnCalls, 1)
	turn := s.queries.insertTurnCalls[0]
	cost, err := pgconv.NumericToFloat(turn.CostUSD)
	require.NoError(t, err)
	assert.InDelta(t, 0.125, cost, 1e-9)
	assert.Equal(t, int32(1500), turn.PromptTokens)
	assert.Equal(t, int32(120), turn.CompletionTokens)
	assert.Equal(t, int32(300), turn.CacheCreationTokens)
	assert.Equal(t, int32(900), turn.CacheReadTokens)
	assert.Equal(t, int32(1), turn.Rounds, "one capture per claude-code run")
	assert.Equal(t, "added MacKinnon", turn.FinalText)
	require.Len(t, s.queries.incrementCostCalls, 1)
	inc, err := pgconv.NumericToFloat(s.queries.incrementCostCalls[0].TotalLLMCostUSD)
	require.NoError(t, err)
	assert.InDelta(t, 0.125, inc, 1e-9)

	// Each call is its own round.
	require.Len(t, s.queries.insertToolCallCalls, 2)
	assert.Equal(t, int32(0), s.queries.insertToolCallCalls[0].RoundIndex)
	assert.Equal(t, int32(1), s.queries.insertToolCallCalls[1].RoundIndex)
	assert.Equal(t, int32(0), s.queries.insertToolCallCalls[1].Sequence)
	assert.Equal(t, string(ToolCallOutcomeValidationRejected), s.queries.insertToolCallCalls[0].Outcome)
	assert.Equal(t, string(ToolCallOutcomeAccepted), s.queries.insertToolCallCalls[1].Outcome)
	assert.Equal(t, `{"player_id":8480039,"reason":"hot streak"}`, s.queries.insertToolCallCalls[1].ArgumentsRaw)

	// The request the CLI got.
	require.Len(t, runner.reqs, 1)
	req := runner.reqs[0]
	agent, err := newClaudeCodeAgent(in.AgentID, in.AgentConfig, in.PoolConfig.NumTeams, runner)
	require.NoError(t, err)
	wantPrompt, err := BuildDailyPrompt(in.DailyPrompt)
	require.NoError(t, err)
	assert.Equal(t, claudeCodeTestModel, req.Model)
	assert.Equal(t, prefixedToolNames(DailyTools()), req.AllowedTools)
	assert.Equal(t, MaxDailyToolRounds+1, req.MaxTurns)
	assert.Equal(t, MaxClaudeCodeTurnCostUSD, req.MaxBudgetUSD)
	assert.Equal(t, DefaultClaudeCodeTurnTimeout, req.Timeout)
	assert.Equal(t, agent.systemPromptFor(in.PoolConfig), req.SystemPrompt)
	assert.Equal(t, wantPrompt, req.Prompt)
}

func TestClaudeCodeManageRoster_RateLimitRetriesWithoutPass(t *testing.T) {
	billed := claudeCodeBilled("")
	runner := &fakeClaudeCodeRunner{t: t, result: billed, err: &ClaudeCodeRateLimitError{Result: billed}}
	s, in := claudeCodeManageSetup(t, runner)

	_, err := s.env.ExecuteActivity(s.acts.ManageRoster, in)
	requireRateLimitRetry(t, err)

	assert.Empty(t, s.queries.insertPassCalls, "a rate limit is never a pass")
	assert.Empty(t, s.queries.insertErrorCalls)
	assert.Empty(t, s.queries.insertDailyTurnDoneCalls, "the retry must run the turn")
	assert.Empty(t, s.queries.insertTurnCalls)
	require.Len(t, s.queries.insertTurnIfAbsentCalls, 1, "billed run recorded as an aborted turn")
	assert.Equal(t, string(TurnStatusErrored), s.queries.insertTurnIfAbsentCalls[0].Status)
	require.Len(t, s.queries.incrementCostCalls, 1)
	inc, err := pgconv.NumericToFloat(s.queries.incrementCostCalls[0].TotalLLMCostUSD)
	require.NoError(t, err)
	assert.InDelta(t, 0.125, inc, 1e-9)
}

func TestClaudeCodeManageRoster_RunErrorRecordsErrorRow(t *testing.T) {
	runner := &fakeClaudeCodeRunner{t: t, err: &ClaudeCodeRunError{Detail: "Not logged in"}}
	s, in := claudeCodeManageSetup(t, runner)

	future, err := s.env.ExecuteActivity(s.acts.ManageRoster, in)
	require.NoError(t, err)
	var got ManageRosterResult
	require.NoError(t, future.Get(&got))
	assert.Equal(t, ManageRosterResult{Errored: true}, got)
	require.Len(t, s.queries.insertErrorCalls, 1)
	assert.Equal(t, "claude code run failed: Not logged in", s.queries.insertErrorCalls[0].ErrorDetail.String)
	assert.Equal(t, string(ErrorKindLLMError), s.queries.insertErrorCalls[0].ErrorKind.String)
	assert.Empty(t, s.queries.insertPassCalls)
	require.Len(t, s.queries.insertDailyTurnDoneCalls, 1)
}

func TestClaudeCodeManageRoster_ResearchPoolTurnsAndActionBudget(t *testing.T) {
	calls := make([]scriptedMCPCall, MaxDailyToolRounds+1)
	for i := range calls {
		calls[i] = scriptedMCPCall{ToolUpdateNotes, fmt.Sprintf(`{"notes":"n%d"}`, i)}
	}
	runner := &fakeClaudeCodeRunner{t: t, result: claudeCodeBilled(""), calls: calls}
	s, in := claudeCodeManageSetup(t, runner)
	in.PoolConfig.ResearchTools = true

	_, err := s.env.ExecuteActivity(s.acts.ManageRoster, in)
	require.NoError(t, err)

	req := runner.reqs[0]
	assert.Equal(t, MaxDailyToolRounds+MaxResearchCallsPerTurn+1, req.MaxTurns)
	assert.Equal(t, prefixedToolNames(withResearchTools(DailyTools(), true)), req.AllowedTools)

	require.Len(t, runner.results, MaxDailyToolRounds+1)
	for i := range MaxDailyToolRounds {
		assert.False(t, runner.results[i].isError, "action call %d", i)
	}
	last := runner.results[MaxDailyToolRounds]
	assert.True(t, last.isError)
	assert.Equal(t, fmt.Sprintf("error: action round budget used: actions are accepted in at most %d rounds of a turn", MaxDailyToolRounds), last.text)
	require.Len(t, s.queries.updateAgentNotesCalls, 1)
	assert.Equal(t, fmt.Sprintf("n%d", MaxDailyToolRounds-1), s.queries.updateAgentNotesCalls[0].Notes)
}

func TestClaudeCodeManageRoster_ToolCallCap(t *testing.T) {
	maxCalls := MaxDailyToolRounds * claudeCodeToolCallsPerRound
	calls := make([]scriptedMCPCall, maxCalls+1)
	for i := range calls {
		calls[i] = scriptedMCPCall{ToolUpdateNotes, fmt.Sprintf(`{"notes":"n%d"}`, i)}
	}
	runner := &fakeClaudeCodeRunner{t: t, result: claudeCodeBilled(""), calls: calls}
	s, in := claudeCodeManageSetup(t, runner)

	_, err := s.env.ExecuteActivity(s.acts.ManageRoster, in)
	require.NoError(t, err)

	require.Len(t, runner.results, maxCalls+1)
	assert.Equal(t, mcpCallResult{
		text:    fmt.Sprintf("error: tool call budget used: at most %d tool calls per turn; reply now", maxCalls),
		isError: true,
	}, runner.results[maxCalls])
	assert.Len(t, s.queries.insertToolCallCalls, maxCalls, "the refused call never reached the executor")
	require.Len(t, s.queries.updateAgentNotesCalls, 1)
	assert.Equal(t, fmt.Sprintf("n%d", maxCalls-1), s.queries.updateAgentNotesCalls[0].Notes)
}

// ---------------------------------------------------------------------------
// DraftPick
// ---------------------------------------------------------------------------

func claudeCodeDraftSetup(t *testing.T, runner *fakeClaudeCodeRunner) (*DraftPickTestSuite, DraftPickInput) {
	s := &DraftPickTestSuite{}
	s.SetT(t)
	s.SetupTest()
	s.agents = claudeCodeActivities(t, runner)
	s.acts.agents = s.agents
	s.env.RegisterActivity(s.acts.DraftPick)
	in := s.validInput()
	in.AgentConfig = claudeCodeAgentConfig()
	return s, in
}

func TestClaudeCodeDraftPick_CommitsThePickMadeThroughMCP(t *testing.T) {
	runner := &fakeClaudeCodeRunner{t: t, result: claudeCodeBilled("took MacKinnon"), calls: []scriptedMCPCall{
		{ToolDraftPlayer, `{"player_id":8480039,"reason":"elite C"}`},
	}}
	s, in := claudeCodeDraftSetup(t, runner)

	future, err := s.env.ExecuteActivity(s.acts.DraftPick, in)
	require.NoError(t, err)
	var got DraftPickResult
	require.NoError(t, future.Get(&got))
	assert.Equal(t, int64(8480039), got.PlayerID)
	assert.False(t, got.UsedFallback)

	require.Len(t, runner.results, 1)
	assert.Equal(t, mcpCallResult{text: "ok: player drafted"}, runner.results[0])
	require.Len(t, s.queries.insertDraftPickCalls, 1)
	assert.Equal(t, int64(8480039), s.queries.insertDraftPickCalls[0].PlayerID.Int64)
	assert.Equal(t, "elite C", s.queries.insertDraftPickCalls[0].Reasoning)
	assert.Equal(t, MaxDraftToolRounds+1, runner.reqs[0].MaxTurns)
	assert.Equal(t, prefixedToolNames(DraftTools()), runner.reqs[0].AllowedTools)
}

func TestClaudeCodeDraftPick_RateLimitMakesNoFallbackPick(t *testing.T) {
	billed := claudeCodeBilled("")
	runner := &fakeClaudeCodeRunner{t: t, result: billed, err: &ClaudeCodeRateLimitError{Result: billed}}
	s, in := claudeCodeDraftSetup(t, runner)

	_, err := s.env.ExecuteActivity(s.acts.DraftPick, in)
	requireRateLimitRetry(t, err)
	assert.Empty(t, s.queries.insertDraftPickCalls, "no fallback pick on a rate limit")
	assert.Empty(t, s.queries.insertRosterCalls)
	require.Len(t, s.queries.insertTurnIfAbsentCalls, 1)
	require.Len(t, s.queries.incrementCostCalls, 1)
}

// ---------------------------------------------------------------------------
// PickTeamName
// ---------------------------------------------------------------------------

func claudeCodeTeamNameSetup(t *testing.T, runner *fakeClaudeCodeRunner) (*PickTeamNameTestSuite, PickTeamNameInput) {
	s := &PickTeamNameTestSuite{}
	s.SetT(t)
	s.SetupTest()
	s.agents = claudeCodeActivities(t, runner)
	s.acts.agents = s.agents
	s.env.RegisterActivity(s.acts.PickTeamName)
	in := s.teamNameInput()
	in.AgentConfig = claudeCodeAgentConfig()
	return s, in
}

func TestClaudeCodePickTeamName_CommitsTheNameSetThroughMCP(t *testing.T) {
	runner := &fakeClaudeCodeRunner{t: t, result: claudeCodeBilled("done"), calls: []scriptedMCPCall{
		{ToolSetTeamName, `{"name":"Rink Rats","summary":"balanced"}`},
	}}
	s, in := claudeCodeTeamNameSetup(t, runner)

	future, err := s.env.ExecuteActivity(s.acts.PickTeamName, in)
	require.NoError(t, err)
	var got PickTeamNameResult
	require.NoError(t, future.Get(&got))
	assert.Equal(t, PickTeamNameResult{Name: "Rink Rats", CostUsd: 0.125}, got)
	require.Len(t, s.queries.setTeamNameCalls, 1)
	assert.Equal(t, "Rink Rats", s.queries.setTeamNameCalls[0].TeamName)

	req := runner.reqs[0]
	assert.Equal(t, MaxTeamNameToolRounds+1, req.MaxTurns)
	assert.Equal(t, prefixedToolNames(TeamNameTools()), req.AllowedTools)
	assert.Equal(t, claudeCodeDefaultSystemPrompt, req.SystemPrompt)
	assert.Equal(t, teamNamePrompt("balanced"), req.Prompt)
}

func TestClaudeCodePickTeamName_RateLimitCommitsNoName(t *testing.T) {
	billed := claudeCodeBilled("")
	runner := &fakeClaudeCodeRunner{t: t, result: billed, err: &ClaudeCodeRateLimitError{Result: billed}}
	s, in := claudeCodeTeamNameSetup(t, runner)

	_, err := s.env.ExecuteActivity(s.acts.PickTeamName, in)
	requireRateLimitRetry(t, err)
	assert.Empty(t, s.queries.setTeamNameCalls)
	assert.Empty(t, s.queries.insertTurnCalls)
	require.Len(t, s.queries.insertTurnIfAbsentCalls, 1)
	require.Len(t, s.queries.incrementCostCalls, 1)
}

// ---------------------------------------------------------------------------
// fallbackRoundIndex
// ---------------------------------------------------------------------------

func TestFallbackRoundIndex(t *testing.T) {
	const roundCap = 4
	assert.Equal(t, roundCap, fallbackRoundIndex(nil, roundCap), "no calls: one past the cap")
	assert.Equal(t, roundCap, fallbackRoundIndex([]ToolCallCapture{{RoundIndex: 0}, {RoundIndex: 3}}, roundCap),
		"calls within the cap")
	assert.Equal(t, 7, fallbackRoundIndex([]ToolCallCapture{{RoundIndex: 2}, {RoundIndex: 6}}, roundCap),
		"a claude-code turn whose calls passed the cap")
}
