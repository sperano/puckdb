package similarity

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/similarityfeature"
)

var followupHorizons = [...]int{1, 3, 5}

type Source interface {
	FeatureSet(context.Context, []int, time.Time) (similarityfeature.Set, error)
	Followups(context.Context, []Neighbor, []int, time.Time) ([]Followup, error)
}

type Service struct {
	Source Source
}

func (s *Service) Explore(ctx context.Context, req Request, asOf time.Time) (Result, error) {
	if s == nil || s.Source == nil {
		return Result{}, fmt.Errorf("similarity: source is required")
	}
	seasons := append([]int{req.AnchorSeason}, req.CandidateSeasons...)
	slices.Sort(seasons)
	seasons = slices.Compact(seasons)
	set, err := s.Source.FeatureSet(ctx, seasons, asOf)
	if err != nil {
		return Result{}, err
	}
	result, err := Rank(set, req, nil)
	if err != nil {
		return Result{}, err
	}
	followups, err := s.Source.Followups(ctx, result.Neighbors, followupHorizons[:], asOf)
	if err != nil {
		return Result{}, err
	}
	return Rank(set, req, followups)
}
