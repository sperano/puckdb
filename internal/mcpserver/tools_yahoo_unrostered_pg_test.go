package mcpserver

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PostgreSQL fixture of the unrostered queries, in season 3008-3009 so no
// other fixture's games count: league pgUnrosteredLeague, as-of day
// pgUnrosteredAsOf with a recent window of pgUnrosteredRecentDays (09-29
// through 10-05). Games: one long before the window, one on its first day,
// one on the as-of day, one after it and one playoff game in the window.
const (
	pgUnrosteredLeague      int32 = 990791
	pgUnrosteredLeagueKey         = "466.l.990791"
	pgUnrosteredTeam        int32 = 1
	pgUnrosteredSeason      int32 = 30083009
	pgUnrosteredAsOf              = "3008-10-05"
	pgUnrosteredRecentDays  int32 = 7
	pgUnrosteredFreeSkater  int32 = 990791001
	pgUnrosteredOwnedSkater int32 = 990791002
	pgUnrosteredFreeGoalie  int32 = 990791003
	pgUnrosteredDroppedGoal int32 = 990791004
	pgUnrosteredGameEarly   int64 = 990791101
	pgUnrosteredGameWindow  int64 = 990791102
	pgUnrosteredGameAsOf    int64 = 990791103
	pgUnrosteredGameAfter   int64 = 990791104
	pgUnrosteredGamePlayoff int64 = 990791105
	pgUnrosteredGameOutside int64 = 990791106
	pgUnrosteredNHLTeam     int64 = 990791
	pgUnrosteredNHLOpponent int64 = 990792
	pgUnrosteredReliefTOI         = minGoalieAppearanceSeconds - 1
	pgUnrosteredFullGameTOI       = 3600
	pgUnrosteredResultLimit int32 = 10
)

var pgUnrosteredGames = []int64{pgUnrosteredGameEarly, pgUnrosteredGameWindow, pgUnrosteredGameAsOf,
	pgUnrosteredGameAfter, pgUnrosteredGamePlayoff, pgUnrosteredGameOutside}

func cleanupUnrosteredFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	_, err := pool.Exec(ctx, `DELETE FROM games WHERE id = ANY($1)`, pgUnrosteredGames)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `DELETE FROM yahoo_leagues WHERE id = $1`, pgUnrosteredLeague)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `DELETE FROM players WHERE id = ANY($1)`,
		[]int32{pgUnrosteredFreeSkater, pgUnrosteredOwnedSkater, pgUnrosteredFreeGoalie, pgUnrosteredDroppedGoal})
	require.NoError(t, err)
}

func seedUnrosteredFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := pool.Exec(context.Background(), sql, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO yahoo_leagues (id, league_key, name, season) VALUES ($1, $2, 'Unrostered test', 3008)`,
		pgUnrosteredLeague, pgUnrosteredLeagueKey)
	exec(`INSERT INTO yahoo_teams (league_id, id, team_key, name) VALUES ($1, $2, $3, 'T')`,
		pgUnrosteredLeague, pgUnrosteredTeam, fmt.Sprintf("%s.t.%d", pgUnrosteredLeagueKey, pgUnrosteredTeam))
	exec(`INSERT INTO players (id, yahoo_id, first_name, last_name, position) VALUES
		($1, $1, 'Fay', 'Free', 'C'), ($2, $2, 'Oz', 'Owned', 'C'), ($3, $3, 'Gus', 'Goalie', 'G'), ($4, $4, 'Dot', 'Dropped', 'G')`,
		pgUnrosteredFreeSkater, pgUnrosteredOwnedSkater, pgUnrosteredFreeGoalie, pgUnrosteredDroppedGoal)
	// Owned is rostered on the as-of day; Dropped only the day before.
	for _, r := range []struct {
		player int32
		date   string
	}{{pgUnrosteredOwnedSkater, pgUnrosteredAsOf}, {pgUnrosteredDroppedGoal, "3008-10-04"}} {
		exec(`INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, player_key, selected_position)
			VALUES ($1, $2, $3, $4, $5, 'BN')`, pgUnrosteredLeague, pgUnrosteredTeam, r.date, r.player, fmt.Sprintf("466.p.%d", r.player))
	}
	for _, g := range []struct {
		id         int64
		date, kind string
	}{
		{pgUnrosteredGameEarly, "3008-09-01", "regular_season"},
		{pgUnrosteredGameOutside, "3008-09-28", "regular_season"},
		{pgUnrosteredGameWindow, "3008-09-29", "regular_season"},
		{pgUnrosteredGameAsOf, pgUnrosteredAsOf, "regular_season"},
		{pgUnrosteredGameAfter, "3008-10-06", "regular_season"},
		{pgUnrosteredGamePlayoff, "3008-10-01", "playoffs"},
	} {
		exec(`INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
			VALUES ($1, $2, $3, $4, 'OFF', $5, $6)`, g.id, pgUnrosteredSeason, g.kind, g.date, pgUnrosteredNHLTeam, pgUnrosteredNHLOpponent)
	}
	// Free scores 1 goal in each counted game (early, outside, window,
	// as-of) and 10 in each left-out one (after, playoff); Owned scores in
	// the as-of game.
	exec(`INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals, assists, points,
		plus_minus, penalty_minutes, power_play_points, shots_on_goal, hits, blocked_shots, toi_seconds) VALUES
		($1, $7, $9, TRUE, 9, 'C', 1, 0, 1, 0, 0, 0, 2, 0, 0, 900),
		($2, $7, $9, TRUE, 9, 'C', 1, 0, 1, 0, 0, 0, 2, 0, 0, 900),
		($3, $7, $9, TRUE, 9, 'C', 1, 1, 2, 0, 0, 1, 3, 0, 0, 900),
		($4, $7, $9, TRUE, 9, 'C', 1, 0, 1, 0, 0, 0, 3, 0, 0, 900),
		($5, $7, $9, TRUE, 9, 'C', 10, 0, 10, 0, 0, 0, 10, 0, 0, 900),
		($6, $7, $9, TRUE, 9, 'C', 10, 0, 10, 0, 0, 0, 10, 0, 0, 900),
		($4, $8, $9, TRUE, 8, 'C', 5, 0, 5, 0, 0, 0, 5, 0, 0, 900)`,
		pgUnrosteredGameEarly, pgUnrosteredGameOutside, pgUnrosteredGameWindow, pgUnrosteredGameAsOf, pgUnrosteredGameAfter,
		pgUnrosteredGamePlayoff, pgUnrosteredFreeSkater, pgUnrosteredOwnedSkater, pgUnrosteredNHLTeam)
	// Goalie starts early (W, 2 GA on 30) and in the window (L, 4 GA on
	// 25), relieves in the as-of game under the minimum, and starts after
	// the as-of day. Dropped wins the as-of game.
	exec(`INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, decision, starter,
		shots_against, saves, goals_against, toi_seconds) VALUES
		($1, $5, $7, TRUE, 30, 'W', TRUE, 30, 28, 2, $8),
		($2, $5, $7, TRUE, 30, 'L', TRUE, 25, 21, 4, $8),
		($3, $5, $7, TRUE, 30, NULL, FALSE, 5, 0, 5, $9),
		($4, $5, $7, TRUE, 30, 'W', TRUE, 40, 40, 0, $8),
		($3, $6, $7, TRUE, 31, 'W', TRUE, 20, 19, 1, $8)`,
		pgUnrosteredGameEarly, pgUnrosteredGameWindow, pgUnrosteredGameAsOf, pgUnrosteredGameAfter,
		pgUnrosteredFreeGoalie, pgUnrosteredDroppedGoal, pgUnrosteredNHLTeam, pgUnrosteredFullGameTOI, pgUnrosteredReliefTOI)
}

func openUnrosteredFixture(t *testing.T) *sqlcdb.Queries {
	t.Helper()
	pool := pgtest.Open(t)
	cleanupUnrosteredFixture(t, pool)
	t.Cleanup(func() { cleanupUnrosteredFixture(t, pool) })
	seedUnrosteredFixture(t, pool)
	return sqlcdb.New(pool)
}

func TestGetUnrosteredSkatersCountsSeasonToDateAndRecentWindow(t *testing.T) {
	q := openUnrosteredFixture(t)
	rows, err := q.GetUnrosteredSkaters(context.Background(), sqlcdb.GetUnrosteredSkatersParams{
		AsOf: mustDate(pgUnrosteredAsOf), RecentDays: pgUnrosteredRecentDays, Season: pgUnrosteredSeason,
		LeagueID: pgUnrosteredLeague, ResultLimit: pgUnrosteredResultLimit,
	})
	require.NoError(t, err)
	require.Len(t, rows, 1, "the skater rostered on the as-of day is left out")
	free := rows[0]
	assert.Equal(t, int64(pgUnrosteredFreeSkater), free.PlayerID)
	assert.Equal(t, pgUnrosteredNHLTeam, free.LastTeamID)
	assert.Equal(t, int64(4), free.Gp, "regular-season games through the as-of day, before the window included")
	assert.Equal(t, int64(4), free.Goals)
	assert.Equal(t, int64(5), free.Points)
	assert.Equal(t, int64(10), free.SOG)
	assert.Equal(t, int64(2), free.RecentGp, "the window's first day and the as-of day")
	assert.Equal(t, int64(2), free.RecentGoals)
	assert.Equal(t, int64(1), free.RecentAssists)
	assert.Equal(t, int64(3), free.RecentPoints)
	assert.Equal(t, int64(1), free.RecentPpp)
	assert.Equal(t, int64(6), free.RecentSog)
}

func TestGetUnrosteredGoaliesCountsSeasonToDateAndRecentWindow(t *testing.T) {
	q := openUnrosteredFixture(t)
	rows, err := q.GetUnrosteredGoalies(context.Background(), sqlcdb.GetUnrosteredGoaliesParams{
		AsOf: mustDate(pgUnrosteredAsOf), RecentDays: pgUnrosteredRecentDays, Season: pgUnrosteredSeason,
		MinToiSeconds: minGoalieAppearanceSeconds, LeagueID: pgUnrosteredLeague, ResultLimit: pgUnrosteredResultLimit,
	})
	require.NoError(t, err)
	require.Len(t, rows, 2, "a goalie rostered only the day before is unrostered")
	dropped, goalie := rows[0], rows[1]
	assert.Equal(t, int64(pgUnrosteredDroppedGoal), dropped.PlayerID, "sorted by wins, then save percentage")
	assert.Equal(t, int64(1), dropped.RecentGp)

	assert.Equal(t, int64(pgUnrosteredFreeGoalie), goalie.PlayerID)
	assert.Equal(t, int64(2), goalie.Gp, "the relief stint and the game after the as-of day are left out")
	assert.Equal(t, int64(1), goalie.Wins)
	assert.Equal(t, int64(1), goalie.Losses)
	assert.Equal(t, int64(6), goalie.Ga)
	assert.Equal(t, int64(49), goalie.Saves)
	assert.Equal(t, int64(55), goalie.ShotsAgainst)
	assert.Equal(t, "3.00", numericText(t, goalie.GAA))
	assert.Equal(t, "0.891", numericText(t, goalie.SvPct))
	assert.Equal(t, int64(1), goalie.RecentGp)
	assert.Equal(t, int64(0), goalie.RecentWins)
	assert.Equal(t, int64(4), goalie.RecentGa)
	assert.Equal(t, int64(21), goalie.RecentSaves)
	assert.Equal(t, int64(25), goalie.RecentShotsAgainst)
	assert.Equal(t, "4.00", numericText(t, goalie.RecentGaa))
	assert.Equal(t, "0.840", numericText(t, goalie.RecentSvPct))
}

func TestGetUnrosteredGoaliesReportsNoRecentRatesWithoutRecentGames(t *testing.T) {
	q := openUnrosteredFixture(t)
	const oneDay int32 = 1
	rows, err := q.GetUnrosteredGoalies(context.Background(), sqlcdb.GetUnrosteredGoaliesParams{
		AsOf: mustDate(pgUnrosteredAsOf), RecentDays: oneDay, Season: pgUnrosteredSeason,
		MinToiSeconds: minGoalieAppearanceSeconds, LeagueID: pgUnrosteredLeague, ResultLimit: pgUnrosteredResultLimit,
	})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	goalie := rows[1]
	assert.Equal(t, int64(pgUnrosteredFreeGoalie), goalie.PlayerID)
	assert.Equal(t, int64(0), goalie.RecentGp)
	assert.Equal(t, int64(0), goalie.RecentGa)
	assert.False(t, goalie.RecentGaa.Valid, "no recent time on ice: no GAA")
	assert.False(t, goalie.RecentSvPct.Valid, "no recent shots: no save percentage")
}

// numericText is a NUMERIC column's value as PostgreSQL prints it.
func numericText(t *testing.T, n pgtype.Numeric) string {
	t.Helper()
	value, err := n.Value()
	require.NoError(t, err)
	text, ok := value.(string)
	require.True(t, ok, "a valid numeric is a string, got %T", value)
	return text
}
