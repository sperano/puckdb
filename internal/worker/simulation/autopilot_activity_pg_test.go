package simulation

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/simfixtures"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The autopilot fixture: one pool replaying 2024-10-12 of the fixture
// season. Team 10 hosts team 20 that day; team 30 is idle.
const (
	apSeason     = 20242025
	apPrevSeason = 20232024
	apDay        = "2024-10-12"

	apTeamHome = 10
	apTeamAway = 20
	apTeamIdle = 30

	apGamePrevSeason = 2023020001
	apGameYesterday  = 2024020001
	apGameToday      = 2024020002

	apCenterHome   = 101 // team 10 yesterday: plays today
	apCenterIdle   = 102 // team 30 yesterday, dresses for team 20 today: idle by the schedule
	apDefenseAway  = 103 // only a previous-season game, for team 20: plays today
	apDebutToday   = 104 // first box score is today's: no known team, idle
	apInjured      = 105 // team 10, on IR: never moved
	apGoalieHome   = 201 // team 10, won yesterday
	apGoalieIdle   = 202 // team 30
	apWingIdle     = 106 // the second agent's only player, team 30
	apSkaterGoals  = 2
	apGoalieTOISec = 3600
)

type autopilotFixture struct {
	pool      *pgxpool.Pool
	poolID    int32
	agentID   int32
	idleAgent int32
}

func newAutopilotFixture(t *testing.T) autopilotFixture {
	t.Helper()
	pool := simfixtures.NewPool(t, simfixtures.NewDatabase(t))
	seed := simfixtures.NewSeeder(t, pool)
	f := autopilotFixture{pool: pool, poolID: seed.Pool("autopilot")}
	f.agentID = seed.Agent(simfixtures.Agent{PoolID: f.poolID, TeamName: "Autopilots", Model: raceModel})
	f.idleAgent = seed.Agent(simfixtures.Agent{PoolID: f.poolID, TeamName: "Idlers", Model: raceModel})

	for id, pos := range map[int64]string{
		apCenterHome: "C", apCenterIdle: "C", apDefenseAway: "D", apDebutToday: "C",
		apInjured: "C", apGoalieHome: "G", apGoalieIdle: "G", apWingIdle: "LW",
	} {
		seed.Player(id, "P", "Player", &pos)
	}
	seed.Exec(`INSERT INTO seasons (id, standings_start, standings_end)
		VALUES ($1, DATE '2023-10-10', DATE '2024-04-18')`, apPrevSeason)
	game := `INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
		VALUES ($1, $2, 'regular_season', $3::date, 'OFF', $4, $5)`
	seed.Exec(game, apGamePrevSeason, apPrevSeason, "2023-12-01", apTeamAway, apTeamIdle)
	seed.Exec(game, apGameYesterday, apSeason, "2024-10-11", apTeamHome, apTeamIdle)
	seed.Exec(game, apGameToday, apSeason, apDay, apTeamHome, apTeamAway)

	skater := `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`
	seed.Exec(skater, apGamePrevSeason, apDefenseAway, apTeamAway, true, 1, "D", 0)
	seed.Exec(skater, apGameYesterday, apCenterHome, apTeamHome, true, 2, "C", apSkaterGoals)
	seed.Exec(skater, apGameYesterday, apCenterIdle, apTeamIdle, false, 3, "C", 0)
	seed.Exec(skater, apGameYesterday, apInjured, apTeamHome, true, 4, "C", 0)
	seed.Exec(skater, apGameYesterday, apWingIdle, apTeamIdle, false, 5, "LW", 0)
	// Today's box score must never be read: a debut, and a player who
	// dresses for another club than his last one.
	seed.Exec(skater, apGameToday, apDebutToday, apTeamAway, false, 6, "C", 0)
	seed.Exec(skater, apGameToday, apCenterIdle, apTeamAway, false, 7, "C", 0)
	goalie := `INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, decision, toi_seconds)
		VALUES ($1, $2, $3, $4, $5, $6::goalie_decision, $7)`
	seed.Exec(goalie, apGameYesterday, apGoalieHome, apTeamHome, true, 30, "W", apGoalieTOISec)
	seed.Exec(goalie, apGameYesterday, apGoalieIdle, apTeamIdle, false, 31, "L", apGoalieTOISec)
	// apGoalieIdle starts and wins today for team 20: neither the team
	// nor the win may be read for today's lineup.
	seed.Exec(goalie, apGameToday, apGoalieIdle, apTeamAway, false, 32, "W", apGoalieTOISec)

	roster := `INSERT INTO sim_rosters (pool_id, agent_id, player_id, slot, acquired_at, acquired_via)
		VALUES ($1, $2, $3, $4, DATE '2024-10-04', 'draft')`
	for id, slot := range map[int64]RosterSlot{
		apCenterHome: SlotBN, apCenterIdle: SlotC, apDefenseAway: SlotBN, apDebutToday: SlotBN,
		apInjured: SlotIR, apGoalieHome: SlotBN, apGoalieIdle: SlotG,
	} {
		seed.Exec(roster, f.poolID, f.agentID, id, string(slot))
	}
	seed.Exec(roster, f.poolID, f.idleAgent, apWingIdle, string(SlotBN))
	return f
}

func (f autopilotFixture) input(t *testing.T) SetAutopilotLineupsInput {
	return SetAutopilotLineupsInput{
		PoolID:     f.poolID,
		SimDate:    pgDate(t, apDay),
		PoolConfig: PoolConfig{Season: apSeason, RosterPositions: v1FixedRoster, LineupMode: LineupModeAutopilot},
		AgentIDs:   []int32{f.agentID, f.idleAgent},
	}
}

func (f autopilotFixture) slots(t *testing.T, agentID int32) map[int64]RosterSlot {
	t.Helper()
	rows, err := sqlcdb.New(f.pool).ListSimRosterByAgent(context.Background(),
		sqlcdb.ListSimRosterByAgentParams{PoolID: f.poolID, AgentID: agentID})
	require.NoError(t, err)
	out := make(map[int64]RosterSlot, len(rows))
	for _, r := range rows {
		out[r.PlayerID] = RosterSlot(r.Slot)
	}
	return out
}

func (f autopilotFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, f.pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

func (f autopilotFixture) countTx(t *testing.T, agentID int32, txType TransactionType) int {
	return f.count(t, `SELECT count(*) FROM sim_transactions WHERE pool_id = $1 AND agent_id = $2 AND type = $3`,
		f.poolID, agentID, string(txType))
}

func setAutopilotLineupsOf(a *Activities) func(context.Context, SetAutopilotLineupsInput) (SetAutopilotLineupsResult, error) {
	return a.SetAutopilotLineups
}

// wantAutopilotSlots is the fixture's lineup after the autopilot.
var wantAutopilotSlots = map[int64]RosterSlot{
	apCenterHome: SlotC, apCenterIdle: SlotBN, apDefenseAway: SlotD, apDebutToday: SlotBN,
	apInjured: SlotIR, apGoalieHome: SlotG, apGoalieIdle: SlotBN,
}

func TestListSimPlayersPlayingOnDateReadsOnlyTheSchedule(t *testing.T) {
	t.Parallel()
	f := newAutopilotFixture(t)
	rows, err := sqlcdb.New(f.pool).ListSimPlayersPlayingOnDate(context.Background(), sqlcdb.ListSimPlayersPlayingOnDateParams{
		Season: apSeason, SimDate: pgDate(t, apDay),
		PlayerIds: []int64{apCenterHome, apCenterIdle, apDefenseAway, apDebutToday, apGoalieHome, apGoalieIdle},
	})
	require.NoError(t, err)
	assert.Equal(t, []sqlcdb.ListSimPlayersPlayingOnDateRow{
		{PlayerID: apCenterHome, TeamID: apTeamHome, PlaysToday: true},
		{PlayerID: apCenterIdle, TeamID: apTeamIdle, PlaysToday: false},
		{PlayerID: apDefenseAway, TeamID: apTeamAway, PlaysToday: true},
		{PlayerID: apGoalieHome, TeamID: apTeamHome, PlaysToday: true},
		{PlayerID: apGoalieIdle, TeamID: apTeamIdle, PlaysToday: false},
	}, rows, "the debut has no earlier box score; nobody's team comes from today's, the goalie starting today included")
}

func TestSetAutopilotLineupsSetsLineupOnceUnderRetry(t *testing.T) {
	t.Parallel()
	f := newAutopilotFixture(t)
	acts := &Activities{Queries: sqlcdb.New(f.pool), Tx: NewPgxTransactor(f.pool)}

	res, err := runActivity(acts, setAutopilotLineupsOf, f.input(t))
	require.NoError(t, err)
	assert.Equal(t, SetAutopilotLineupsResult{AgentsChanged: 1}, res)
	assert.Equal(t, wantAutopilotSlots, f.slots(t, f.agentID))

	var txID int32
	var reasoning string
	require.NoError(t, f.pool.QueryRow(context.Background(),
		`SELECT id, reasoning FROM sim_transactions WHERE pool_id = $1 AND agent_id = $2 AND type = 'lineup_set'`,
		f.poolID, f.agentID).Scan(&txID, &reasoning), "exactly one lineup_set")
	assert.Equal(t, AutopilotLineupReasoning, reasoning)
	moved := f.count(t, `SELECT count(*) FROM sim_lineup_moves WHERE transaction_id = $1`, txID)
	assert.Equal(t, 5, moved, "C, D and G in; the idle C and G out; IR and the debut stay")
	assert.Equal(t, 1, f.countTx(t, f.agentID, TransactionTypeAutopilotLineupDone))

	// The idle agent's lineup is already right: a marker, no lineup_set.
	assert.Equal(t, map[int64]RosterSlot{apWingIdle: SlotBN}, f.slots(t, f.idleAgent))
	assert.Equal(t, 0, f.countTx(t, f.idleAgent, TransactionTypeLineupSet))
	assert.Equal(t, 1, f.countTx(t, f.idleAgent, TransactionTypeAutopilotLineupDone))

	// A retry finds both markers and writes nothing.
	again, err := runActivity(acts, setAutopilotLineupsOf, f.input(t))
	require.NoError(t, err)
	assert.Equal(t, SetAutopilotLineupsResult{AlreadySet: 2}, again)
	assert.Equal(t, wantAutopilotSlots, f.slots(t, f.agentID))
	assert.Equal(t, 1, f.countTx(t, f.agentID, TransactionTypeLineupSet))
	assert.Equal(t, 1, f.countTx(t, f.agentID, TransactionTypeAutopilotLineupDone))
	assert.Equal(t, 1, f.countTx(t, f.idleAgent, TransactionTypeAutopilotLineupDone))
}

// An attempt overlapping a commit in flight waits on the winner's marker
// and then writes nothing.
func TestOverlappingAutopilotAttemptsCommitOneLineup(t *testing.T) {
	t.Parallel()
	f := newAutopilotFixture(t)
	in := f.input(t)
	in.AgentIDs = []int32{f.agentID}
	held := newHeldCommitTransactor(f.pool)
	winner := &Activities{Queries: sqlcdb.New(f.pool), Tx: held}
	loser := &Activities{Queries: sqlcdb.New(f.pool), Tx: NewPgxTransactor(f.pool)}

	won, lost, wonErr, lostErr := runOverlapping(
		func() (SetAutopilotLineupsResult, error) { return runActivity(winner, setAutopilotLineupsOf, in) },
		func() (SetAutopilotLineupsResult, error) {
			<-held.held // the winner's marker is written, not committed
			return runActivity(loser, setAutopilotLineupsOf, in)
		},
	)
	require.NoError(t, wonErr)
	require.NoError(t, lostErr)
	assert.Equal(t, SetAutopilotLineupsResult{AgentsChanged: 1}, won)
	assert.Equal(t, SetAutopilotLineupsResult{AlreadySet: 1}, lost)
	assert.Equal(t, wantAutopilotSlots, f.slots(t, f.agentID))
	assert.Equal(t, 1, f.countTx(t, f.agentID, TransactionTypeLineupSet))
	assert.Equal(t, 1, f.countTx(t, f.agentID, TransactionTypeAutopilotLineupDone))
}
