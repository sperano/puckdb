package similarity

import (
	"math"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/similarityfeature"
	"github.com/stretchr/testify/require"
)

func TestRankKnownNeighborsAndContributions(t *testing.T) {
	set := testSet([]similarityfeature.PlayerSeason{
		testRow(1, 20242025, 0, 0, 0),
		testRow(2, 20232024, .1, .2, .3),
		testRow(3, 20232024, 1, 1, 1),
	})
	result, err := Rank(set, Request{AnchorPlayerID: 1, AnchorSeason: 20242025,
		CandidateSeasons: []int{20232024}, Limit: 2}, nil)
	require.NoError(t, err)
	require.Equal(t, []int64{2, 3}, []int64{result.Neighbors[0].PlayerID, result.Neighbors[1].PlayerID})
	require.InDelta(t, .09/3, result.Neighbors[0].Contributions[0].DistanceSquaredContribution, 1e-12)
	require.Equal(t, similarityfeature.FeatureShotsPer60, result.Neighbors[0].Contributions[0].Feature)
}

func TestRankStableTies(t *testing.T) {
	set := testSet([]similarityfeature.PlayerSeason{
		testRow(1, 20242025, 0, 0, 0),
		testRow(9, 20232024, 1, 0, 0),
		testRow(4, 20222023, -1, 0, 0),
		testRow(3, 20232024, -1, 0, 0),
	})
	result, err := Rank(set, Request{AnchorPlayerID: 1, AnchorSeason: 20242025,
		CandidateSeasons: []int{20232024, 20222023}, Limit: 3}, nil)
	require.NoError(t, err)
	require.Equal(t, []int64{4, 3, 9}, []int64{result.Neighbors[0].PlayerID, result.Neighbors[1].PlayerID, result.Neighbors[2].PlayerID})
}

func TestRankFiltersCandidates(t *testing.T) {
	defense := testRow(2, 20232024, 0, 0, 0)
	defense.PositionGroup = similarityfeature.PositionDefense
	ineligible := testRow(3, 20232024, 0, 0, 0)
	ineligible.Eligible = false
	set := testSet([]similarityfeature.PlayerSeason{
		testRow(1, 20242025, 0, 0, 0),
		defense,
		ineligible,
		testRow(4, 20212022, 0, 0, 0),
		testRow(5, 20232024, .1, .1, .1),
	})
	result, err := Rank(set, Request{AnchorPlayerID: 1, AnchorSeason: 20242025,
		CandidateSeasons: []int{20232024, 20242025}, Limit: 5}, nil)
	require.NoError(t, err)
	require.Equal(t, []int64{5}, []int64{result.Neighbors[0].PlayerID})
	require.Equal(t, 1, result.EligibleRows)
}

func TestRankLimitsNeighborsAfterDistanceSort(t *testing.T) {
	set := testSet([]similarityfeature.PlayerSeason{
		testRow(1, 20242025, 0, 0, 0),
		testRow(2, 20232024, .3, .3, .3),
		testRow(3, 20232024, .1, .1, .1),
		testRow(4, 20232024, .2, .2, .2),
	})
	result, err := Rank(set, Request{AnchorPlayerID: 1, AnchorSeason: 20242025,
		CandidateSeasons: []int{20232024}, Limit: 2}, nil)
	require.NoError(t, err)
	require.Equal(t, []int64{3, 4}, []int64{result.Neighbors[0].PlayerID, result.Neighbors[1].PlayerID})
	require.Equal(t, []int{1, 2}, []int{result.Neighbors[0].Rank, result.Neighbors[1].Rank})
}

func TestRankUnavailableFeaturesDoNotBecomeZero(t *testing.T) {
	anchor := testRow(1, 20242025, 0, 0, 0)
	candidate := testRow(2, 20232024, 0, 0, 0)
	anchor.Features = append(anchor.Features, availableFeature(similarityfeature.FeatureAge, 1))
	candidate.Features = append(candidate.Features, availableFeature(similarityfeature.FeatureAge, 10))
	candidate.Features[2].Status = similarityfeature.StatusMissing
	candidate.Features[2].Normalized = nil
	result, err := Rank(testSet([]similarityfeature.PlayerSeason{anchor, candidate}), Request{
		AnchorPlayerID: 1, AnchorSeason: 20242025, CandidateSeasons: []int{20232024}, Limit: 1}, nil)
	require.NoError(t, err)
	require.Len(t, result.Neighbors, 1)
	require.Equal(t, 3, result.Neighbors[0].FeaturesUsed)
	require.InDelta(t, math.Sqrt(27), result.Neighbors[0].Distance, 1e-12,
		"the available age gap must not be replaced by the missing feature")

	candidate.Features[1].Status = similarityfeature.StatusMissing
	candidate.Features[1].Normalized = nil
	result, err = Rank(testSet([]similarityfeature.PlayerSeason{anchor, candidate}), Request{
		AnchorPlayerID: 1, AnchorSeason: 20242025, CandidateSeasons: []int{20232024}, Limit: 1}, nil)
	require.NoError(t, err)
	require.Empty(t, result.Neighbors)
}

func TestRankValidatesRequestAndAnchor(t *testing.T) {
	set := testSet([]similarityfeature.PlayerSeason{testRow(1, 20242025, 0, 0, 0)})
	tests := []struct {
		name string
		req  Request
		want string
	}{
		{name: "zero limit", req: Request{AnchorPlayerID: 1, AnchorSeason: 20242025, CandidateSeasons: []int{20232024}}, want: "similarity: limit 0 is outside 1..25"},
		{name: "large limit", req: Request{AnchorPlayerID: 1, AnchorSeason: 20242025, CandidateSeasons: []int{20232024}, Limit: MaxLimit + 1}, want: "similarity: limit 26 is outside 1..25"},
		{name: "no candidates", req: Request{AnchorPlayerID: 1, AnchorSeason: 20242025, Limit: 1}, want: "similarity: candidate seasons count is outside 1..5"},
		{name: "missing anchor", req: Request{AnchorPlayerID: 9, AnchorSeason: 20242025, CandidateSeasons: []int{20232024}, Limit: 1}, want: "similarity: eligible anchor player 9 season 20242025 is unavailable"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Rank(set, test.req, nil)
			require.EqualError(t, err, test.want)
		})
	}

	set.Rows[0].Eligible = false
	_, err := Rank(set, Request{AnchorPlayerID: 1, AnchorSeason: 20242025,
		CandidateSeasons: []int{20232024}, Limit: 1}, nil)
	require.EqualError(t, err, "similarity: eligible anchor player 1 season 20242025 is unavailable")
}

func availableFeature(name similarityfeature.Name, value float64) similarityfeature.Feature {
	return similarityfeature.Feature{Name: name, Status: similarityfeature.StatusAvailable, Normalized: &value}
}

func TestRankFollowupDistributionSeparatesCensoring(t *testing.T) {
	set := testSet([]similarityfeature.PlayerSeason{
		testRow(1, 20242025, 0, 0, 0),
		testRow(2, 20232024, 0, 0, 0),
		testRow(3, 20232024, 1, 1, 1),
		testRow(4, 20232024, 2, 2, 2),
		testRow(5, 20232024, 3, 3, 3),
	})
	rows := []Followup{{PlayerID: 2, Season: 20232024, Horizon: 3, Status: FollowupObserved, Games: 100, Seasons: 2},
		{PlayerID: 3, Season: 20232024, Horizon: 3, Status: FollowupCensored},
		{PlayerID: 4, Season: 20232024, Horizon: 3, Status: FollowupUnavailable}}
	result, err := Rank(set, Request{AnchorPlayerID: 1, AnchorSeason: 20242025, CandidateSeasons: []int{20232024}, Limit: 4}, rows)
	require.NoError(t, err)
	require.Equal(t, CohortFollowup{Horizon: 3, Observed: 1, Censored: 1, Unavailable: 2,
		Games:   Distribution{Minimum: 100, P25: 100, Median: 100, P75: 100, Maximum: 100},
		Seasons: Distribution{Minimum: 2, P25: 2, Median: 2, P75: 2, Maximum: 2}}, result.Followups[0])
}

func TestDistributionQuantiles(t *testing.T) {
	require.Equal(t, Distribution{Minimum: 10, P25: 20, Median: 30, P75: 40, Maximum: 50},
		distribution([]int{50, 10, 40, 20, 30}))
	require.Equal(t, Distribution{}, distribution(nil))
}

func testSet(rows []similarityfeature.PlayerSeason) similarityfeature.Set {
	return similarityfeature.Set{AsOf: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		CalculationVersion: similarityfeature.CalculationVersion, Rows: rows}
}

func testRow(player int64, season int, values ...float64) similarityfeature.PlayerSeason {
	names := []similarityfeature.Name{similarityfeature.FeaturePointsPer60, similarityfeature.FeatureGoalsPer60, similarityfeature.FeatureShotsPer60}
	features := make([]similarityfeature.Feature, len(values))
	for i, value := range values {
		value := value
		features[i] = similarityfeature.Feature{Name: names[i], Status: similarityfeature.StatusAvailable, Normalized: &value}
	}
	return similarityfeature.PlayerSeason{PlayerID: player, Season: season, PositionGroup: similarityfeature.PositionCenter,
		Games: 82, Exposure: 1000, Eligible: true, Features: features}
}
