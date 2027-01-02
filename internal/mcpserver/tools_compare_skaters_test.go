package mcpserver

import (
	"strconv"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The comparison fixture, shared by the compare_skaters,
// get_player_nhl_seasons and get_team_recent_results tests: IDs no real
// club, player or game uses.
const (
	cmpTeamA       = 9_940 // the forward's club, whose results are listed
	cmpTeamB       = 9_941 // every game's opponent
	cmpTeamC       = 9_942 // the forward's club before his trade to A
	cmpTeamNoGames = 9_939 // a prior-season stint with no box scores
	cmpForward     = 9_940_001
	cmpDefender    = 9_940_002
	cmpIdle        = 9_940_003 // a player with no game and no season
	cmpGoalie      = 9_940_004
	cmpOpponentC   = 9_940_005 // the opposing centre of the faceoffs
	cmpGameBase    = 9_940_000_000
	cmpGameSpan    = 100
	cmpPriorSeason = testSeasonID - seasonIDStep
	cmpWindowEnd   = "2025-10-06" // the window's last day: only game 2 before it
)

// cmpGame is one fixture game from team A's point of view, or C's for
// game 2.
type cmpGame struct {
	id              int64
	season          int32
	gameType        sqlcdb.GameType
	date, state     string
	home, away      int64
	homeG, awayG    int
	periodType      string
	forwardTeam     int64 // 0: the forward does not play
	forwardLine     cmpSkaterLine
	forwardFOWins   int
	forwardFOLosses int
}

// cmpSkaterLine is a game_skater_stats row's counting stats.
type cmpSkaterLine struct {
	goals, assists, plusMinus, pim, sog, ppg, ppp, gwg, hits, blocks, giveaways, takeaways, toi int
}

var cmpGames = []cmpGame{
	{cmpGameBase + 1, testSeasonID, sqlcdb.GameTypeRegularSeason, "2025-10-10", "FINAL", cmpTeamA, cmpTeamB, 3, 2, "REG",
		cmpTeamA, cmpSkaterLine{1, 1, 1, 2, 3, 1, 1, 1, 2, 0, 1, 0, 1200}, 2, 1},
	{cmpGameBase + 2, testSeasonID, sqlcdb.GameTypeRegularSeason, "2025-10-05", "OFF", cmpTeamC, cmpTeamB, 4, 1, "REG",
		cmpTeamC, cmpSkaterLine{2, 0, 0, 0, 4, 0, 0, 0, 1, 1, 0, 2, 1080}, 0, 0},
	{cmpGameBase + 3, testSeasonID, sqlcdb.GameTypeRegularSeason, "2025-10-30", "FINAL", cmpTeamB, cmpTeamA, 3, 2, "OT",
		cmpTeamA, cmpSkaterLine{0, 1, -1, 0, 1, 0, 1, 0, 0, 2, 0, 0, 900}, 1, 0},
	{cmpGameBase + 4, testSeasonID, sqlcdb.GameTypePlayoffs, "2026-04-20", "FINAL", cmpTeamA, cmpTeamB, 1, 2, "OT",
		cmpTeamA, cmpSkaterLine{goals: 3, sog: 5, toi: 1100}, 1, 0},
	{cmpGameBase + 5, cmpPriorSeason, sqlcdb.GameTypeRegularSeason, "2025-03-01", "FINAL", cmpTeamA, cmpTeamB, 7, 0, "REG",
		cmpTeamA, cmpSkaterLine{goals: 7, sog: 9, toi: 1000}, 0, 0},
	{cmpGameBase + 6, testSeasonID, sqlcdb.GameTypeRegularSeason, "2026-01-05", "FUT", cmpTeamA, cmpTeamB, 0, 0, "REG",
		0, cmpSkaterLine{}, 0, 0},
	{cmpGameBase + 7, testSeasonID, sqlcdb.GameTypeRegularSeason, "2025-11-15", "FINAL", cmpTeamB, cmpTeamA, 3, 4, "SO",
		0, cmpSkaterLine{}, 0, 0},
	{cmpGameBase + 8, testSeasonID, sqlcdb.GameTypePreseason, "2025-09-25", "FINAL", cmpTeamA, cmpTeamB, 5, 0, "REG",
		cmpTeamA, cmpSkaterLine{goals: 5, sog: 6, hits: 4, toi: 1000}, 2, 2},
	{cmpGameBase + 9, testSeasonID, sqlcdb.GameTypeRegularSeason, "2025-12-01", "FINAL", cmpTeamA, cmpTeamB, 1, 3, "REG",
		0, cmpSkaterLine{}, 0, 0},
}

func cleanupComparisonFixture(t *testing.T, exec func(string, ...any)) {
	t.Helper()
	exec(`DELETE FROM play_events WHERE game_id BETWEEN $1 AND $2`, cmpGameBase, cmpGameBase+cmpGameSpan)
	exec(`DELETE FROM games WHERE id BETWEEN $1 AND $2`, cmpGameBase, cmpGameBase+cmpGameSpan)
	exec(`DELETE FROM club_skater_stats WHERE player_id BETWEEN $1 AND $2`, cmpForward, cmpOpponentC)
	exec(`DELETE FROM club_goalie_stats WHERE player_id BETWEEN $1 AND $2`, cmpForward, cmpOpponentC)
	exec(`DELETE FROM player_season_totals WHERE player_id BETWEEN $1 AND $2`, cmpForward, cmpOpponentC)
	exec(`DELETE FROM players WHERE id BETWEEN $1 AND $2`, cmpForward, cmpOpponentC)
	exec(`DELETE FROM season_teams WHERE team_id BETWEEN $1 AND $2`, cmpTeamNoGames, cmpTeamC)
}

func seedComparisonFixture(t *testing.T, exec func(string, ...any)) {
	t.Helper()
	for _, season := range []int32{cmpPriorSeason, testSeasonID} {
		// Other packages' tests may truncate seasons; an existing row is kept.
		exec(`
INSERT INTO seasons (id, standings_start, standings_end)
VALUES ($1, make_date($1 / 10000, 10, 1), make_date($1 % 10000, 6, 30)) ON CONFLICT DO NOTHING`, season)
		exec(`
INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev)
VALUES ($1, $2, 'Compare A', 'CMA', 'Test', 'T'), ($1, $3, 'Compare B', 'CMB', 'Test', 'T'),
       ($1, $4, 'Compare C', 'CMC', 'Test', 'T'), ($1, $5, 'Compare Z', 'CMZ', 'Test', 'T')`,
			season, cmpTeamA, cmpTeamB, cmpTeamC, cmpTeamNoGames)
	}
	exec(`
INSERT INTO players (id, first_name, last_name, position)
VALUES ($1, 'Cmp', 'Forward', 'C'), ($2, 'Cmp', 'Defender', 'D'), ($3, 'Cmp', 'Idle', 'C'),
       ($4, 'Cmp', 'Goalie', 'G'), ($5, 'Cmp', 'Opponent', 'C')`,
		cmpForward, cmpDefender, cmpIdle, cmpGoalie, cmpOpponentC)
	for _, game := range cmpGames {
		seedComparisonGame(t, exec, game)
	}
	// The defender plays game 1 only, with no faceoff.
	exec(`
INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, assists, points, toi_seconds, hits, blocked_shots)
VALUES ($1, $2, $3, TRUE, 44, 'D', 1, 1, 1500, 3, 2)`, cmpGameBase+1, cmpDefender, cmpTeamA)
	exec(`
INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, toi_seconds)
VALUES ($1, $2, $3, TRUE, 35, 3600)`, cmpGameBase+1, cmpGoalie, cmpTeamA)
	seedComparisonClubStats(t, exec)
}

func seedComparisonGame(t *testing.T, exec func(string, ...any), game cmpGame) {
	t.Helper()
	exec(`
INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id, home_team_score, away_team_score, period_type)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		game.id, game.season, game.gameType, game.date, game.state, game.home, game.away, game.homeG, game.awayG, game.periodType)
	if game.forwardTeam == 0 {
		return
	}
	l := game.forwardLine
	exec(`
INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals, assists, points,
    plus_minus, penalty_minutes, shots_on_goal, power_play_goals, power_play_points, game_winning_goals, hits, blocked_shots,
    giveaways, takeaways, toi_seconds)
VALUES ($1, $2, $3, $4, 14, 'C', $5, $6, $5::smallint + $6::smallint, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
		game.id, cmpForward, game.forwardTeam, game.forwardTeam == game.home, l.goals, l.assists, l.plusMinus, l.pim, l.sog,
		l.ppg, l.ppp, l.gwg, l.hits, l.blocks, l.giveaways, l.takeaways, l.toi)
	event := 0
	faceoff := func(winner, loser int64) {
		event++
		exec(`
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining, type_desc_key, sort_order,
    winning_player_id, losing_player_id)
VALUES ($1, $2::bigint, 1, 'REG', '00:00', '20:00', 'faceoff', $2::integer, $3, $4)`, game.id, event, winner, loser)
	}
	for range game.forwardFOWins {
		faceoff(cmpForward, cmpOpponentC)
	}
	for range game.forwardFOLosses {
		faceoff(cmpOpponentC, cmpForward)
	}
}

func openComparisonFixture(t *testing.T) *sqlcdb.Queries {
	t.Helper()
	pool := pgtest.Open(t)
	exec := func(sql string, args ...any) { execGameLogFixture(t, pool, sql, args...) }
	cleanupComparisonFixture(t, exec)
	t.Cleanup(func() { cleanupComparisonFixture(t, exec) })
	seedComparisonFixture(t, exec)
	return sqlcdb.New(pool)
}

func comparisonTool(t *testing.T, queries comparisonQueries, name string) server.ServerTool {
	t.Helper()
	srv := server.NewMCPServer("test", serverVersion)
	registerComparisonTools(srv, queries)
	tool := srv.GetTool(name)
	require.NotNil(t, tool, name)
	return *tool
}

func TestCompareSkatersAgainstPostgres(t *testing.T) {
	queries := openComparisonFixture(t)
	tool := comparisonTool(t, queries, compareSkatersToolName)
	call := func(args map[string]any) (string, []map[string]string) {
		t.Helper()
		result := callTool(t, tool.Handler, args)
		text := resultText(t, result)
		require.False(t, result.IsError, text)
		return text[:len(text)-len(trimFirstLine(text))], recentFormRows(t, result)
	}
	ids := []any{float64(cmpDefender), float64(cmpForward), float64(cmpIdle), float64(cmpForward)}

	t.Run("whole regular season", func(t *testing.T) {
		header, rows := call(map[string]any{playerIDsParam.name: ids, seasonParam.name: float64(testSeasonID)})
		assert.Equal(t, "# season=20252026 game_type=regular_season players_without_games="+strconv.Itoa(cmpIdle)+"\n", header)
		require.Len(t, rows, 2, "a repeated ID is listed once")
		defender, forward := rows[0], rows[1]
		assert.Equal(t, strconv.Itoa(cmpDefender), defender["player_id"], "rows follow player_ids")
		assert.Equal(t, map[string]string{"gp": "1", "assists": "1", "points": "1", "hits": "3", "blocks": "2",
			"avg_toi_min": "25", "faceoff_wins": "0", "faceoff_losses": "0", "faceoff_pct": ""},
			pick(defender, "gp", "assists", "points", "hits", "blocks", "avg_toi_min", "faceoff_wins", "faceoff_losses", "faceoff_pct"))
		assert.Equal(t, map[string]string{
			"last_team_id": strconv.Itoa(cmpTeamA), "first_game_date": "2025-10-05", "last_game_date": "2025-10-30",
			"gp": "3", "goals": "3", "assists": "2", "points": "5", "plus_minus": "0", "pim": "2", "sog": "8",
			"ppg": "1", "ppp": "2", "gwg": "1", "hits": "3", "blocks": "3", "giveaways": "1", "takeaways": "2",
			"avg_toi_min": "17.7", "faceoff_wins": "3", "faceoff_losses": "1", "faceoff_pct": "0.75",
		}, pick(forward, "last_team_id", "first_game_date", "last_game_date", "gp", "goals", "assists", "points",
			"plus_minus", "pim", "sog", "ppg", "ppp", "gwg", "hits", "blocks", "giveaways", "takeaways",
			"avg_toi_min", "faceoff_wins", "faceoff_losses", "faceoff_pct"), "playoff, preseason and prior-season games do not count")
	})
	t.Run("date window", func(t *testing.T) {
		header, rows := call(map[string]any{playerIDsParam.name: ids, seasonParam.name: float64(testSeasonID),
			startDateArg: "2025-10-01", endDateArg: cmpWindowEnd})
		assert.Equal(t, "# season=20252026 game_type=regular_season start_date=2025-10-01 end_date=2025-10-06 players_without_games="+
			strconv.Itoa(cmpDefender)+","+strconv.Itoa(cmpIdle)+"\n", header)
		require.Len(t, rows, 1)
		assert.Equal(t, map[string]string{"last_team_id": strconv.Itoa(cmpTeamC), "gp": "1", "goals": "2", "sog": "4",
			"avg_toi_min": "18", "faceoff_pct": ""}, pick(rows[0], "last_team_id", "gp", "goals", "sog", "avg_toi_min", "faceoff_pct"))
	})
	t.Run("window ends are inclusive", func(t *testing.T) {
		_, rows := call(map[string]any{playerIDsParam.name: []any{float64(cmpForward)}, seasonParam.name: float64(testSeasonID),
			startDateArg: "2025-10-10", endDateArg: "2025-10-30"})
		require.Len(t, rows, 1)
		assert.Equal(t, "2", rows[0]["gp"])
	})
	t.Run("accepts the most players", func(t *testing.T) {
		most := make([]any, 0, maxComparedSkaters+1)
		var idle []string
		for i := range maxComparedSkaters {
			id := cmpForward + i
			most = append(most, float64(id))
			if id != cmpForward && id != cmpDefender {
				idle = append(idle, strconv.Itoa(id))
			}
		}
		most = append(most, float64(cmpForward)) // a repeat is counted once
		header, rows := call(map[string]any{playerIDsParam.name: most, seasonParam.name: float64(testSeasonID)})
		assert.Equal(t, "# season=20252026 game_type=regular_season players_without_games="+strings.Join(idle, ",")+"\n", header)
		require.Len(t, rows, 2)
		assert.Equal(t, []string{strconv.Itoa(cmpForward), strconv.Itoa(cmpDefender)}, []string{rows[0]["player_id"], rows[1]["player_id"]})
	})
	t.Run("playoffs", func(t *testing.T) {
		header, rows := call(map[string]any{playerIDsParam.name: []any{float64(cmpForward)}, seasonParam.name: float64(testSeasonID),
			thresholdGameTypeArg: "Playoffs"})
		assert.Equal(t, "# season=20252026 game_type=playoffs players_without_games=none\n", header)
		require.Len(t, rows, 1)
		assert.Equal(t, map[string]string{"gp": "1", "goals": "3", "faceoff_pct": "1"}, pick(rows[0], "gp", "goals", "faceoff_pct"))
	})
}

// TestCompareSkatersMatchesGameLog checks a window's totals against the
// sum of get_skater_game_log's rows over the same window.
func TestCompareSkatersMatchesGameLog(t *testing.T) {
	queries := openComparisonFixture(t)
	compare := comparisonTool(t, queries, compareSkatersToolName)
	srv := server.NewMCPServer("test", serverVersion)
	srv.AddTools(skaterGameLogTool(queries))
	gameLog := srv.GetTool("get_skater_game_log")
	require.NotNil(t, gameLog)

	window := map[string]any{startDateArg: "2025-10-01", endDateArg: "2025-10-31"}
	logRows := recentFormRows(t, callTool(t, gameLog.Handler, map[string]any{
		playerIDArg: float64(cmpForward), startDateArg: window[startDateArg], endDateArg: window[endDateArg],
	}))
	require.NotEmpty(t, logRows)
	summed := map[string]int{}
	for _, row := range logRows {
		for _, column := range []string{"goals", "assists", "shots_on_goal", "hits"} {
			value, err := strconv.Atoi(row[column])
			require.NoError(t, err, column)
			summed[column] += value
		}
	}
	rows := recentFormRows(t, callTool(t, compare.Handler, map[string]any{
		playerIDsParam.name: []any{float64(cmpForward)}, seasonParam.name: float64(testSeasonID),
		startDateArg: window[startDateArg], endDateArg: window[endDateArg],
	}))
	require.Len(t, rows, 1)
	assert.Equal(t, map[string]string{
		"gp": strconv.Itoa(len(logRows)), "goals": strconv.Itoa(summed["goals"]), "assists": strconv.Itoa(summed["assists"]),
		"sog": strconv.Itoa(summed["shots_on_goal"]), "hits": strconv.Itoa(summed["hits"]),
	}, pick(rows[0], "gp", "goals", "assists", "sog", "hits"))
}

func TestCompareSkatersRejectsArgumentsBeforeSQL(t *testing.T) {
	tooMany := make([]any, maxComparedSkaters+1)
	for i := range tooMany {
		tooMany[i] = float64(cmpForward + i)
	}
	cases := map[string]struct {
		args map[string]any
		want string
	}{
		"no IDs": {map[string]any{playerIDsParam.name: []any{}, seasonParam.name: float64(testSeasonID)},
			"player_ids: 0 distinct IDs, want 1 to 20"},
		"too many IDs": {map[string]any{playerIDsParam.name: tooMany, seasonParam.name: float64(testSeasonID)},
			"player_ids: 21 distinct IDs, want 1 to 20"},
		"end before start": {map[string]any{playerIDsParam.name: []any{float64(cmpForward)}, seasonParam.name: float64(testSeasonID),
			startDateArg: "2025-10-10", endDateArg: "2025-10-09"}, "end_date 2025-10-09 is before start_date 2025-10-10"},
		"bad date": {map[string]any{playerIDsParam.name: []any{float64(cmpForward)}, seasonParam.name: float64(testSeasonID),
			startDateArg: "2025-02-30"}, `invalid start_date "2025-02-30": want a date as YYYY-MM-DD`},
		"preseason": {map[string]any{playerIDsParam.name: []any{float64(cmpForward)}, seasonParam.name: float64(testSeasonID),
			thresholdGameTypeArg: "preseason"}, `unknown game_type "preseason"; accepted: regular_season, playoffs`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			result, db := callNHLTool(t, compareSkatersToolName, tc.args)
			assert.True(t, result.IsError)
			assert.Equal(t, tc.want, resultText(t, result))
			assert.Empty(t, db.calls)
		})
	}
}

// pick keeps the listed columns of row.
func pick(row map[string]string, columns ...string) map[string]string {
	picked := make(map[string]string, len(columns))
	for _, column := range columns {
		value, ok := row[column]
		if !ok {
			value = "<missing column>"
		}
		picked[column] = value
	}
	return picked
}

// trimFirstLine drops the text's first line and its newline.
func trimFirstLine(text string) string {
	for i, r := range text {
		if r == '\n' {
			return text[i+1:]
		}
	}
	return ""
}
