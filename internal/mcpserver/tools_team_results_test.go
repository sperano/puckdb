package mcpserver

import (
	"strconv"
	"testing"

	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTeamRecentResultsAgainstPostgres(t *testing.T) {
	queries := openComparisonFixture(t)
	tool := comparisonTool(t, queries, teamRecentResultsToolName)
	call := func(args map[string]any) [][]string {
		t.Helper()
		full := map[string]any{teamIDParam.name: float64(cmpTeamA), seasonParam.name: float64(testSeasonID)}
		for key, value := range args {
			full[key] = value
		}
		result := callTool(t, tool.Handler, full)
		text := resultText(t, result)
		require.False(t, result.IsError, text)
		if text == noResultsText {
			return nil
		}
		return parseCSV(t, text)
	}
	game := func(offset int) string { return strconv.FormatInt(cmpGameBase+int64(offset), 10) }
	opponent := strconv.Itoa(cmpTeamB)
	header := []string{"game_id", "game_date", "game_type", "venue", "opponent_id", "opponent_abbrev",
		"goals_for", "goals_against", "result", "decided_in"}
	playoffLoss := []string{game(4), "2026-04-20", "playoffs", "home", opponent, "CMB", "1", "2", "L", "OT"}
	shootoutWin := []string{game(7), "2025-11-15", "regular_season", "away", opponent, "CMB", "4", "3", "W", "SO"}
	overtimeLoss := []string{game(3), "2025-10-30", "regular_season", "away", opponent, "CMB", "2", "3", "OTL", "OT"}
	regulationLoss := []string{game(9), "2025-12-01", "regular_season", "home", opponent, "CMB", "1", "3", "L", "REG"}
	regulationWin := []string{game(1), "2025-10-10", "regular_season", "home", opponent, "CMB", "3", "2", "W", "REG"}

	t.Run("both game types, newest first", func(t *testing.T) {
		assert.Equal(t, [][]string{header, playoffLoss, regulationLoss, shootoutWin, overtimeLoss, regulationWin}, call(nil),
			"no unplayed, preseason, other-season or other-club game")
	})
	t.Run("limit", func(t *testing.T) {
		assert.Equal(t, [][]string{header, playoffLoss, regulationLoss}, call(map[string]any{teamRecentResultsLimitParam.name: float64(2)}))
	})
	t.Run("regular season", func(t *testing.T) {
		assert.Equal(t, [][]string{header, regulationLoss, shootoutWin, overtimeLoss, regulationWin},
			call(map[string]any{thresholdGameTypeArg: "regular_season"}))
	})
	t.Run("playoffs", func(t *testing.T) {
		assert.Equal(t, [][]string{header, playoffLoss}, call(map[string]any{thresholdGameTypeArg: " playoffs "}))
	})
	t.Run("blank game type keeps both", func(t *testing.T) {
		assert.Len(t, call(map[string]any{thresholdGameTypeArg: "  "}), 6)
	})
}

func TestTeamRecentResultsDefaultLimit(t *testing.T) {
	result, db := callNHLTool(t, teamRecentResultsToolName, map[string]any{
		teamIDParam.name: float64(cmpTeamA), seasonParam.name: float64(testSeasonID),
	})
	require.False(t, result.IsError, resultText(t, result))
	require.Len(t, db.calls, 1)
	assert.Equal(t, []any{int64(cmpTeamA), testSeasonID, sqlcdb.NullGameType{}, int32(defaultTeamRecentResults)}, db.calls[0].args)
}

func TestTeamRecentResultsRejectsArgumentsBeforeSQL(t *testing.T) {
	cases := map[string]struct {
		args map[string]any
		want string
	}{
		"limit zero": {map[string]any{teamIDParam.name: float64(cmpTeamA), seasonParam.name: float64(testSeasonID),
			teamRecentResultsLimitParam.name: float64(0)}, "invalid limit 0: want an integer from 1 to 112"},
		"limit above max": {map[string]any{teamIDParam.name: float64(cmpTeamA), seasonParam.name: float64(testSeasonID),
			teamRecentResultsLimitParam.name: float64(maxTeamRecentResults + 1)}, "invalid limit 113: want an integer from 1 to 112"},
		"preseason": {map[string]any{teamIDParam.name: float64(cmpTeamA), seasonParam.name: float64(testSeasonID),
			thresholdGameTypeArg: "preseason"}, `unknown game_type "preseason"; accepted: regular_season, playoffs`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			result, db := callNHLTool(t, teamRecentResultsToolName, tc.args)
			assert.True(t, result.IsError)
			assert.Equal(t, tc.want, resultText(t, result))
			assert.Empty(t, db.calls)
		})
	}
}
