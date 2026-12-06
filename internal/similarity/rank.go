package similarity

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/similarityfeature"
)

const (
	selectionBiasNote    = "Selection bias: rankings include only player-seasons meeting the position-specific sample gate and the requested season window."
	survivorshipBiasNote = "Survivorship bias: follow-up distributions use only observed horizons; censored and unavailable careers are counted separately and excluded from quantiles."
	uncertaintyNote      = "Uncertainty: distance is descriptive, not a probability; feature overlap varies when inputs are unavailable, and smaller overlap makes ranks less certain."
)

func Rank(set similarityfeature.Set, req Request, followups []Followup) (Result, error) {
	if err := validateRequest(req); err != nil {
		return Result{}, err
	}
	anchor, ok := findAnchor(set.Rows, req)
	if !ok {
		return Result{}, fmt.Errorf("similarity: eligible anchor player %d season %d is unavailable", req.AnchorPlayerID, req.AnchorSeason)
	}
	result := newResult(set, anchor)
	for _, row := range set.Rows {
		result.CandidateRows++
		neighbor, comparable := compare(anchor, row, req)
		if !comparable {
			continue
		}
		result.EligibleRows++
		result.Neighbors = append(result.Neighbors, neighbor)
	}
	sortNeighbors(result.Neighbors)
	if len(result.Neighbors) > req.Limit {
		result.Neighbors = result.Neighbors[:req.Limit]
	}
	for i := range result.Neighbors {
		result.Neighbors[i].Rank = i + 1
	}
	result.Followups = summarizeFollowups(result.Neighbors, followups)
	return result, nil
}

func validateRequest(req Request) error {
	if req.AnchorPlayerID <= 0 || req.AnchorSeason <= 0 {
		return fmt.Errorf("similarity: anchor player and season are required")
	}
	if req.Limit < 1 || req.Limit > MaxLimit {
		return fmt.Errorf("similarity: limit %d is outside 1..%d", req.Limit, MaxLimit)
	}
	if len(req.CandidateSeasons) == 0 || len(req.CandidateSeasons) > MaxCandidateSeasons {
		return fmt.Errorf("similarity: candidate seasons count is outside 1..%d", MaxCandidateSeasons)
	}
	return nil
}

func findAnchor(rows []similarityfeature.PlayerSeason, req Request) (similarityfeature.PlayerSeason, bool) {
	for _, row := range rows {
		if row.PlayerID == req.AnchorPlayerID && row.Season == req.AnchorSeason && row.Eligible {
			return row, true
		}
	}
	return similarityfeature.PlayerSeason{}, false
}

func newResult(set similarityfeature.Set, anchor similarityfeature.PlayerSeason) Result {
	return Result{AsOf: set.AsOf, CalculationVersion: CalculationVersion,
		FeatureVersion: set.CalculationVersion, Anchor: anchor,
		SelectionBias: selectionBiasNote, SurvivorshipBias: survivorshipBiasNote, Uncertainty: uncertaintyNote}
}

func compare(anchor, candidate similarityfeature.PlayerSeason, req Request) (Neighbor, bool) {
	if !candidate.Eligible || candidate.PositionGroup != anchor.PositionGroup ||
		(candidate.PlayerID == anchor.PlayerID && candidate.Season == anchor.Season) ||
		!slices.Contains(req.CandidateSeasons, candidate.Season) {
		return Neighbor{}, false
	}
	contributions := featureContributions(anchor.Features, candidate.Features)
	if len(contributions) < MinComparableFeatures {
		return Neighbor{}, false
	}
	var squared float64
	for i := range contributions {
		contributions[i].DistanceSquaredContribution /= float64(len(contributions))
		squared += contributions[i].DistanceSquaredContribution
	}
	slices.SortFunc(contributions, compareContributions)
	return Neighbor{PlayerID: candidate.PlayerID, Season: candidate.Season,
		PositionGroup: candidate.PositionGroup, Distance: math.Sqrt(squared), Games: candidate.Games,
		Exposure: candidate.Exposure, FeaturesUsed: len(contributions), Contributions: contributions}, true
}

func featureContributions(anchor, candidate []similarityfeature.Feature) []Contribution {
	byName := make(map[similarityfeature.Name]similarityfeature.Feature, len(candidate))
	for _, feature := range candidate {
		byName[feature.Name] = feature
	}
	var result []Contribution
	for _, feature := range anchor {
		other, ok := byName[feature.Name]
		if !ok || feature.Status != similarityfeature.StatusAvailable || other.Status != similarityfeature.StatusAvailable ||
			feature.Normalized == nil || other.Normalized == nil {
			continue
		}
		delta := *other.Normalized - *feature.Normalized
		result = append(result, Contribution{Feature: feature.Name, AnchorNormalized: *feature.Normalized,
			CandidateNormalized: *other.Normalized, Delta: delta, DistanceSquaredContribution: delta * delta,
			AnchorSampleGames: feature.SampleGames, CandidateSampleGames: other.SampleGames,
			AnchorCoveredGames: feature.CoveredGames, CandidateCoveredGames: other.CoveredGames,
			AnchorCohortSize: feature.CohortSize, CandidateCohortSize: other.CohortSize})
	}
	return result
}

func compareContributions(a, b Contribution) int {
	return cmp.Or(cmp.Compare(b.DistanceSquaredContribution, a.DistanceSquaredContribution),
		cmp.Compare(string(a.Feature), string(b.Feature)))
}

func sortNeighbors(rows []Neighbor) {
	slices.SortFunc(rows, func(a, b Neighbor) int {
		return cmp.Or(cmp.Compare(a.Distance, b.Distance), cmp.Compare(a.Season, b.Season), cmp.Compare(a.PlayerID, b.PlayerID))
	})
}
