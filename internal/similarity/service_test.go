package similarity

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/similarityfeature"
	"github.com/stretchr/testify/require"
)

func TestServiceExploreOrchestratesFeatureAndFollowupLoads(t *testing.T) {
	asOf := time.Date(2026, 1, 2, 23, 59, 59, 0, time.UTC)
	source := &capturingSimilaritySource{set: testSet([]similarityfeature.PlayerSeason{
		testRow(1, 20242025, 0, 0, 0),
		testRow(2, 20232024, .1, .1, .1),
	})}
	service := &Service{Source: source}

	result, err := service.Explore(context.Background(), Request{
		AnchorPlayerID: 1, AnchorSeason: 20242025,
		CandidateSeasons: []int{20242025, 20232024}, Limit: 1,
	}, asOf)

	require.NoError(t, err)
	require.Equal(t, []int{20232024, 20242025}, source.featureSeasons)
	require.Equal(t, asOf, source.featureAsOf)
	require.Equal(t, []int{1, 3, 5}, source.followupHorizons)
	require.Equal(t, []int64{2}, []int64{source.followupNeighbors[0].PlayerID})
	require.Equal(t, asOf, source.followupAsOf)
	require.Equal(t, []int64{2}, []int64{result.Neighbors[0].PlayerID})
}

func TestServiceExploreRequiresSource(t *testing.T) {
	_, err := (&Service{}).Explore(context.Background(), Request{}, time.Time{})
	require.EqualError(t, err, "similarity: source is required")

	var service *Service
	_, err = service.Explore(context.Background(), Request{}, time.Time{})
	require.EqualError(t, err, "similarity: source is required")
}

type capturingSimilaritySource struct {
	set               similarityfeature.Set
	featureSeasons    []int
	featureAsOf       time.Time
	followupNeighbors []Neighbor
	followupHorizons  []int
	followupAsOf      time.Time
}

func (s *capturingSimilaritySource) FeatureSet(_ context.Context, seasons []int, asOf time.Time) (similarityfeature.Set, error) {
	s.featureSeasons = append([]int(nil), seasons...)
	s.featureAsOf = asOf
	return s.set, nil
}

func (s *capturingSimilaritySource) Followups(_ context.Context, neighbors []Neighbor, horizons []int, asOf time.Time) ([]Followup, error) {
	s.followupNeighbors = append([]Neighbor(nil), neighbors...)
	s.followupHorizons = append([]int(nil), horizons...)
	s.followupAsOf = asOf
	return []Followup{{PlayerID: neighbors[0].PlayerID, Season: neighbors[0].Season,
		Horizon: horizons[0], Status: FollowupObserved}}, nil
}
