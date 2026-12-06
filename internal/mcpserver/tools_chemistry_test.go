package mcpserver

import (
	"context"
	"encoding/csv"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/chemistry"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/require"
)

type fixedChemistryExplorer struct {
	result chemistry.Result
	err    error
}

func (e fixedChemistryExplorer) Explore(context.Context, chemistry.Request) (chemistry.Result, error) {
	return e.result, e.err
}

func TestChemistryRequestRequiresCutoffAndBoundsLimit(t *testing.T) {
	base := map[string]any{playerIDArg: float64(7), seasonParam.name: float64(20252026)}
	_, errResult := chemistryRequest(requestWith(base))
	require.Equal(t, "as_of is required", resultText(t, errResult))

	base[chemistryAsOfArg] = "2026-01-02"
	request, errResult := chemistryRequest(requestWith(base))
	require.Nil(t, errResult)
	require.Equal(t, chemistry.DefaultLimit, request.Limit)
	require.Equal(t, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), request.AsOf)

	base[chemistryLimitParam.name] = float64(chemistry.MaxLimit + 1)
	_, errResult = chemistryRequest(requestWith(base))
	require.True(t, errResult.IsError)
	require.Contains(t, resultText(t, errResult), "invalid limit")

	base[chemistryLimitParam.name] = float64(0)
	_, errResult = chemistryRequest(requestWith(base))
	require.True(t, errResult.IsError)
	require.Contains(t, resultText(t, errResult), "invalid limit")
}

func TestChemistryToolReportsDependencyErrors(t *testing.T) {
	args := map[string]any{playerIDArg: float64(7), seasonParam.name: float64(20252026), chemistryAsOfArg: "2026-01-02"}
	tool := playerChemistryTool(fixedChemistryExplorer{err: errors.New("explore failed")}, fakePlayerNames{})
	result := callTool(t, tool.Handler, args)
	require.True(t, result.IsError)
	require.Equal(t, "explore failed", resultText(t, result))

	tool = playerChemistryTool(fixedChemistryExplorer{result: chemistry.Result{}}, fakePlayerNames{err: errors.New("names failed")})
	result = callTool(t, tool.Handler, args)
	require.True(t, result.IsError)
	require.Equal(t, "player names: names failed", resultText(t, result))
}

func TestChemistryTextIncludesGraphDenominatorsCoverageAndWarning(t *testing.T) {
	value := 1.0
	result := chemistry.Result{PlayerID: 1, Season: 20252026,
		AsOf: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), CalculationVersion: chemistry.CalculationVersion,
		Strength: "even strength", Coverage: chemistry.Coverage{EligibleGames: 3, TimelineGames: 3,
			ShiftCoveredGames: 2, EventCoveredGames: 1, Partial: true},
		Interpretation: "not causal", Uncertainty: "approximate interval",
		Edges: []chemistry.Edge{{TeammateID: 2, GamesTogether: 2, Sample: "low",
			Together:    chemistry.Split{TOISeconds: 120, RateSeconds: 60, GoalsFor: 1, GoalsForPer60: &value},
			PlayerApart: chemistry.Split{TOISeconds: 180, RateSeconds: 120}, SharedTOIShare: .4,
			TopOpponentID: 3, TopOpponentSeconds: 50, NetGoalRateDifference: &value}}}
	text, err := chemistryText(result, []sqlcdb.ListPlayerNamesByIDsRow{
		{ID: 1, FirstName: "Anchor", LastName: "Player"}, {ID: 2, FirstName: "Line", LastName: "Mate"},
		{ID: 3, FirstName: "Top", LastName: "Opponent"},
	})
	require.NoError(t, err)
	metadata, row := parseChemistryText(t, text)
	require.Equal(t, "3", metadata["eligible_games"])
	require.Equal(t, "2", metadata["shift_covered_games"])
	require.Equal(t, "1", metadata["event_covered_games"])
	require.Equal(t, "0", metadata["shift_gap_games"])
	require.Equal(t, "0", metadata["event_gap_games"])
	require.Equal(t, "true", metadata["partial_coverage"])
	require.Equal(t, "60", row["together_rate_seconds"])
	require.Equal(t, "120", row["player_apart_rate_seconds"])
	require.Equal(t, "1.00", row["together_goals_for_per_60"])
	require.Equal(t, "low", row["sample"])
	require.Equal(t, "Top Opponent", row["top_opponent"])
	require.Contains(t, text, "graph teammate_network")
	require.Contains(t, text, `"1 Anchor Player" -- "2 Line Mate" [label="2.0 min", weight=0.40]`)
	require.Contains(t, text, "not causal")
	require.Contains(t, text, "approximate interval")
}

func TestChemistryToolIncludesTopOpponentName(t *testing.T) {
	args := map[string]any{playerIDArg: float64(1), seasonParam.name: float64(20252026), chemistryAsOfArg: "2026-01-02"}
	result := chemistry.Result{PlayerID: 1, Season: 20252026, AsOf: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		Edges: []chemistry.Edge{{TeammateID: 2, TopOpponentID: 3}}}
	tool := playerChemistryTool(fixedChemistryExplorer{result: result}, fakePlayerNames{rows: []sqlcdb.ListPlayerNamesByIDsRow{
		{ID: 1, FirstName: "Anchor"}, {ID: 2, FirstName: "Mate"}, {ID: 3, FirstName: "Named", LastName: "Opponent"},
	}})
	toolResult := callTool(t, tool.Handler, args)
	require.False(t, toolResult.IsError)
	require.Contains(t, resultText(t, toolResult), "Named Opponent")
}

func parseChemistryText(t *testing.T, text string) (map[string]string, map[string]string) {
	t.Helper()
	header, _, ok := strings.Cut(text, "\n")
	require.True(t, ok)
	metadata := map[string]string{}
	for _, field := range strings.Fields(strings.TrimPrefix(header, commentPrefix)) {
		key, value, found := strings.Cut(field, "=")
		if found {
			metadata[key] = value
		}
	}
	const section = commentPrefix + "network edges and together/apart splits\n"
	_, csvText, ok := strings.Cut(text, section)
	require.True(t, ok)
	records, err := csv.NewReader(strings.NewReader(csvText)).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Len(t, records[1], len(records[0]))
	row := make(map[string]string, len(records[0]))
	for i, name := range records[0] {
		row[name] = records[1][i]
	}
	return metadata, row
}
