package mcpserver

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedComparisonClubStats adds the club stints get_player_nhl_seasons
// reads: the forward traded from C to A during the test season (C's stint
// first by its first box-score game, though C's ID is larger), a
// prior-season stint with A and one with a club he has no box score for,
// a playoff stint, an AHL season that must not be listed, and the
// goalie's season.
func seedComparisonClubStats(t *testing.T, exec func(string, ...any)) {
	t.Helper()
	skater := `
INSERT INTO club_skater_stats (season, game_type, team_id, player_id, games_played, goals, assists, points, plus_minus,
    penalty_minutes, power_play_goals, shorthanded_goals, game_winning_goals, overtime_goals, shots, shooting_pctg,
    avg_toi_per_game, avg_shifts_per_game, faceoff_win_pctg)
VALUES ($1, $2, $3, $4, $5, $6, 0, $6, 0, 0, 0, 0, 0, 0, $7, $8, $9, 20, $10)`
	exec(skater, testSeasonID, "regular_season", cmpTeamA, cmpForward, 40, 10, 80, 0.125, 1062, 0.5)
	exec(skater, testSeasonID, "regular_season", cmpTeamC, cmpForward, 30, 8, 60, 0.13333, 1080, 0.45)
	exec(skater, cmpPriorSeason, "regular_season", cmpTeamA, cmpForward, 50, 20, 100, 0.2, 1000, 0.5)
	exec(skater, cmpPriorSeason, "regular_season", cmpTeamNoGames, cmpForward, 20, 4, 40, 0.1, 900, 0)
	exec(skater, testSeasonID, "playoffs", cmpTeamA, cmpForward, 4, 3, 5, 0.6, 1100, 1)
	exec(`
INSERT INTO player_season_totals (player_id, season, game_type, league_abbrev, sequence, team_name, games_played)
VALUES ($1, $2, 'regular_season', 'AHL', 1, 'Compare Farm', 12)`, cmpForward, cmpPriorSeason)
	exec(`
INSERT INTO club_goalie_stats (season, game_type, team_id, player_id, games_played, games_started, wins, losses,
    overtime_losses, goals_against_average, save_percentage, shots_against, saves, goals_against, shutouts, goals,
    assists, points, penalty_minutes, toi_seconds)
VALUES ($1, 'regular_season', $2, $3, 30, 29, 18, 9, 3, 2.4567, 0.91234, 900, 821, 79, 2, 0, 1, 1, 0, 108000)`,
		testSeasonID, cmpTeamA, cmpGoalie)
}

// nhlSeasonsSections splits a get_player_nhl_seasons result into its
// header line and the rows of its skaters and goalies sections.
func nhlSeasonsSections(t *testing.T, text string) (header string, skaters, goalies [][]string) {
	t.Helper()
	header, rest, _ := strings.Cut(text, "\n")
	skaterText, goalieText, found := strings.Cut(rest, commentPrefix+nhlSeasonsGoalieSection+"\n")
	require.True(t, found, text)
	skaterText = strings.TrimPrefix(skaterText, commentPrefix+nhlSeasonsSkaterSection+"\n")
	rows := func(section string) [][]string {
		if strings.TrimSpace(section) == noResultsText {
			return nil
		}
		return parseCSV(t, section)[1:]
	}
	return header, rows(skaterText), rows(goalieText)
}

func TestPlayerNHLSeasonsAgainstPostgres(t *testing.T) {
	queries := openComparisonFixture(t)
	tool := comparisonTool(t, queries, playerNHLSeasonsToolName)
	call := func(args map[string]any) (string, [][]string, [][]string) {
		t.Helper()
		result := callTool(t, tool.Handler, args)
		text := resultText(t, result)
		require.False(t, result.IsError, text)
		return nhlSeasonsSections(t, text)
	}
	ids := []any{float64(cmpGoalie), float64(cmpForward), float64(cmpIdle)}
	forward, goalie, teamA, teamC, teamZ := strconv.Itoa(cmpForward), strconv.Itoa(cmpGoalie),
		strconv.Itoa(cmpTeamA), strconv.Itoa(cmpTeamC), strconv.Itoa(cmpTeamNoGames)
	prior, season := strconv.Itoa(int(cmpPriorSeason)), strconv.Itoa(int(testSeasonID))

	t.Run("every season", func(t *testing.T) {
		header, skaters, goalies := call(map[string]any{playerIDsParam.name: ids})
		assert.Equal(t, "# game_type=regular_season from_season=19171918 to_season=99999999 players_without_seasons="+
			strconv.Itoa(cmpIdle), header)
		// player_id, first_name, last_name, season, team_id, team_abbrev, first_game_date, gp, goals, assists,
		// points, plus_minus, pim, ppg, shg, gwg, otg, sog, shooting_pct, avg_toi_min, faceoff_pct
		assert.Equal(t, [][]string{
			{forward, "Cmp", "Forward", prior, teamA, "CMA", "2025-03-01", "50", "20", "0", "20", "0", "0", "0", "0", "0", "0", "100", "0.2", "16.7", "0.5"},
			{forward, "Cmp", "Forward", prior, teamZ, "CMZ", "", "20", "4", "0", "4", "0", "0", "0", "0", "0", "0", "40", "0.1", "15", "0"},
			{forward, "Cmp", "Forward", season, teamC, "CMC", "2025-10-05", "30", "8", "0", "8", "0", "0", "0", "0", "0", "0", "60", "0.133", "18", "0.45"},
			{forward, "Cmp", "Forward", season, teamA, "CMA", "2025-10-10", "40", "10", "0", "10", "0", "0", "0", "0", "0", "0", "80", "0.125", "17.7", "0.5"},
		}, skaters, "one row per stint, in stint order; no AHL season, no playoffs")
		// player_id, first_name, last_name, season, team_id, team_abbrev, first_game_date, gp, gs, wins, losses,
		// otl, shutouts, shots_against, saves, goals_against, sv_pct, gaa, toi_min
		assert.Equal(t, [][]string{
			{goalie, "Cmp", "Goalie", season, teamA, "CMA", "2025-10-10", "30", "29", "18", "9", "3", "2", "900", "821", "79", "0.912", "2.46", "1800"},
		}, goalies)
	})
	t.Run("season range", func(t *testing.T) {
		header, skaters, goalies := call(map[string]any{playerIDsParam.name: []any{float64(cmpForward)},
			thresholdFromSeasonParam.name: float64(testSeasonID), thresholdToSeasonParam.name: float64(testSeasonID)})
		assert.Equal(t, "# game_type=regular_season from_season=20252026 to_season=20252026 players_without_seasons=none", header)
		require.Len(t, skaters, 2)
		assert.Equal(t, []string{teamC, teamA}, []string{skaters[0][4], skaters[1][4]})
		assert.Empty(t, goalies)
	})
	t.Run("playoffs", func(t *testing.T) {
		_, skaters, goalies := call(map[string]any{playerIDsParam.name: ids, thresholdGameTypeArg: "playoffs"})
		require.Len(t, skaters, 1)
		assert.Equal(t, []string{season, teamA, "4", "3"}, []string{skaters[0][3], skaters[0][4], skaters[0][7], skaters[0][8]})
		assert.Empty(t, goalies)
	})
}

func TestPlayerNHLSeasonsRejectsArgumentsBeforeSQL(t *testing.T) {
	tooMany := make([]any, maxNHLSeasonPlayers+1)
	for i := range tooMany {
		tooMany[i] = float64(cmpForward + i)
	}
	cases := map[string]struct {
		args map[string]any
		want string
	}{
		"no IDs":       {map[string]any{playerIDsParam.name: []any{}}, "player_ids: 0 distinct IDs, want 1 to 5"},
		"too many IDs": {map[string]any{playerIDsParam.name: tooMany}, "player_ids: 6 distinct IDs, want 1 to 5"},
		"reversed range": {map[string]any{playerIDsParam.name: []any{float64(cmpForward)},
			thresholdFromSeasonParam.name: float64(testSeasonID), thresholdToSeasonParam.name: float64(cmpPriorSeason)},
			"from_season 20252026 is after to_season 20242025"},
		"unknown game type": {map[string]any{playerIDsParam.name: []any{float64(cmpForward)}, thresholdGameTypeArg: "all_star"},
			`unknown game_type "all_star"; accepted: regular_season, playoffs`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			result, db := callNHLTool(t, playerNHLSeasonsToolName, tc.args)
			assert.True(t, result.IsError)
			assert.Equal(t, tc.want, resultText(t, result))
			assert.Empty(t, db.calls)
		})
	}
}
