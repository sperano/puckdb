// Package similarity ranks comparable player-seasons and explains each
// distance without turning missing features into zeroes.
package similarity

import (
	"time"

	"github.com/sperano/puckdb/internal/similarityfeature"
)

const (
	CalculationVersion    = "player-season-similarity-v1"
	DefaultLimit          = 10
	MaxLimit              = 25
	MaxCandidateSeasons   = 5
	MinComparableFeatures = 3
)

type Request struct {
	AnchorPlayerID   int64
	AnchorSeason     int
	CandidateSeasons []int
	Limit            int
}

type Contribution struct {
	Feature                     similarityfeature.Name
	AnchorNormalized            float64
	CandidateNormalized         float64
	Delta                       float64
	DistanceSquaredContribution float64
	AnchorSampleGames           int
	CandidateSampleGames        int
	AnchorCoveredGames          int
	CandidateCoveredGames       int
	AnchorCohortSize            int
	CandidateCohortSize         int
}

type Neighbor struct {
	Rank          int
	PlayerID      int64
	Season        int
	PositionGroup similarityfeature.PositionGroup
	Distance      float64
	Games         int
	Exposure      int
	FeaturesUsed  int
	Contributions []Contribution
}

type FollowupStatus string

const (
	FollowupObserved    FollowupStatus = "observed"
	FollowupCensored    FollowupStatus = "censored"
	FollowupUnavailable FollowupStatus = "unavailable"
)

type Followup struct {
	PlayerID int64
	Season   int
	Horizon  int
	Status   FollowupStatus
	Games    int
	Seasons  int
}

type Distribution struct {
	Minimum int
	P25     int
	Median  int
	P75     int
	Maximum int
}

type CohortFollowup struct {
	Horizon     int
	Observed    int
	Censored    int
	Unavailable int
	Games       Distribution
	Seasons     Distribution
}

type Result struct {
	AsOf               time.Time
	CalculationVersion string
	FeatureVersion     string
	Anchor             similarityfeature.PlayerSeason
	CandidateRows      int
	EligibleRows       int
	Neighbors          []Neighbor
	Followups          []CohortFollowup
	SelectionBias      string
	SurvivorshipBias   string
	Uncertainty        string
}
