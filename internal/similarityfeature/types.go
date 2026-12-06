// Package similarityfeature builds comparable, league-independent
// player-season feature vectors from playerfeature and usagefeature outputs.
// Missing inputs remain missing; they are never imputed as zero.
package similarityfeature

import (
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagefeature"
)

const (
	CalculationVersion = "similarity-features-v1"

	MinSkaterGames       = 20
	MinSkaterTOISeconds  = 300 * 60
	MinGoalieAppearances = 10
	MinGoalieShots       = 200
	MinCohortPlayers     = 3

	AgeReferenceYears = 27
	AgeScaleYears     = 5
)

type PositionGroup string

const (
	PositionCenter  PositionGroup = "C"
	PositionWing    PositionGroup = "W"
	PositionDefense PositionGroup = "D"
	PositionGoalie  PositionGroup = "G"
)

type Name string

const (
	FeatureAge                     Name = "age"
	FeaturePointsPer60             Name = "points_per_60"
	FeatureGoalsPer60              Name = "goals_per_60"
	FeatureShotsPer60              Name = "shots_per_60"
	FeatureTOIPerGame              Name = "toi_per_game"
	FeaturePowerPlayShare          Name = "power_play_share"
	FeatureShortHandedShare        Name = "short_handed_share"
	FeatureShotAttemptsPer60       Name = "shot_attempts_per_60"
	FeatureTopSpeedPercentile      Name = "top_speed_percentile"
	FeatureTopShotSpeedPercentile  Name = "top_shot_speed_percentile"
	FeatureOffensiveZonePercentile Name = "offensive_zone_percentile"
	FeatureSavePercentage          Name = "save_percentage"
	FeatureGoalsAgainstAverage     Name = "goals_against_average"
	FeatureStartShare              Name = "start_share"
	FeatureShotsAgainstPer60       Name = "shots_against_per_60"
	FeatureGoalDiffPer60Percentile Name = "goal_diff_per_60_percentile"
	FeatureGamesAbove900Percentile Name = "games_above_900_percentile"
)

type Status string

const (
	StatusAvailable          Status = "available"
	StatusMissing            Status = "missing"
	StatusInsufficientSample Status = "insufficient_sample"
	StatusInsufficientCohort Status = "insufficient_cohort"
)

type Source string

const (
	SourceProfile    Source = "profile"
	SourceProduction Source = "production"
	SourceUsage      Source = "usage"
	SourceEdge       Source = "edge"
)

type Player struct {
	ID        int64
	BirthDate time.Time
	Position  string
}

type SkaterEdge struct {
	PlayerID                int64
	ImportedAt              time.Time
	RegularSeasonComplete   bool
	TopSpeedPercentile      *float64
	TopShotSpeedPercentile  *float64
	OffensiveZonePercentile *float64
}

type GoalieEdge struct {
	PlayerID                int64
	ImportedAt              time.Time
	RegularSeasonComplete   bool
	GoalDiffPer60Percentile *float64
	GamesAbove900Percentile *float64
}

type Season struct {
	ID         int
	Cutoff     time.Time
	Players    []Player
	Production playerfeature.Features
	Usage      usagefeature.Features
	SkaterEdge []SkaterEdge
	GoalieEdge []GoalieEdge
}

type Input struct {
	AsOf    time.Time
	Seasons []Season
}

type Feature struct {
	Name         Name
	Source       Source
	Status       Status
	Raw          *float64
	Normalized   *float64
	CohortSize   int
	CoveredGames int
	SampleGames  int
}

type PlayerSeason struct {
	PlayerID      int64
	Season        int
	PositionGroup PositionGroup
	Games         int
	Exposure      int
	Eligible      bool
	Exclusions    []string
	Features      []Feature
}

type Set struct {
	AsOf               time.Time
	CalculationVersion string
	Rows               []PlayerSeason
}
