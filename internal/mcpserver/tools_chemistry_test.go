package mcpserver

import (
	"context"
	"errors"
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
}

func TestChemistryToolReportsDependencyErrors(t *testing.T) {
	args := map[string]any{playerIDArg: float64(7), seasonParam.name: float64(20252026), chemistryAsOfArg: "2026-01-02"}
	tool := playerChemistryTool(fixedChemistryExplorer{err: errors.New("explore failed")}, fakePlayerNames{})
	result := callTool(t, tool.Handler, args)
	require.True(t, result.IsError)
	require.Equal(t, "explore failed", resultText(t, result))
}

func TestChemistryTextIncludesGraphDenominatorsCoverageAndWarning(t *testing.T) {
	value := 1.25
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
	require.Contains(t, text, "partial_coverage=true")
	require.Contains(t, text, "graph teammate_network")
	require.Contains(t, text, `"1 Anchor Player" -- "2 Line Mate"`)
	require.Contains(t, text, "together_seconds,player_apart_seconds,teammate_apart_seconds")
	require.Contains(t, text, "together_rate_seconds,player_apart_rate_seconds")
	require.Contains(t, text, "not causal")
	require.Contains(t, text, "approximate interval")
}
