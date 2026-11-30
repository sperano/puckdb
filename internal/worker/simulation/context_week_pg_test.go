package simulation

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// games_ahead counts the regular-season games of the season from the sim
// date through the 6 days after it: today's and the 6th day's game
// count; yesterday's, the 7th day's, a preseason game and another
// season's game in the window do not.
func TestListSimPlayersPlayingOnDateCountsGamesAhead(t *testing.T) {
	t.Parallel()
	f := newAutopilotFixture(t)
	game := `INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
		VALUES ($1, $2, $3::game_type, $4::date, 'FUT', $5, $6)`
	for _, g := range []struct {
		id     int64
		season int
		kind   string
		date   string
		home   int
		away   int
	}{
		{2024020010, apSeason, "regular_season", "2024-10-18", apTeamIdle, apTeamHome}, // day 6: counts
		{2024020011, apSeason, "regular_season", "2024-10-19", apTeamHome, apTeamIdle}, // day 7: next window
		{2024010001, apSeason, "preseason", "2024-10-14", apTeamHome, apTeamIdle},
		{2023020099, apPrevSeason, "regular_season", "2024-10-15", apTeamHome, apTeamIdle},
	} {
		_, err := f.pool.Exec(context.Background(), game, g.id, g.season, g.kind, g.date, g.home, g.away)
		require.NoError(t, err)
	}

	rows, err := sqlcdb.New(f.pool).ListSimPlayersPlayingOnDate(context.Background(), sqlcdb.ListSimPlayersPlayingOnDateParams{
		Season: apSeason, SimDate: pgDate(t, apDay), HorizonDays: gamesAheadDays,
		PlayerIds: []int64{apCenterHome, apCenterIdle, apDefenseAway},
	})
	require.NoError(t, err)
	assert.Equal(t, []sqlcdb.ListSimPlayersPlayingOnDateRow{
		{PlayerID: apCenterHome, TeamID: apTeamHome, PlaysToday: true, GamesAhead: 2},
		{PlayerID: apCenterIdle, TeamID: apTeamIdle, PlaysToday: false, GamesAhead: 1},
		{PlayerID: apDefenseAway, TeamID: apTeamAway, PlaysToday: true, GamesAhead: 1},
	}, rows)
}

// ListSimWaiverClaimsResolvedByAgent returns the agent's resolved claims
// with resolved_at in (since, sim_date], oldest first: not a pending
// claim, not one resolved on the since day or after the sim date, and
// not another agent's.
func TestListSimWaiverClaimsResolvedByAgentWindow(t *testing.T) {
	t.Parallel()
	f := newAutopilotFixture(t)
	claim := `INSERT INTO sim_waiver_claims (pool_id, agent_id, player_id, filed_date, process_date, status, resolved_at)
		VALUES ($1, $2, $3, DATE '2024-10-01', DATE '2024-10-03', $4, $5::date)`
	for _, c := range []struct {
		agent    int32
		player   int64
		status   string
		resolved *string
	}{
		{f.agentID, apCenterHome, "won", ptr("2024-10-12")},
		{f.agentID, apCenterIdle, "lost", ptr("2024-10-06")},
		{f.agentID, apDefenseAway, "cancelled", ptr("2024-10-05")}, // the since day: seen at that turn
		{f.agentID, apGoalieIdle, "cancelled", ptr("2024-10-07")},
		{f.agentID, apDebutToday, "lost", ptr("2024-10-13")}, // after the sim date
		{f.agentID, apInjured, "pending", nil},
		{f.idleAgent, apWingIdle, "won", ptr("2024-10-08")},
	} {
		_, err := f.pool.Exec(context.Background(), claim, f.poolID, c.agent, c.player, c.status, c.resolved)
		require.NoError(t, err)
	}

	rows, err := sqlcdb.New(f.pool).ListSimWaiverClaimsResolvedByAgent(context.Background(), sqlcdb.ListSimWaiverClaimsResolvedByAgentParams{
		PoolID: f.poolID, AgentID: f.agentID, Since: pgDate(t, "2024-10-05"), SimDate: pgDate(t, apDay),
	})
	require.NoError(t, err)
	got := make([][2]any, len(rows))
	for i, r := range rows {
		got[i] = [2]any{r.PlayerID, r.Status}
	}
	assert.Equal(t, [][2]any{{int64(apCenterIdle), "lost"}, {int64(apGoalieIdle), "cancelled"}, {int64(apCenterHome), "won"}}, got)
}

// The database refuses a weekly pool whose lineups the agents set.
func TestSimPoolsRejectWeeklyTurnsWithoutAutopilot(t *testing.T) {
	t.Parallel()
	f := newAutopilotFixture(t)
	_, err := f.pool.Exec(context.Background(),
		`UPDATE sim_pools SET turn_cadence = 'weekly', lineup_mode = 'agent' WHERE id = $1`, f.poolID)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "ck_sim_pools_weekly_turns_autopilot", pgErr.ConstraintName)

	_, err = f.pool.Exec(context.Background(),
		`UPDATE sim_pools SET turn_cadence = 'weekly', lineup_mode = 'autopilot' WHERE id = $1`, f.poolID)
	require.NoError(t, err)
}

func ptr(s string) *string { return &s }
