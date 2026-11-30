package simulation

import (
	"context"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// cadenceDayLog records, per activity, the sim dates it ran for.
type cadenceDayLog struct {
	waivers    []string
	freeAgents []string
	contexts   []string
	lastDays   []string
	turns      []string
	autopilot  []string
	collected  []string
}

// recordCadenceDays scripts ProcessWaivers, BuildFreeAgentPool,
// BuildManageRosterContext, ManageRoster, SetAutopilotLineups and
// CollectDayStats to log the dates they ran for, and the window's last
// day each context was built with.
func (s *SimPoolWorkflowTestSuite) recordCadenceDays() *cadenceDayLog {
	log := &cadenceDayLog{}
	s.env.OnActivity(s.acts.ProcessWaivers, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in ProcessWaiversInput) (ProcessWaiversResult, error) {
			log.waivers = append(log.waivers, in.SimDate.Time.Format(time.DateOnly))
			return ProcessWaiversResult{Skipped: true}, nil
		}).Maybe()
	s.env.OnActivity(s.acts.BuildFreeAgentPool, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in BuildFreeAgentPoolInput) (BuildFreeAgentPoolResult, error) {
			log.freeAgents = append(log.freeAgents, in.SimDate.Time.Format(time.DateOnly))
			return BuildFreeAgentPoolResult{}, nil
		}).Maybe()
	s.env.OnActivity(s.acts.BuildManageRosterContext, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in BuildManageRosterContextInput) (ManageRosterInput, error) {
			log.contexts = append(log.contexts, in.SimDate.Time.Format(time.DateOnly))
			log.lastDays = append(log.lastDays, in.LastDay.Time.Format(time.DateOnly))
			return ManageRosterInput{TurnScope: in.TurnScope}, nil
		}).Maybe()
	s.env.OnActivity(s.acts.ManageRoster, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in ManageRosterInput) (ManageRosterResult, error) {
			log.turns = append(log.turns, in.SimDate.Time.Format(time.DateOnly))
			return ManageRosterResult{Passed: true}, nil
		}).Maybe()
	s.env.OnActivity(s.acts.SetAutopilotLineups, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in SetAutopilotLineupsInput) (SetAutopilotLineupsResult, error) {
			log.autopilot = append(log.autopilot, in.SimDate.Time.Format(time.DateOnly))
			return SetAutopilotLineupsResult{}, nil
		}).Maybe()
	s.env.OnActivity(s.acts.CollectDayStats, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in CollectDayStatsInput) (CollectDayStatsResult, error) {
			log.collected = append(log.collected, in.SimDate.Time.Format(time.DateOnly))
			return CollectDayStatsResult{Skipped: true, SkipReason: SkipReasonNoGames}, nil
		}).Maybe()
	return log
}

// datesFrom lists n consecutive dates from start, every step days.
func datesFrom(start string, n, step int) []string {
	d, _ := time.Parse(time.DateOnly, start)
	out := make([]string, n)
	for i := range out {
		out[i] = d.AddDate(0, 0, i*step).Format(time.DateOnly)
	}
	return out
}

// weeklyState is a two-agent weekly autopilot pool whose window starts
// on Wednesday 2024-10-09.
func weeklyState(days int) LoadPoolStateResult {
	state := minState()
	state.PoolConfig.LineupMode = LineupModeAutopilot
	state.PoolConfig.TurnCadence = TurnCadenceWeekly
	state.SeasonStartDate = pgDate(must, "2024-10-09")
	state.SeasonEndDate = addDays(state.SeasonStartDate, days-1)
	return state
}

// A weekly pool whose window starts on a Wednesday gives its agents a
// turn on the first day and every 7th day after it (Wednesdays), while
// waivers, the free-agent pool, the autopilot and the day's scoring run
// every day; each context carries the window's last day.
func (s *SimPoolWorkflowTestSuite) TestWeeklyPool_TurnsOnlyOnTurnDaysWhileDaysRunDaily() {
	t := s.T()
	const days = 15
	log := s.recordCadenceDays()
	s.stubActivityResults(weeklyState(days))

	s.env.ExecuteWorkflow(SimPoolWorkflow, SimPoolWorkflowInput{PoolID: 1})
	require.True(t, s.env.IsWorkflowCompleted())
	require.NoError(t, s.env.GetWorkflowError())

	turnDays := []string{"2024-10-09", "2024-10-16", "2024-10-23"}
	everyDay := datesFrom("2024-10-09", days, 1)
	assert.Equal(t, []string{turnDays[0], turnDays[0], turnDays[1], turnDays[1], turnDays[2], turnDays[2]},
		log.turns, "both agents, on turn days only")
	assert.Equal(t, log.turns, log.contexts, "no context is built on other days")
	lastDay := everyDay[days-1]
	assert.Equal(t, []string{lastDay, lastDay, lastDay, lastDay, lastDay, lastDay}, log.lastDays)
	assert.Equal(t, everyDay, log.waivers)
	assert.Equal(t, everyDay, log.freeAgents)
	assert.Equal(t, everyDay, log.autopilot)
	assert.Equal(t, everyDay, log.collected)
}

// A run resumed by Continue-As-New (DayCount back to 0, SimDate 30 days
// into the window) keeps counting turn days from the window start: day
// 30 is no turn day, days 35 and 42 are.
func (s *SimPoolWorkflowTestSuite) TestWeeklyPool_TurnDaysSurviveContinueAsNew() {
	t := s.T()
	const days = 45
	state := weeklyState(days)
	log := s.recordCadenceDays()
	s.stubActivityResults(state)

	resume := addDays(state.SeasonStartDate, ContinueAsNewDayThreshold)
	s.env.ExecuteWorkflow(SimPoolWorkflow, SimPoolWorkflowInput{PoolID: 1, SimDate: resume})
	require.True(t, s.env.IsWorkflowCompleted())
	require.NoError(t, s.env.GetWorkflowError())

	day := func(n int) string { return addDays(state.SeasonStartDate, n).Time.Format(time.DateOnly) }
	assert.Equal(t, []string{day(35), day(35), day(42), day(42)}, log.turns)
	assert.Equal(t, datesFrom(day(ContinueAsNewDayThreshold), days-ContinueAsNewDayThreshold, 1), log.collected)
}

// A daily pool (the default, an empty cadence included) still gives
// every agent a turn every day.
func (s *SimPoolWorkflowTestSuite) TestDailyPool_TurnsEveryDay() {
	for _, cadence := range []TurnCadence{TurnCadenceDaily, ""} {
		s.SetupTest()
		t := s.T()
		state := minState()
		state.PoolConfig.TurnCadence = cadence
		log := s.recordCadenceDays()
		s.stubActivityResults(state)

		s.env.ExecuteWorkflow(SimPoolWorkflow, SimPoolWorkflowInput{PoolID: 1})
		require.True(t, s.env.IsWorkflowCompleted())
		require.NoError(t, s.env.GetWorkflowError())
		var want []string
		for _, d := range datesFrom("2024-10-08", 3, 1) {
			want = append(want, d, d)
		}
		assert.Equal(t, want, log.turns, "cadence %q", cadence)
	}
}
