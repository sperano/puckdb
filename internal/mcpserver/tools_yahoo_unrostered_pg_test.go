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
// one on the as-of day, one after it, one playoff game in the window and one
// regular-season game of another season inside the window's dates.
const (
	pgUnrosteredLeague      int32 = 990791
	pgUnrosteredLeagueKey         = "466.l.990791"
	pgUnrosteredOtherLeague int32 = 990792
	pgUnrosteredOtherKey          = "466.l.990792"
	pgUnrosteredTeam        int32 = 1
	pgUnrosteredSeason      int32 = 30083009
	pgUnrosteredOtherSeason int32 = 30093010
	pgUnrosteredAsOf              = "3008-10-05"
	pgUnrosteredRecentDays  int32 = 7
	pgUnrosteredFreeSkater  int32 = 990791001
	pgUnrosteredOwnedSkater int32 = 990791002
	pgUnrosteredFreeGoalie  int32 = 990791003
	pgUnrosteredDroppedGoal int32 = 990791004
	pgUnrosteredScorer      int32 = 990791005
	pgUnrosteredNoYahooSkt  int32 = 990791006
	pgUnrosteredNoYahooGoal int32 = 990791007
	pgUnrosteredAheadGoalie int32 = 990791008
	pgUnrosteredGameEarly   int64 = 990791101
	pgUnrosteredGameWindow  int64 = 990791102
	pgUnrosteredGameAsOf    int64 = 990791103
	pgUnrosteredGameAfter   int64 = 990791104
	pgUnrosteredGamePlayoff int64 = 990791105
	pgUnrosteredGameOutside int64 = 990791106
	pgUnrosteredGameOther   int64 = 990791107
	pgUnrosteredNHLTeam     int64 = 990791
	pgUnrosteredNHLOpponent int64 = 990792
	pgUnrosteredReliefTOI         = minGoalieAppearanceSeconds - 1
	pgUnrosteredFullGameTOI       = 3600
	pgUnrosteredResultLimit int32 = 10
)

var pgUnrosteredGames = []int64{pgUnrosteredGameEarly, pgUnrosteredGameWindow, pgUnrosteredGameAsOf,
	pgUnrosteredGameAfter, pgUnrosteredGamePlayoff, pgUnrosteredGameOutside, pgUnrosteredGameOther}

var pgUnrosteredPlayers = []int32{pgUnrosteredFreeSkater, pgUnrosteredOwnedSkater, pgUnrosteredFreeGoalie,
	pgUnrosteredDroppedGoal, pgUnrosteredScorer, pgUnrosteredNoYahooSkt, pgUnrosteredNoYahooGoal, pgUnrosteredAheadGoalie}

func cleanupUnrosteredFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	_, err := pool.Exec(ctx, `DELETE FROM games WHERE id = ANY($1)`, pgUnrosteredGames)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `DELETE FROM yahoo_leagues WHERE id = ANY($1)`, []int32{pgUnrosteredLeague, pgUnrosteredOtherLeague})
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `DELETE FROM players WHERE id = ANY($1)`, pgUnrosteredPlayers)
	require.NoError(t, err)
}

func seedUnrosteredFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := pool.Exec(context.Background(), sql, args...)
		require.NoError(t, err)
	}
	for _, l := range []struct {
		id  int32
		key string
	}{{pgUnrosteredLeague, pgUnrosteredLeagueKey}, {pgUnrosteredOtherLeague, pgUnrosteredOtherKey}} {
		exec(`INSERT INTO yahoo_leagues (id, league_key, name, season) VALUES ($1, $2, 'Unrostered test', 3008)`, l.id, l.key)
		exec(`INSERT INTO yahoo_teams (league_id, id, team_key, name) VALUES ($1, $2, $3, 'T')`,
			l.id, pgUnrosteredTeam, fmt.Sprintf("%s.t.%d", l.key, pgUnrosteredTeam))
	}
	// The two players without a Yahoo ID would top both lists.
	exec(`INSERT INTO players (id, yahoo_id, first_name, last_name, position) VALUES
		($1, $1, 'Fay', 'Free', 'C'), ($2, $2, 'Oz', 'Owned', 'C'), ($3, $3, 'Gus', 'Goalie', 'G'), ($4, $4, 'Dot', 'Dropped', 'G'),
		($5, $5, 'Sal', 'Scorer', 'C'), ($6, NULL, 'Nia', 'Noyahoo', 'C'), ($7, NULL, 'Ned', 'Noyahoo', 'G'), ($8, $8, 'Ada', 'Ahead', 'G')`,
		pgUnrosteredFreeSkater, pgUnrosteredOwnedSkater, pgUnrosteredFreeGoalie, pgUnrosteredDroppedGoal,
		pgUnrosteredScorer, pgUnrosteredNoYahooSkt, pgUnrosteredNoYahooGoal, pgUnrosteredAheadGoalie)
	// Owned is rostered on the as-of day; Dropped only the day before; Free
	// and Goalie on the as-of day, but in another league.
	for _, r := range []struct {
		league, player int32
		date           string
	}{
		{pgUnrosteredLeague, pgUnrosteredOwnedSkater, pgUnrosteredAsOf},
		{pgUnrosteredLeague, pgUnrosteredDroppedGoal, "3008-10-04"},
		{pgUnrosteredOtherLeague, pgUnrosteredFreeSkater, pgUnrosteredAsOf},
		{pgUnrosteredOtherLeague, pgUnrosteredFreeGoalie, pgUnrosteredAsOf},
	} {
		exec(`INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, player_key, selected_position)
			VALUES ($1, $2, $3, $4, $5, 'BN')`, r.league, pgUnrosteredTeam, r.date, r.player, fmt.Sprintf("466.p.%d", r.player))
	}
	for _, g := range []struct {
		id         int64
		season     int32
		date, kind string
	}{
		{pgUnrosteredGameEarly, pgUnrosteredSeason, "3008-09-01", "regular_season"},
		{pgUnrosteredGameOutside, pgUnrosteredSeason, "3008-09-28", "regular_season"},
		{pgUnrosteredGameWindow, pgUnrosteredSeason, "3008-09-29", "regular_season"},
		{pgUnrosteredGameAsOf, pgUnrosteredSeason, pgUnrosteredAsOf, "regular_season"},
		{pgUnrosteredGameAfter, pgUnrosteredSeason, "3008-10-06", "regular_season"},
		{pgUnrosteredGamePlayoff, pgUnrosteredSeason, "3008-10-01", "playoffs"},
		{pgUnrosteredGameOther, pgUnrosteredOtherSeason, "3008-09-30", "regular_season"},
	} {
		exec(`INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
			VALUES ($1, $2, $3, $4, 'OFF', $5, $6)`, g.id, g.season, g.kind, g.date, pgUnrosteredNHLTeam, pgUnrosteredNHLOpponent)
	}
	seedUnrosteredSkaterStats(exec)
	seedUnrosteredGoalieStats(exec)
}

// seedUnrosteredSkaterStats: Free scores 1 goal in each counted game (early,
// outside, window, as-of) and 10 in each left-out one (after, playoff,
// another season's); his window game has 1 power-play goal and 2
// power-play points, so the two sums differ. Owned scores in the as-of
// game. Scorer has more points than Free but fewer goals, so only the points
// sort puts him first; Noyahoo outscores everyone.
func seedUnrosteredSkaterStats(exec func(string, ...any)) {
	exec(`INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals, assists, points,
		plus_minus, penalty_minutes, power_play_goals, power_play_points, shots_on_goal, hits, blocked_shots, toi_seconds) VALUES
		($1, $8, $11, TRUE, 9, 'C', 1, 0, 1, 0, 0, 0, 0, 2, 0, 0, 900),
		($2, $8, $11, TRUE, 9, 'C', 1, 0, 1, 0, 0, 0, 0, 2, 0, 0, 900),
		($3, $8, $11, TRUE, 9, 'C', 1, 1, 2, 0, 0, 1, 2, 3, 0, 0, 900),
		($4, $8, $11, TRUE, 9, 'C', 1, 0, 1, 0, 0, 0, 0, 3, 0, 0, 900),
		($5, $8, $11, TRUE, 9, 'C', 10, 0, 10, 0, 0, 10, 10, 10, 0, 0, 900),
		($6, $8, $11, TRUE, 9, 'C', 10, 0, 10, 0, 0, 10, 10, 10, 0, 0, 900),
		($7, $8, $11, TRUE, 9, 'C', 10, 0, 10, 0, 0, 10, 10, 10, 0, 0, 900),
		($4, $9, $11, TRUE, 8, 'C', 5, 0, 5, 0, 0, 0, 0, 5, 0, 0, 900),
		($4, $10, $11, TRUE, 7, 'C', 0, 6, 6, 0, 0, 0, 0, 1, 0, 0, 900),
		($4, $12, $11, TRUE, 6, 'C', 20, 0, 20, 0, 0, 0, 0, 20, 0, 0, 900)`,
		pgUnrosteredGameEarly, pgUnrosteredGameOutside, pgUnrosteredGameWindow, pgUnrosteredGameAsOf, pgUnrosteredGameAfter,
		pgUnrosteredGamePlayoff, pgUnrosteredGameOther, pgUnrosteredFreeSkater, pgUnrosteredOwnedSkater, pgUnrosteredScorer,
		pgUnrosteredNHLTeam, pgUnrosteredNoYahooSkt)
}

// seedUnrosteredGoalieStats: Goalie starts early (W, 2 GA on 30) and in the
// window (L, 4 GA on 25), relieves in the as-of game under the minimum, and
// wins after the as-of day, in a playoff game inside the window and in
// another season's game. Dropped wins the
// early game (5 GA on 10) and the as-of game, so it has the most wins at a
// lower save percentage than Goalie; Ahead has Goalie's one win at a lower
// save percentage and a name sorting first; Noyahoo has the most wins.
func seedUnrosteredGoalieStats(exec func(string, ...any)) {
	exec(`INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, decision, starter,
		shots_against, saves, goals_against, toi_seconds) VALUES
		($1, $6, $9, TRUE, 30, 'W', TRUE, 30, 28, 2, $10),
		($2, $6, $9, TRUE, 30, 'L', TRUE, 25, 21, 4, $10),
		($3, $6, $9, TRUE, 30, NULL, FALSE, 5, 0, 5, $11),
		($4, $6, $9, TRUE, 30, 'W', TRUE, 40, 40, 0, $10),
		($5, $6, $9, TRUE, 30, 'W', TRUE, 40, 40, 0, $10),
		($1, $7, $9, TRUE, 31, 'W', TRUE, 10, 5, 5, $10),
		($3, $7, $9, TRUE, 31, 'W', TRUE, 20, 19, 1, $10),
		($12, $8, $9, TRUE, 32, 'W', TRUE, 20, 15, 5, $10),
		($1, $13, $9, TRUE, 33, 'W', TRUE, 30, 30, 0, $10),
		($2, $13, $9, TRUE, 33, 'W', TRUE, 30, 30, 0, $10),
		($3, $13, $9, TRUE, 33, 'W', TRUE, 30, 30, 0, $10),
		($14, $6, $9, TRUE, 30, 'W', TRUE, 40, 40, 0, $10)`,
		pgUnrosteredGameEarly, pgUnrosteredGameWindow, pgUnrosteredGameAsOf, pgUnrosteredGameAfter, pgUnrosteredGameOther,
		pgUnrosteredFreeGoalie, pgUnrosteredDroppedGoal, pgUnrosteredAheadGoalie, pgUnrosteredNHLTeam,
		pgUnrosteredFullGameTOI, pgUnrosteredReliefTOI, pgUnrosteredGameOutside, pgUnrosteredNoYahooGoal,
		pgUnrosteredGamePlayoff)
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
		AsOf: mustDate(pgUnrosteredAsOf), RosterDate: mustDate(pgUnrosteredAsOf), RecentDays: pgUnrosteredRecentDays, Season: pgUnrosteredSeason,
		LeagueID: pgUnrosteredLeague, ResultLimit: pgUnrosteredResultLimit,
	})
	require.NoError(t, err)
	assert.Equal(t, []int64{int64(pgUnrosteredScorer), int64(pgUnrosteredFreeSkater)}, skaterIDs(rows),
		"sorted by points, not goals; the rostered skater and the one without a Yahoo ID are left out, "+
			"one rostered only in another league is not")
	require.Len(t, rows, 2)
	free := rows[1]
	assert.Equal(t, pgUnrosteredNHLTeam, free.LastTeamID)
	assert.Equal(t, int64(4), free.Gp, "this season's regular-season games through the as-of day, before the window included")
	assert.Equal(t, int64(4), free.Goals)
	assert.Equal(t, int64(5), free.Points)
	assert.Equal(t, int64(10), free.SOG)
	assert.Equal(t, int64(1), free.Ppg, "power-play goals, not points")
	assert.Equal(t, int64(2), free.PPP)
	assert.Equal(t, int64(2), free.RecentGp, "the window's first day and the as-of day")
	assert.Equal(t, int64(2), free.RecentGoals)
	assert.Equal(t, int64(1), free.RecentAssists)
	assert.Equal(t, int64(3), free.RecentPoints)
	assert.Equal(t, int64(2), free.RecentPpp)
	assert.Equal(t, int64(6), free.RecentSog)
}

func TestGetUnrosteredGoaliesCountsSeasonToDateAndRecentWindow(t *testing.T) {
	q := openUnrosteredFixture(t)
	rows, err := q.GetUnrosteredGoalies(context.Background(), sqlcdb.GetUnrosteredGoaliesParams{
		AsOf: mustDate(pgUnrosteredAsOf), RosterDate: mustDate(pgUnrosteredAsOf), RecentDays: pgUnrosteredRecentDays, Season: pgUnrosteredSeason,
		MinToiSeconds: minGoalieAppearanceSeconds, LeagueID: pgUnrosteredLeague, ResultLimit: pgUnrosteredResultLimit,
	})
	require.NoError(t, err)
	assert.Equal(t, []int64{int64(pgUnrosteredDroppedGoal), int64(pgUnrosteredFreeGoalie), int64(pgUnrosteredAheadGoalie)},
		goalieIDs(rows), "sorted by wins, then save percentage; a goalie rostered only the day before is unrostered, "+
			"one rostered only in another league is too, one without a Yahoo ID is left out")
	require.Len(t, rows, 3)
	dropped, goalie := rows[0], rows[1]
	assert.Equal(t, int64(2), dropped.Wins)
	assert.Equal(t, "0.800", numericText(t, dropped.SvPct))
	assert.Equal(t, int64(1), dropped.RecentGp)

	assert.Equal(t, int64(2), goalie.Gp, "the relief stint, the game after the as-of day, the playoff game and another season's are left out")
	assert.Equal(t, int64(1), goalie.Wins)
	assert.Equal(t, int64(1), goalie.Losses)
	assert.Equal(t, int64(6), goalie.Ga)
	assert.Equal(t, int64(49), goalie.Saves)
	assert.Equal(t, int64(55), goalie.ShotsAgainst)
	assert.Equal(t, "3.00", numericText(t, goalie.GAA))
	assert.Equal(t, "0.891", numericText(t, goalie.SvPct))
	assert.Equal(t, int64(1), goalie.RecentGp, "the playoff game in the window is left out")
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
		AsOf: mustDate(pgUnrosteredAsOf), RosterDate: mustDate(pgUnrosteredAsOf), RecentDays: oneDay, Season: pgUnrosteredSeason,
		MinToiSeconds: minGoalieAppearanceSeconds, LeagueID: pgUnrosteredLeague, ResultLimit: pgUnrosteredResultLimit,
	})
	require.NoError(t, err)
	require.Len(t, rows, 3)
	goalie := rows[1]
	assert.Equal(t, int64(pgUnrosteredFreeGoalie), goalie.PlayerID)
	assert.Equal(t, int64(0), goalie.RecentGp)
	assert.Equal(t, int64(0), goalie.RecentGa)
	assert.False(t, goalie.RecentGaa.Valid, "no recent time on ice: no GAA")
	assert.False(t, goalie.RecentSvPct.Valid, "no recent shots: no save percentage")
}

func skaterIDs(rows []sqlcdb.GetUnrosteredSkatersRow) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.PlayerID)
	}
	return ids
}

func goalieIDs(rows []sqlcdb.GetUnrosteredGoaliesRow) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.PlayerID)
	}
	return ids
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

// TestUnrosteredSkatersToolReadsStatusFromDatabase runs the tool over the
// real queries: Free is in the league's Yahoo pool as IR-LT, Scorer has an
// active suspension news event and is in no pool.
func TestUnrosteredSkatersToolReadsStatusFromDatabase(t *testing.T) {
	q := openUnrosteredFixture(t)
	pool := pgtest.Open(t)
	ctx := context.Background()
	cleanup := func() {
		_, err := pool.Exec(ctx, `DELETE FROM yahoo_league_players WHERE league_key = $1`, pgUnrosteredLeagueKey)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `DELETE FROM news_events WHERE nhl_player_id = $1`, int64(pgUnrosteredScorer))
		require.NoError(t, err)
	}
	cleanup()
	t.Cleanup(cleanup)
	_, err := pool.Exec(ctx, `INSERT INTO yahoo_league_players (league_key, season, league_id, game_key, player_id, player_key,
		full_name, eligible_positions, status, injury_note, fetched_at)
		VALUES ($1, 3008, $2, 466, $3, $4, 'Fay Free', '{C}', 'IR-LT', 'Knee', '3008-10-04T12:00:00Z')`,
		pgUnrosteredLeagueKey, pgUnrosteredLeague, pgUnrosteredFreeSkater, fmt.Sprintf("466.p.%d", pgUnrosteredFreeSkater))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO news_events (nhl_player_id, player_name, event_type, report_status, duration_kind,
		duration_games, effective_from, first_reported_at, last_reported_at)
		VALUES ($1, 'Sal Scorer', 'suspension', 'confirmed', 'games', 3, '3008-10-03', '3008-10-03T18:00:00Z', '3008-10-04T18:00:00Z')`,
		int64(pgUnrosteredScorer))
	require.NoError(t, err)

	tool := yahooTestServer(q, nil).GetTool(unrosteredSkatersToolName)
	result := callTool(t, tool.Handler, map[string]any{leagueIDArg: float64(pgUnrosteredLeague),
		"season": float64(pgUnrosteredSeason), "date": pgUnrosteredAsOf})
	require.False(t, result.IsError, resultText(t, result))
	lines, rows := unrosteredCSV(t, resultText(t, result))
	assert.Equal(t, []string{"# roster_date=" + pgUnrosteredAsOf + " date=" + pgUnrosteredAsOf}, lines)
	require.Len(t, rows, 3)
	n := len(rows[0]) - len(statusHeader)
	assert.Equal(t, statusHeader, rows[0][n:])
	assert.Equal(t, fmt.Sprint(pgUnrosteredScorer), rows[1][0])
	assert.Equal(t, []string{statusUnknown, statusUnknown, statusUnknown, "suspension", "confirmed", "games:3", "3008-10-03", "3008-10-04"},
		rows[1][n:])
	assert.Equal(t, fmt.Sprint(pgUnrosteredFreeSkater), rows[2][0])
	assert.Equal(t, []string{"IR-LT", "Knee", "3008-10-04", statusUnknown, statusUnknown, statusUnknown, statusUnknown, statusUnknown},
		rows[2][n:])
}

// TestUnrosteredToolsLeaveOutLatestRosterOverDatabase is the regression over
// the real queries: the day after the league's latest imported roster
// (pgUnrosteredAsOf) has no roster, and Owned, rostered that day, must still
// be left out.
func TestUnrosteredToolsLeaveOutLatestRosterOverDatabase(t *testing.T) {
	const dayAfter = "3008-10-06"
	q := openUnrosteredFixture(t)
	tool := yahooTestServer(q, nil).GetTool(unrosteredSkatersToolName)
	result := callTool(t, tool.Handler, map[string]any{leagueIDArg: float64(pgUnrosteredLeague),
		"season": float64(pgUnrosteredSeason), "date": dayAfter})
	require.False(t, result.IsError, resultText(t, result))
	lines, rows := unrosteredCSV(t, resultText(t, result))
	assert.Equal(t, []string{"# roster_date=" + pgUnrosteredAsOf + " date=" + dayAfter,
		"# warning: no roster imported for " + dayAfter + "; players on a team of the league on " + pgUnrosteredAsOf +
			" are left out, so adds and drops made since then are not reflected"}, lines)
	ids := make([]string, 0, len(rows)-1)
	for _, row := range rows[1:] {
		ids = append(ids, row[0])
	}
	assert.Equal(t, []string{fmt.Sprint(pgUnrosteredFreeSkater), fmt.Sprint(pgUnrosteredScorer)}, ids,
		"Free's goals after the as-of day count, Owned (rostered on the latest roster day) is left out")
}

func TestUnrosteredToolsRefuseDateBeforeFirstRosterOverDatabase(t *testing.T) {
	const beforeFirstRoster = "3008-10-03"
	q := openUnrosteredFixture(t)
	tool := yahooTestServer(q, nil).GetTool(unrosteredGoaliesToolName)
	result := callTool(t, tool.Handler, map[string]any{leagueIDArg: float64(pgUnrosteredLeague),
		"season": float64(pgUnrosteredSeason), "date": beforeFirstRoster})
	assert.True(t, result.IsError)
	assert.Equal(t, fmt.Sprintf("league %d has no roster imported on or before %s, so rostered players "+
		"cannot be told from free agents; no list is given", pgUnrosteredLeague, beforeFirstRoster), resultText(t, result))
}

// TestUnrosteredGoaliesToolLeavesOutLatestRosterOverDatabase is the goalie
// half of the regression: the day after the league's latest roster day
// (pgUnrosteredAsOf), a goalie rostered that day is left out and the others
// stay listed.
func TestUnrosteredGoaliesToolLeavesOutLatestRosterOverDatabase(t *testing.T) {
	const dayAfter = "3008-10-06"
	pool := pgtest.Open(t)
	q := openUnrosteredFixture(t)
	_, err := pool.Exec(context.Background(), `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, player_key,
		selected_position) VALUES ($1, $2, $3, $4, $5, 'G')`, pgUnrosteredLeague, pgUnrosteredTeam, pgUnrosteredAsOf,
		pgUnrosteredFreeGoalie, fmt.Sprintf("466.p.%d", pgUnrosteredFreeGoalie))
	require.NoError(t, err)

	tool := yahooTestServer(q, nil).GetTool(unrosteredGoaliesToolName)
	result := callTool(t, tool.Handler, map[string]any{leagueIDArg: float64(pgUnrosteredLeague),
		"season": float64(pgUnrosteredSeason), "date": dayAfter})
	require.False(t, result.IsError, resultText(t, result))
	lines, rows := unrosteredCSV(t, resultText(t, result))
	assert.Equal(t, []string{"# roster_date=" + pgUnrosteredAsOf + " date=" + dayAfter,
		"# warning: no roster imported for " + dayAfter + "; players on a team of the league on " + pgUnrosteredAsOf +
			" are left out, so adds and drops made since then are not reflected"}, lines)
	ids := make([]string, 0, len(rows)-1)
	for _, row := range rows[1:] {
		ids = append(ids, row[0])
	}
	assert.Equal(t, []string{fmt.Sprint(pgUnrosteredDroppedGoal), fmt.Sprint(pgUnrosteredAheadGoalie)}, ids,
		"Goalie (rostered on the latest roster day) is left out; Dropped, rostered only before it, and Ahead stay")
}

// TestUnrosteredToolsWarnOfPartialRosterDayOverDatabase: a second team of
// the league has no roster on the latest roster day, so the header says the
// day covers one of two teams. The rostered team has two players that day, so
// the count is of teams, not roster rows.
func TestUnrosteredToolsWarnOfPartialRosterDayOverDatabase(t *testing.T) {
	const secondTeam int32 = 2
	pool := pgtest.Open(t)
	q := openUnrosteredFixture(t)
	_, err := pool.Exec(context.Background(), `INSERT INTO yahoo_teams (league_id, id, team_key, name) VALUES ($1, $2, $3, 'U')`,
		pgUnrosteredLeague, secondTeam, fmt.Sprintf("%s.t.%d", pgUnrosteredLeagueKey, secondTeam))
	require.NoError(t, err)
	_, err = pool.Exec(context.Background(), `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, player_key,
		selected_position) VALUES ($1, $2, $3, $4, $5, 'G')`, pgUnrosteredLeague, pgUnrosteredTeam, pgUnrosteredAsOf,
		pgUnrosteredFreeGoalie, fmt.Sprintf("466.p.%d", pgUnrosteredFreeGoalie))
	require.NoError(t, err)

	tool := yahooTestServer(q, nil).GetTool(unrosteredSkatersToolName)
	result := callTool(t, tool.Handler, map[string]any{leagueIDArg: float64(pgUnrosteredLeague),
		"season": float64(pgUnrosteredSeason), "date": pgUnrosteredAsOf})
	require.False(t, result.IsError, resultText(t, result))
	lines, _ := unrosteredCSV(t, resultText(t, result))
	assert.Equal(t, []string{"# roster_date=" + pgUnrosteredAsOf + " date=" + pgUnrosteredAsOf,
		"# warning: partial rosters: only 1 of the league's 2 teams have a roster imported for " + pgUnrosteredAsOf +
			"; players of the other teams may be listed, so check them on Yahoo before recommending them"}, lines)
}
