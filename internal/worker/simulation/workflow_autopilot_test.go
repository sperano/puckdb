package simulation

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// recordDayActivities scripts ManageRoster, SetAutopilotLineups and
// CollectDayStats to append their names to the returned log, and
// captures every SetAutopilotLineups input.
func (s *SimPoolWorkflowTestSuite) recordDayActivities() (*[]string, *[]SetAutopilotLineupsInput) {
	var calls []string
	var autopilotInputs []SetAutopilotLineupsInput
	s.env.OnActivity(s.acts.ManageRoster, mock.Anything, mock.Anything).Run(func(mock.Arguments) {
		calls = append(calls, activityNameManageRoster)
	}).Return(ManageRosterResult{Passed: true}, nil).Maybe()
	s.env.OnActivity(s.acts.SetAutopilotLineups, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		calls = append(calls, activityNameSetAutopilotLineups)
		autopilotInputs = append(autopilotInputs, args.Get(1).(SetAutopilotLineupsInput))
	}).Return(SetAutopilotLineupsResult{}, nil).Maybe()
	s.env.OnActivity(s.acts.CollectDayStats, mock.Anything, mock.Anything).Run(func(mock.Arguments) {
		calls = append(calls, activityNameCollectDayStats)
	}).Return(CollectDayStatsResult{Skipped: true, SkipReason: SkipReasonNoGames}, nil).Maybe()
	return &calls, &autopilotInputs
}

// An autopilot pool sets the lineups once a day, after every agent's
// turn and before the day is scored, for every agent of the pool.
func (s *SimPoolWorkflowTestSuite) TestAutopilotPool_SetsLineupsAfterTurnsBeforeScoring() {
	t := s.T()
	state := minState()
	state.PoolConfig.MaxSeasonDays = 1
	state.PoolConfig.LineupMode = LineupModeAutopilot
	calls, inputs := s.recordDayActivities()
	s.stubActivityResults(state)

	s.env.ExecuteWorkflow(SimPoolWorkflow, SimPoolWorkflowInput{PoolID: 1})
	require.True(t, s.env.IsWorkflowCompleted())
	require.NoError(t, s.env.GetWorkflowError())

	assert.Equal(t, []string{
		activityNameManageRoster, activityNameManageRoster,
		activityNameSetAutopilotLineups,
		activityNameCollectDayStats,
	}, *calls)
	require.Len(t, *inputs, 1)
	got := (*inputs)[0]
	assert.Equal(t, int32(1), got.PoolID)
	assert.Equal(t, state.SeasonStartDate, got.SimDate)
	assert.Equal(t, state.AgentIDs, got.AgentIDs)
	assert.Equal(t, LineupModeAutopilot, got.PoolConfig.LineupMode)
}

// An agent-mode pool, and a pool whose recorded config predates the
// field (empty mode), never runs the autopilot.
func (s *SimPoolWorkflowTestSuite) TestAgentModePool_NeverRunsAutopilot() {
	for _, mode := range []LineupMode{LineupModeAgent, ""} {
		s.SetupTest()
		t := s.T()
		state := minState()
		state.PoolConfig.MaxSeasonDays = 1
		state.PoolConfig.LineupMode = mode
		calls, _ := s.recordDayActivities()
		s.stubActivityResults(state)

		s.env.ExecuteWorkflow(SimPoolWorkflow, SimPoolWorkflowInput{PoolID: 1})
		require.True(t, s.env.IsWorkflowCompleted())
		require.NoError(t, s.env.GetWorkflowError())
		assert.Equal(t, []string{
			activityNameManageRoster, activityNameManageRoster, activityNameCollectDayStats,
		}, *calls, "mode %q", mode)
	}
}

// A day whose agent turn trips the cost cap stops before the autopilot.
func (s *SimPoolWorkflowTestSuite) TestAutopilotPool_CostCapSkipsAutopilot() {
	t := s.T()
	state := minState()
	state.PoolConfig.LineupMode = LineupModeAutopilot
	autopilotCalls := 0
	s.env.OnActivity(s.acts.ManageRoster, mock.Anything, mock.Anything).
		Return(ManageRosterResult{Skipped: true, SkipReason: SkipReasonCostCapReached}, nil).Maybe()
	s.env.OnActivity(s.acts.SetAutopilotLineups, mock.Anything, mock.Anything).Run(func(mock.Arguments) {
		autopilotCalls++
	}).Return(SetAutopilotLineupsResult{}, nil).Maybe()
	s.stubActivityResults(state)

	s.env.ExecuteWorkflow(SimPoolWorkflow, SimPoolWorkflowInput{PoolID: 1})
	require.True(t, s.env.IsWorkflowCompleted())
	require.NoError(t, s.env.GetWorkflowError())
	assert.Equal(t, 0, autopilotCalls)
}
