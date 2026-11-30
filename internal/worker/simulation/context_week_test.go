package simulation

import (
	"errors"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (s *BuildContextTestSuite) buildContext(in BuildManageRosterContextInput) (ManageRosterInput, error) {
	future, err := s.env.ExecuteActivity(s.acts.BuildManageRosterContext, in)
	if err != nil {
		return ManageRosterInput{}, err
	}
	var got ManageRosterInput
	return got, future.Get(&got)
}

func nullPos(p sqlcdb.PlayerPosition) sqlcdb.NullPlayerPosition {
	return sqlcdb.NullPlayerPosition{PlayerPosition: p, Valid: true}
}

// Roster rows carry games_next_7_days from the schedule read, and last_7
// and season blocks of their kind; a player without a game gets zeroed
// blocks of their kind.
func (s *BuildContextTestSuite) TestContext_RosterCarriesScheduleAndStats() {
	t := s.T()
	in := s.minimalInput()
	s.queries.listFullRosterByAgent = map[int32][]sqlcdb.SimRoster{in.AgentID: {
		{PlayerID: 1, Slot: string(SlotC)}, {PlayerID: 2, Slot: string(SlotG)},
		{PlayerID: 3, Slot: string(SlotBN)}, {PlayerID: 4, Slot: string(SlotBN)},
	}}
	s.queries.getPlayerByID = map[int64]sqlcdb.Player{
		1: {FirstName: "A", LastName: "Skater", Position: nullPos(sqlcdb.PlayerPositionC)},
		2: {FirstName: "A", LastName: "Goalie", Position: nullPos(sqlcdb.PlayerPositionG)},
		3: {FirstName: "Idle", LastName: "Skater", Position: nullPos(sqlcdb.PlayerPositionD)},
		4: {FirstName: "Idle", LastName: "Goalie", Position: nullPos(sqlcdb.PlayerPositionG)},
	}
	s.queries.playsToday = map[int64]bool{1: true, 2: false}
	s.queries.gamesAhead = map[int64]int32{1: 4, 2: 3}
	s.queries.listFreeAgentSkaterStatsReturn = []sqlcdb.ListSimFreeAgentSkaterStatsRow{{
		PlayerID: 1, RecentGoals: 1, RecentAssists: 2, RecentPlusMinus: -1, RecentPim: 4, RecentPpp: 1, RecentSog: 9,
		SeasonGoals: 10, SeasonAssists: 20, SeasonPlusMinus: 5, SeasonPim: 12, SeasonPpp: 8, SeasonSog: 90,
	}}
	s.queries.listFreeAgentGoalieStatsReturn = []sqlcdb.ListSimFreeAgentGoalieStatsRow{{
		PlayerID: 2, RecentWins: 2, RecentGa: 4, RecentToi: 7200, SeasonWins: 9, SeasonGa: 30, SeasonToi: 36000,
	}}

	got, err := s.buildContext(in)
	require.NoError(t, err)
	rows := got.DailyPrompt.YourRoster
	require.Len(t, rows, 4)
	assert.Equal(t, []int{4, 3, 0, 0}, []int{rows[0].GamesNext7Days, rows[1].GamesNext7Days, rows[2].GamesNext7Days, rows[3].GamesNext7Days})
	assert.Equal(t, map[string]any{"G": 1.0, "A": 2.0, "+/-": -1.0, "PIM": 4.0, "PPP": 1.0, "SOG": 9.0}, rows[0].Last7)
	assert.Equal(t, map[string]any{"G": 10.0, "A": 20.0, "+/-": 5.0, "PIM": 12.0, "PPP": 8.0, "SOG": 90.0}, rows[0].Season)
	assert.Equal(t, map[string]any{"W": 2.0, "GA": 4.0, "GAA": 2.0}, rows[1].Last7)
	assert.Equal(t, map[string]any{"W": 9.0, "GA": 30.0, "GAA": 3.0}, rows[1].Season)
	assert.Equal(t, map[string]any{"G": 0.0, "A": 0.0, "+/-": 0.0, "PIM": 0.0, "PPP": 0.0, "SOG": 0.0}, rows[2].Last7)
	assert.Equal(t, map[string]any{"W": 0.0, "GA": 0.0, "GAA": 0.0}, rows[3].Season)

	require.Len(t, s.queries.listFreeAgentSkaterStatsArgs, 1)
	assert.Equal(t, sqlcdb.ListSimFreeAgentSkaterStatsParams{PlayerIds: []int64{1, 3}, Season: 20242025, GameDate: in.SimDate},
		s.queries.listFreeAgentSkaterStatsArgs[0])
	require.Len(t, s.queries.listFreeAgentGoalieStatsArgs, 1)
	assert.Equal(t, []int64{2, 4}, s.queries.listFreeAgentGoalieStatsArgs[0].PlayerIds)
}

// A failed roster stats read fails the context rather than showing zeros.
func (s *BuildContextTestSuite) TestContext_RosterStatsErrorPropagates() {
	in := s.minimalInput()
	s.queries.listFullRosterByAgent = map[int32][]sqlcdb.SimRoster{in.AgentID: {{PlayerID: 1, Slot: string(SlotC)}}}
	s.queries.getPlayerByID = map[int64]sqlcdb.Player{1: {FirstName: "A", LastName: "B", Position: nullPos(sqlcdb.PlayerPositionC)}}
	s.queries.listFreeAgentSkaterStatsErr = errors.New("stats down")

	_, err := s.buildContext(in)
	require.Error(s.T(), err)
	assert.Contains(s.T(), err.Error(), "simulation: roster stats (agent 7): list roster skater stats: stats down")
}

// So does a failed roster goalie stats read.
func (s *BuildContextTestSuite) TestContext_RosterGoalieStatsErrorPropagates() {
	in := s.minimalInput()
	s.queries.listFullRosterByAgent = map[int32][]sqlcdb.SimRoster{in.AgentID: {{PlayerID: 1, Slot: string(SlotG)}}}
	s.queries.getPlayerByID = map[int64]sqlcdb.Player{1: {FirstName: "A", LastName: "B", Position: nullPos(sqlcdb.PlayerPositionG)}}
	s.queries.listFreeAgentGoalieStatsErr = errors.New("goalie stats down")

	_, err := s.buildContext(in)
	require.Error(s.T(), err)
	assert.Contains(s.T(), err.Error(), "simulation: roster stats (agent 7): list roster goalie stats: goalie stats down")
}

// The ranked free agents carry plays_today and games_next_7_days from
// one schedule read over both lists.
func (s *BuildContextTestSuite) TestContext_TopFreeAgentsCarrySchedule() {
	t := s.T()
	in := s.minimalInput()
	in.FreeAgents = []int64{100, 400}
	s.queries.getPlayerByID = map[int64]sqlcdb.Player{
		100: {FirstName: "Free", LastName: "Skater", Position: nullPos(sqlcdb.PlayerPositionLW)},
		400: {FirstName: "Free", LastName: "Goalie", Position: nullPos(sqlcdb.PlayerPositionG)},
	}
	s.queries.listFreeAgentSkaterStatsReturn = []sqlcdb.ListSimFreeAgentSkaterStatsRow{{PlayerID: 100, RecentGoals: 1}}
	s.queries.listFreeAgentGoalieStatsReturn = []sqlcdb.ListSimFreeAgentGoalieStatsRow{{PlayerID: 400, RecentWins: 1, RecentToi: 3600}}
	s.queries.playsToday = map[int64]bool{100: true, 400: false}
	s.queries.gamesAhead = map[int64]int32{100: 2, 400: 4}

	got, err := s.buildContext(in)
	require.NoError(t, err)
	fa := got.DailyPrompt.TopFreeAgents
	require.Len(t, fa.Skaters, 1)
	require.Len(t, fa.Goalies, 1)
	assert.Equal(t, []any{true, 2}, []any{fa.Skaters[0].PlaysToday, fa.Skaters[0].GamesNext7Days})
	assert.Equal(t, []any{false, 4}, []any{fa.Goalies[0].PlaysToday, fa.Goalies[0].GamesNext7Days})
	assert.Equal(t, []sqlcdb.ListSimPlayersPlayingOnDateParams{
		{Season: 20242025, SimDate: in.SimDate, PlayerIds: []int64{100, 400}, HorizonDays: gamesAheadDays},
	}, s.queries.playsTodayFake.args, "the empty roster reads no schedule; the free agents read it once")
}

func (s *BuildContextTestSuite) TestContext_FreeAgentScheduleErrorPropagates() {
	in := s.minimalInput()
	in.FreeAgents = []int64{100}
	s.queries.getPlayerByID = map[int64]sqlcdb.Player{100: {FirstName: "F", LastName: "A", Position: nullPos(sqlcdb.PlayerPositionC)}}
	s.queries.listFreeAgentSkaterStatsReturn = []sqlcdb.ListSimFreeAgentSkaterStatsRow{{PlayerID: 100, RecentGoals: 1}}
	s.queries.playsTodayFake.err = errors.New("schedule down")

	_, err := s.buildContext(in)
	require.Error(s.T(), err)
	assert.Contains(s.T(), err.Error(), "simulation: load top free agents: simulation: free agent schedule: list players playing on date: schedule down")
}

// your_resolved_claims lists the claims resolved since the previous
// turn: the window opens one turn interval before the sim date (7 days
// in a weekly pool, 1 in a daily one) and names the drop player.
func (s *BuildContextTestSuite) TestContext_ResolvedClaimsSinceLastTurn() {
	for cadence, since := range map[TurnCadence]string{TurnCadenceWeekly: "2025-01-03", TurnCadenceDaily: "2025-01-09"} {
		s.SetupTest()
		t := s.T()
		in := s.minimalInput()
		in.PoolConfig.LineupMode = LineupModeAutopilot
		in.PoolConfig.TurnCadence = cadence
		s.queries.getPlayerByID = map[int64]sqlcdb.Player{
			1: {FirstName: "Won", LastName: "Claim"}, 2: {FirstName: "Dropped", LastName: "Guy"}, 3: {FirstName: "Lost", LastName: "Claim"},
		}
		s.queries.listResolvedByAgentRows = []sqlcdb.SimWaiverClaim{
			{PlayerID: 1, DropPlayerID: pgtype.Int8{Int64: 2, Valid: true}, Status: "won", ResolvedAt: pgDate(t, "2025-01-05")},
			{PlayerID: 3, Status: "lost", ResolvedAt: pgDate(t, "2025-01-10")},
		}

		got, err := s.buildContext(in)
		require.NoError(t, err)
		assert.Equal(t, []sqlcdb.ListSimWaiverClaimsResolvedByAgentParams{
			{PoolID: 1, AgentID: 7, Since: pgDate(t, since), SimDate: in.SimDate},
		}, s.queries.listResolvedByAgentArgs, "cadence %s", cadence)
		assert.Equal(t, []ResolvedClaimRow{
			{Player: "Won Claim", ID: 1, Status: "won", ResolvedOn: "2025-01-05", DropPlayer: "Dropped Guy"},
			{Player: "Lost Claim", ID: 3, Status: "lost", ResolvedOn: "2025-01-10"},
		}, got.DailyPrompt.ResolvedClaims, "cadence %s", cadence)
	}
}

func (s *BuildContextTestSuite) TestContext_ResolvedClaimsErrors() {
	for name, tc := range map[string]struct {
		setup func(q *rosterContextQueriesFake)
		want  string
	}{
		"query": {func(q *rosterContextQueriesFake) { q.listResolvedByAgentErr = errors.New("claims down") },
			"simulation: load resolved claims: claims down"},
		"player batch": {func(q *rosterContextQueriesFake) {
			q.listResolvedByAgentRows = []sqlcdb.SimWaiverClaim{{PlayerID: 9, Status: "lost"}}
			q.getPlayerErr = errors.New("players down")
		}, "simulation: load resolved claims: batch load resolved-claim players: players down"},
		"missing player": {func(q *rosterContextQueriesFake) {
			q.listResolvedByAgentRows = []sqlcdb.SimWaiverClaim{{PlayerID: 9, Status: "lost"}}
		}, "simulation: load resolved claims: get claimed player 9: not found"},
		"missing drop player": {func(q *rosterContextQueriesFake) {
			q.getPlayerByID = map[int64]sqlcdb.Player{9: {FirstName: "A", LastName: "B"}}
			q.listResolvedByAgentRows = []sqlcdb.SimWaiverClaim{{PlayerID: 9, DropPlayerID: pgtype.Int8{Int64: 8, Valid: true}, Status: "won"}}
		}, "simulation: load resolved claims: get claim drop player 8: not found"},
	} {
		s.SetupTest()
		tc.setup(s.queries)
		_, err := s.buildContext(s.minimalInput())
		require.Error(s.T(), err, name)
		assert.Contains(s.T(), err.Error(), tc.want, name)
	}
}

// A weekly pool's context names the next turn, 7 days on, unless it
// falls after the window's last day; a daily pool's leaves it out.
func (s *BuildContextTestSuite) TestContext_NextTurnInWeeklyPoolsOnly() {
	t := s.T()
	in := s.minimalInput()
	in.PoolConfig.LineupMode = LineupModeAutopilot
	in.PoolConfig.TurnCadence = TurnCadenceWeekly
	got, err := s.buildContext(in)
	require.NoError(t, err)
	assert.Equal(t, "2025-01-17", got.DailyPrompt.NextTurn)

	s.SetupTest()
	in.LastDay = pgDate(t, "2025-01-16")
	got, err = s.buildContext(in)
	require.NoError(t, err)
	assert.Empty(t, got.DailyPrompt.NextTurn, "no next turn past the window's last day")

	s.SetupTest()
	got, err = s.buildContext(s.minimalInput())
	require.NoError(t, err)
	assert.Empty(t, got.DailyPrompt.NextTurn)
}
