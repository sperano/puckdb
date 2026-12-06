package simulation

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

// The baseline agents below run through the production agent factory
// (Activities.AgentFactory nil → NewAgent) and the activities' own
// executors and commits, over the query fakes.

func baselineAgentConfig(policy BaselinePolicy) AgentConfig {
	return AgentConfig{Provider: ProviderBaseline, Model: string(policy)}
}

// requireZeroSpend checks every pool spend increment of the turn is zero.
func requireZeroSpend(t *testing.T, pool *poolFake) {
	t.Helper()
	for _, call := range pool.incrementCostCalls {
		cost, err := pgconv.NumericToFloat(call.TotalLLMCostUSD)
		require.NoError(t, err)
		assert.Zero(t, cost)
	}
}

func TestBaselineDraftPickCommitsThePolicyPick(t *testing.T) {
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	q := newDraftQueriesFake()
	q.getDraftPickErr = pgx.ErrNoRows
	acts := draftActivity{q: q, tx: &stubTransactor[draftPickQueries]{queries: q}, agents: &Activities{}, research: &researchQueriesFake{}}
	env.RegisterActivity(acts.DraftPick)

	in := baselineDraftFixture(map[string]int{"C": 0, "LW": 0, "RW": 0, "D": 1, "G": 2})
	in.PoolID, in.AgentID, in.Round, in.Pick = 1, 7, 2, 1
	in.SimDate = pgDate(t, "2024-10-08")
	in.PoolConfig = PoolConfig{Season: 20242025, NumTeams: 2}
	in.AgentConfig = baselineAgentConfig(BaselinePuntGoalies)
	in.AvailableIDs = []int64{1, 2, 3, 4, 10, 11}

	future, err := env.ExecuteActivity(acts.DraftPick, in)
	require.NoError(t, err)
	var got DraftPickResult
	require.NoError(t, future.Get(&got))
	assert.Equal(t, DraftPickResult{PlayerID: 2}, got, "the D, not the goalie the need favours")

	require.Len(t, q.insertDraftPickCalls, 1)
	assert.Equal(t, baselineDraftReason(BaselinePuntGoalies), q.insertDraftPickCalls[0].Reasoning)
	require.Len(t, q.insertToolCallCalls, 1)
	assert.Equal(t, ToolDraftPlayer, q.insertToolCallCalls[0].ToolName)
	assert.Equal(t, string(ToolCallOutcomeAccepted), q.insertToolCallCalls[0].Outcome)
	require.Len(t, q.insertTurnCalls, 1)
	assert.Equal(t, string(TurnStatusOK), q.insertTurnCalls[0].Status)
	assert.Equal(t, ProviderBaseline, q.insertTurnCalls[0].Provider)
	requireZeroSpend(t, q.poolFake)
}

// A pick the draft no longer offers is refused by the executor like a
// model's, and the activity's fallback picks instead.
func TestBaselineDraftPickRefusedByTheExecutorFallsBack(t *testing.T) {
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	q := newDraftQueriesFake()
	q.getDraftPickErr = pgx.ErrNoRows
	acts := draftActivity{q: q, tx: &stubTransactor[draftPickQueries]{queries: q}, agents: &Activities{}, research: &researchQueriesFake{}}
	env.RegisterActivity(acts.DraftPick)

	in := baselineDraftFixture(map[string]int{"D": 1})
	in.PoolID, in.AgentID, in.Round, in.Pick = 1, 7, 1, 1
	in.SimDate = pgDate(t, "2024-10-08")
	in.PoolConfig = PoolConfig{Season: 20242025, NumTeams: 2}
	in.AgentConfig = baselineAgentConfig(BaselineBestAvailable)
	in.AvailableIDs = []int64{4}

	future, err := env.ExecuteActivity(acts.DraftPick, in)
	require.NoError(t, err)
	var got DraftPickResult
	require.NoError(t, future.Get(&got))
	assert.True(t, got.UsedFallback)
	require.Len(t, q.insertToolCallCalls, 2)
	assert.Equal(t, string(ToolCallOutcomeValidationRejected), q.insertToolCallCalls[0].Outcome)
}

func TestBaselineManageRosterCommitsTheStreamerTurn(t *testing.T) {
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	q := newManageQueriesFake()
	q.deleteRosterRowsDefault = 1
	acts := manageActivity{q: q, tx: &stubTransactor[manageRosterQueries]{queries: q}, agents: &Activities{}, research: &researchQueriesFake{}}
	env.RegisterActivity(acts.ManageRoster)

	in := baselineDailyFixture()
	in.SimDate = pgDate(t, "2024-11-15")

	future, err := env.ExecuteActivity(acts.ManageRoster, in)
	require.NoError(t, err)
	var got ManageRosterResult
	require.NoError(t, future.Get(&got))
	assert.Equal(t, ManageRosterResult{ActionsApplied: 2}, got)

	require.Len(t, q.insertAddCalls, 1)
	assert.Equal(t, dailyFreeLW, q.insertAddCalls[0].PlayerID.Int64)
	assert.Equal(t, dailyBenchC, q.insertAddCalls[0].DropPlayerID.Int64)
	require.Len(t, q.insertLineupMoveCalls, 1)
	assert.Equal(t, dailyFreeLW, q.insertLineupMoveCalls[0].PlayerID)
	assert.Equal(t, string(SlotLW), q.insertLineupMoveCalls[0].ToSlot)
	require.Len(t, q.insertToolCallCalls, 2)
	for _, call := range q.insertToolCallCalls {
		assert.Equal(t, string(ToolCallOutcomeAccepted), call.Outcome, call.ToolName)
	}
	require.Len(t, q.insertDailyTurnDoneCalls, 1)
	requireZeroSpend(t, q.poolFake)
}

func TestBaselinePickTeamNameCommitsThePolicyName(t *testing.T) {
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	q := newTeamNameQueriesFake()
	acts := teamNameActivity{q: q, tx: &stubTransactor[teamNameQueries]{queries: q}, agents: &Activities{}}
	env.RegisterActivity(acts.PickTeamName)

	future, err := env.ExecuteActivity(acts.PickTeamName, PickTeamNameInput{
		PoolID: 1, AgentID: 9, AgentConfig: baselineAgentConfig(BaselineBestAvailable), NumTeams: 2,
	})
	require.NoError(t, err)
	var got PickTeamNameResult
	require.NoError(t, future.Get(&got))

	require.Len(t, q.setTeamNameCalls, 1)
	assert.Equal(t, "Best Available #9", q.setTeamNameCalls[0].TeamName)
	assert.Equal(t, "best-available", q.setTeamNameCalls[0].StrategySummary)
	requireZeroSpend(t, q.poolFake)
}

// runPuntGoaliesDraft runs one punt-goalies DraftPick needing two goalies
// and a D, with only the goalies offered and the given skaters taken.
func runPuntGoaliesDraft(t *testing.T, taken ...int64) (*draftQueriesFake, DraftPickResult, error) {
	t.Helper()
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	q := newDraftQueriesFake()
	q.getDraftPickErr = pgx.ErrNoRows
	acts := draftActivity{q: q, tx: &stubTransactor[draftPickQueries]{queries: q}, agents: &Activities{}, research: &researchQueriesFake{}}
	env.RegisterActivity(acts.DraftPick)

	in := baselineDraftFixture(map[string]int{"D": 1, "G": 2}, taken...)
	in.PoolID, in.AgentID, in.Round, in.Pick = 1, 7, 3, 1
	in.SimDate = pgDate(t, "2024-10-08")
	in.PoolConfig = PoolConfig{Season: 20242025, NumTeams: 2}
	in.AgentConfig = baselineAgentConfig(BaselinePuntGoalies)
	in.AvailableIDs = []int64{10, 11}

	future, err := env.ExecuteActivity(acts.DraftPick, in)
	if err != nil {
		return q, DraftPickResult{}, err
	}
	var got DraftPickResult
	return q, got, future.Get(&got)
}

// The executor refuses the punter's skater pick: the activity falls back
// to the punter's own policy, a skater, not to the goalie the remaining
// need favours.
func TestPuntGoaliesRefusedPickFallsBackToASkater(t *testing.T) {
	q, got, err := runPuntGoaliesDraft(t)
	require.NoError(t, err)
	assert.Equal(t, DraftPickResult{PlayerID: 2, UsedFallback: true}, got)
	require.Len(t, q.insertDraftPickCalls, 1)
	assert.Equal(t, int64(2), q.insertDraftPickCalls[0].PlayerID.Int64)
}

// With every skater taken, the punter's turn makes no call and the
// fallback finds no skater either: the pick fails like an empty pool
// instead of drafting one of the goalies still offered.
func TestPuntGoaliesWithNoSkaterLeftDraftsNoGoalie(t *testing.T) {
	q, _, err := runPuntGoaliesDraft(t, 1, 2, 3, 4)
	require.ErrorContains(t, err, "no draftable player available")
	assert.Empty(t, q.insertDraftPickCalls)
	assert.Empty(t, q.insertRosterCalls)
}
