package simulation

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/worker"
)

// A claude-code run killed with its activity reports nothing, yet the
// tool calls it made are kept on the aborted turn's errored row; its
// spend is unknown, so the pool total gains nothing.
func TestClaudeCodeManageRoster_KilledRunKeepsItsToolCalls(t *testing.T) {
	activityCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	runner := &fakeClaudeCodeRunner{t: t, cancel: cancel, calls: []scriptedMCPCall{
		{ToolUpdateNotes, `{"notes":"watch the waiver wire"}`},
	}}
	s, in := claudeCodeManageSetup(t, runner)
	s.env.SetWorkerOptions(worker.Options{BackgroundActivityContext: activityCtx})

	_, err := s.env.ExecuteActivity(s.acts.ManageRoster, in)
	require.ErrorContains(t, err, "daily turn aborted")

	require.Len(t, s.queries.insertTurnIfAbsentCalls, 1)
	turn := s.queries.insertTurnIfAbsentCalls[0]
	assert.Equal(t, string(TurnStatusErrored), turn.Status)
	assert.Equal(t, string(ErrorKindLLMError), turn.ErrorKind.String)
	require.Len(t, s.queries.insertToolCallCalls, 1)
	call := s.queries.insertToolCallCalls[0]
	assert.Equal(t, ToolUpdateNotes, call.ToolName)
	assert.Equal(t, string(ToolCallOutcomeAccepted), call.Outcome)
	require.Len(t, s.queries.incrementCostCalls, 1)
	cost, err := pgconv.NumericToFloat(s.queries.incrementCostCalls[0].TotalLLMCostUSD)
	require.NoError(t, err)
	assert.Zero(t, cost)
	assert.Empty(t, s.queries.updateAgentNotesCalls, "the retry runs the turn again")
	assert.Empty(t, s.queries.insertDailyTurnDoneCalls)
}

func TestClaudeCodeTurnResultCaptures(t *testing.T) {
	t.Parallel()
	const latency = 3 * time.Second
	msgs := []llm.Message{{Role: "user", Content: "go"}}
	exec := func(context.Context, llm.ToolCall) (string, error) { return "ok", nil }

	silent := &claudeCodeTurn{exec: exec, maxCalls: 1}
	got := silent.result(msgs, ClaudeCodeResult{}, context.Canceled, latency)
	assert.Empty(t, got.captures, "a run with no output and no tool call has no capture")

	called := &claudeCodeTurn{exec: exec, maxCalls: 1}
	called.dispatch(context.Background(), ToolUpdateNotes, `{"notes":"n"}`)
	got = called.result(msgs, ClaudeCodeResult{}, context.Canceled, latency)
	assert.Equal(t, []roundCapture{{Latency: latency}}, got.captures)
	assert.Nil(t, got.res.Final)
	assert.Equal(t, TurnSpend{}, got.spend)
	assert.ErrorIs(t, got.err, context.Canceled)
}
