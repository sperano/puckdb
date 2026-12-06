package simulation

import (
	"context"
	"errors"
	"testing"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/llm/agentloop"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseBaselinePolicyAcceptsEveryPolicy(t *testing.T) {
	for _, want := range []BaselinePolicy{BaselineBestAvailable, BaselineStreamer, BaselinePuntGoalies} {
		got, err := ParseBaselinePolicy(" " + string(want) + " ")
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestParseBaselinePolicyRejectsAnUnknownName(t *testing.T) {
	_, err := ParseBaselinePolicy("Streamer")
	require.ErrorIs(t, err, ErrUnknownBaselinePolicy)
	assert.EqualError(t, err, `unknown baseline policy "Streamer": want one of best-available, streamer, punt-goalies`)
}

func TestBaselineAgentsPassPoolValidation(t *testing.T) {
	require.NoError(t, ValidateProvider("Baseline"))
	require.NoError(t, ValidateModelPricing(ProviderBaseline, string(BaselineStreamer)))
	require.NoError(t, ValidateAPIBase(ProviderBaseline, ""))
	require.NoError(t, ValidateAgentTimeout(ProviderBaseline, 0))
}

func TestBaselineAgentsRejectAnUnknownPolicyAndAnAPIBase(t *testing.T) {
	require.ErrorIs(t, ValidateModelPricing(ProviderBaseline, "claude-sonnet-5-5"), ErrUnknownBaselinePolicy)
	assert.EqualError(t, ValidateAPIBase(ProviderBaseline, "https://api.anthropic.com"),
		"must be empty for baseline: a baseline policy calls no model")
}

func TestNewAgentBuildsABaselineLoopWithoutAClient(t *testing.T) {
	a, err := NewAgent(7, AgentConfig{Provider: ProviderBaseline, Model: string(BaselinePuntGoalies)}, nil, 4)
	require.NoError(t, err)
	assert.Nil(t, a.Client)
	assert.Equal(t, baselineLoop{agentID: 7, policy: BaselinePuntGoalies}, a.turnLoop())
}

func TestNewAgentRefusesAnUnknownBaselinePolicy(t *testing.T) {
	_, err := NewAgent(7, AgentConfig{Provider: ProviderBaseline, Model: "best"}, nil, 4)
	require.ErrorIs(t, err, ErrUnknownBaselinePolicy)
}

// A baseline turn's agent stays on the main task queue, like an API
// agent's.
func TestBaselineTurnsRunOnTheMainQueue(t *testing.T) {
	assert.Equal(t, llmActivityOptions(), turnActivityOptions(AgentConfig{Provider: ProviderBaseline, Model: string(BaselineStreamer)}))
}

// recordingExecutor answers each call with the next scripted result and
// records the calls.
type recordingExecutor struct {
	results []string
	calls   []llm.ToolCall
}

func (r *recordingExecutor) exec(_ context.Context, call llm.ToolCall) (string, error) {
	r.calls = append(r.calls, call)
	result := r.results[0]
	r.results = r.results[1:]
	return result, nil
}

func TestBaselineLoopNamesTheTeamAndReportsNoSpend(t *testing.T) {
	rec := &recordingExecutor{results: []string{"ok: team name set"}}
	run := baselineLoop{agentID: 12, policy: BaselineStreamer}.run(context.Background(), nil, rec.exec, turnLoopConfig{
		Config: agentloop.Config{MaxToolRounds: MaxTeamNameToolRounds},
		input:  turnInput{teamName: &PickTeamNameInput{AgentID: 12}},
	})
	require.NoError(t, run.err)
	require.Len(t, rec.calls, 1)
	assert.Equal(t, ToolSetTeamName, rec.calls[0].Function.Name)
	assert.JSONEq(t, `{"name":"Streamers #12","summary":"streamer"}`, rec.calls[0].Function.Arguments)
	assert.Equal(t, TurnSpend{}, run.spend)
	require.Len(t, run.captures, 1)
	assert.Equal(t, "baseline streamer: team named", run.res.Final.Content)
	assert.Equal(t, 0, run.res.Audit[0].Round)
}

func TestBaselineLoopWithoutInputFails(t *testing.T) {
	run := baselineLoop{policy: BaselineStreamer}.run(context.Background(), nil, (&recordingExecutor{}).exec, turnLoopConfig{})
	assert.EqualError(t, run.err, "simulation: baseline turn without input")
}

// A call past the phase's rounds never reaches the executor and fails
// the turn: a policy that issued it is broken.
func TestBaselineTurnRefusesACallPastItsRounds(t *testing.T) {
	rec := &recordingExecutor{results: []string{"ok"}}
	turn := &baselineTurn{exec: rec.exec, maxCalls: 1}
	assert.True(t, turn.call(context.Background(), ToolDropPlayer, DropPlayerArgs{PlayerID: 1}))
	assert.False(t, turn.call(context.Background(), ToolDropPlayer, DropPlayerArgs{PlayerID: 2}))
	assert.Len(t, rec.calls, 1)
	require.ErrorIs(t, turn.result(nil, "").err, errBaselineCallBudget)
}

// A refused call reports false, so the policy does not count it as done.
func TestBaselineTurnReportsARefusedCall(t *testing.T) {
	rec := &recordingExecutor{results: []string{"error: player not a free agent"}}
	turn := &baselineTurn{exec: rec.exec, maxCalls: 1}
	assert.False(t, turn.call(context.Background(), ToolAddPlayer, AddPlayerArgs{PlayerID: 1}))
	require.NoError(t, turn.result(nil, "").err)
}

// An executor failure fails the call and the turn, the failure wrapped,
// and the call's result is the error the transcript records.
func TestBaselineTurnFailsOnAnExecutorError(t *testing.T) {
	dbDown := errors.New("db down")
	exec := func(context.Context, llm.ToolCall) (string, error) { return "", dbDown }
	turn := &baselineTurn{exec: exec, maxCalls: 1}
	assert.False(t, turn.call(context.Background(), ToolDropPlayer, DropPlayerArgs{PlayerID: 1}))
	require.Len(t, turn.audit, 1)
	assert.Equal(t, toolErrorPrefix+" db down", turn.audit[0].Result)
	err := turn.result(nil, "").err
	require.ErrorIs(t, err, dbDown)
	assert.EqualError(t, err, `tool executor "drop_player": db down`)
}
