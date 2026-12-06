package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/similarity"
	"github.com/sperano/puckdb/internal/similarityfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/require"
)

func TestSimilarityRequestBoundsAndCanonicalizes(t *testing.T) {
	req := requestWith(map[string]any{playerIDArg: float64(7), seasonParam.name: float64(20242025),
		similaritySeasonsArg: []any{float64(20232024), float64(20222023), float64(20232024)},
		similarityAsOfArg:    "2026-01-02"})
	got, asOf, errResult := similarityRequest(req)
	require.Nil(t, errResult)
	require.Equal(t, []int{20222023, 20232024}, got.CandidateSeasons)
	require.Equal(t, similarity.DefaultLimit, got.Limit)
	require.Equal(t, time.Date(2026, 1, 2, 23, 59, 59, 999999999, time.UTC), asOf)

	tooMany := []any{float64(20202021), float64(20212022), float64(20222023), float64(20232024), float64(20242025), float64(20252026)}
	req = requestWith(map[string]any{playerIDArg: float64(7), seasonParam.name: float64(20242025),
		similaritySeasonsArg: tooMany, similarityAsOfArg: "2026-01-02"})
	_, _, errResult = similarityRequest(req)
	require.True(t, errResult.IsError)
	require.Contains(t, resultText(t, errResult), "want 1 to 5")

	req = requestWith(map[string]any{playerIDArg: float64(7), seasonParam.name: float64(20242025),
		similaritySeasonsArg: []any{float64(20232024)}, similarityAsOfArg: "2026-01-02",
		similarityLimitParam.name: float64(7)})
	got, _, errResult = similarityRequest(req)
	require.Nil(t, errResult)
	require.Equal(t, 7, got.Limit)
}

func TestSimilarityRequestRequiresValidAsOf(t *testing.T) {
	args := map[string]any{playerIDArg: float64(7), seasonParam.name: float64(20242025),
		similaritySeasonsArg: []any{float64(20232024)}}
	_, _, errResult := similarityRequest(requestWith(args))
	require.Equal(t, "as_of is required", resultText(t, errResult))

	args[similarityAsOfArg] = "2026-02-30"
	_, _, errResult = similarityRequest(requestWith(args))
	require.Equal(t, `invalid as_of "2026-02-30": want a date as YYYY-MM-DD`, resultText(t, errResult))
}

func TestSimilarityToolReportsDependencyErrors(t *testing.T) {
	args := map[string]any{playerIDArg: float64(7), seasonParam.name: float64(20242025),
		similaritySeasonsArg: []any{float64(20232024)}, similarityAsOfArg: "2026-01-02"}

	tool := playerSimilarityTool(failingSimilarityExplorer{err: errors.New("explore failed")}, fakePlayerNames{})
	result := callTool(t, tool.Handler, args)
	require.True(t, result.IsError)
	require.Equal(t, "explore failed", resultText(t, result))

	tool = playerSimilarityTool(unusedSimilarityExplorer{}, fakePlayerNames{err: errors.New("names failed")})
	result = callTool(t, tool.Handler, args)
	require.True(t, result.IsError)
	require.Equal(t, "player names: names failed", resultText(t, result))
}

func TestSimilarityTextExposesEvidenceAndBias(t *testing.T) {
	result := similarity.Result{AsOf: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		CalculationVersion: similarity.CalculationVersion, FeatureVersion: similarityfeature.CalculationVersion,
		Anchor:        similarityfeature.PlayerSeason{PlayerID: 1, Season: 20242025, PositionGroup: similarityfeature.PositionCenter, Games: 82, Exposure: 60000},
		SelectionBias: "selection note", SurvivorshipBias: "survivorship note", Uncertainty: "uncertainty note",
		Neighbors: []similarity.Neighbor{{Rank: 1, PlayerID: 2, Season: 20232024, PositionGroup: similarityfeature.PositionCenter,
			Distance: .25, Games: 80, Exposure: 59000, FeaturesUsed: 3,
			Contributions: []similarity.Contribution{{Feature: similarityfeature.FeaturePointsPer60,
				AnchorNormalized: .1, CandidateNormalized: .2, Delta: .1, DistanceSquaredContribution: .01,
				AnchorSampleGames: 82, CandidateSampleGames: 80, AnchorCoveredGames: 82, CandidateCoveredGames: 79,
				AnchorCohortSize: 100, CandidateCohortSize: 98}}}},
		Followups: []similarity.CohortFollowup{{Horizon: 3, Observed: 1, Censored: 2}}}
	text, err := similarityText(result, []sqlcdb.ListPlayerNamesByIDsRow{{ID: 2, FirstName: "Known", LastName: "Neighbor"}})
	require.NoError(t, err)
	require.Contains(t, text, "Known Neighbor")
	require.Contains(t, text, "anchor_sample_games,candidate_sample_games")
	require.Contains(t, text, "horizon_seasons,observed,censored,unavailable")
	require.Contains(t, text, "1,2,Known Neighbor,20232024,C,0.2500,80,59000,3")
	require.Contains(t, text, "1,2,points_per_60,0.1000,0.2000,0.1000,0.0100,82,80,82,79,100,98")
	require.Contains(t, text, "3,1,2,0,0,0,0,0,0,0,0,0,0,0")
	require.Contains(t, text, "selection note")
	require.Contains(t, text, "survivorship note")
	require.Contains(t, text, "uncertainty note")
}

type unusedSimilarityExplorer struct{}

func (unusedSimilarityExplorer) Explore(context.Context, similarity.Request, time.Time) (similarity.Result, error) {
	return similarity.Result{}, nil
}

type failingSimilarityExplorer struct{ err error }

func (e failingSimilarityExplorer) Explore(context.Context, similarity.Request, time.Time) (similarity.Result, error) {
	return similarity.Result{}, e.err
}

var _ SimilarityExplorer = unusedSimilarityExplorer{}
