package projection

import (
	"fmt"
	"math"
)

// Model versions, each building on the previous one: nhl-baseline-v1 is the
// original baseline, v2 adds faceoffs, v3 the linemate correction, v4 the
// aging curve and v5 the team-environment adjustment; v6 and v7 are described
// below, as is v8. A stored snapshot keeps the version that produced it, and Validate
// refuses an unknown version and settings a version does not support;
// modelVersions (versions.go) lists which capabilities each version has.
const (
	LegacyModelVersion          = "nhl-baseline-v1"
	FaceoffModelVersion         = "nhl-baseline-v2"
	LinemateModelVersion        = "nhl-baseline-v3"
	AgingModelVersion           = "nhl-baseline-v4"
	TeamEnvironmentModelVersion = "nhl-baseline-v5"
	// GoalieAppearancesModelVersion (nhl-baseline-v6) builds on
	// nhl-baseline-v5 and counts a goalie's games as the games he played in
	// (positive time on ice) rather than every boxscore he was dressed in;
	// see goalie.go.
	GoalieAppearancesModelVersion = "nhl-baseline-v6"
	// GoalieShareModelVersion (nhl-baseline-v7) builds on nhl-baseline-v6
	// and blends a goalie's share of his club's recent starts, playoffs
	// included, into his projected starts; see goalie_share.go.
	GoalieShareModelVersion = "nhl-baseline-v7"
	// SeasonLengthModelVersion (nhl-baseline-v8) builds on nhl-baseline-v7
	// and follows the target season's length: MaxGames becomes the target
	// season's scheduled regular-season games per club (Input.SeasonLengths),
	// and each history season's games played and starts count as a share of
	// that season's length; see season_length.go.
	SeasonLengthModelVersion = "nhl-baseline-v8"
	// CurrentModelVersion is the version DefaultConfig produces. Bumping it
	// means appending a version to modelVersions; it never changes what an
	// earlier version supports.
	CurrentModelVersion = SeasonLengthModelVersion
)

// AgingCurveVersion, AgingTrainingFloorSeason and AgingAgeReference identify
// how an AgingCurve was fitted: the delta method over consecutive seasons
// from 2005-06 on, with a player's age taken on January 1 of the season's
// ending year. Validate refuses a curve that names other values.
const (
	AgingCurveVersion        = "delta-v1"
	AgingTrainingFloorSeason = 20052006
	AgingAgeReference        = "jan-1-season-ending-year"
)

// Defaults of the model parameters DefaultConfig sets: the seasons of history
// read and the weight decay per season of age, the skater (TOI seconds) and
// goalie (shots against) priors regressing rates toward peers, the linemate
// regression strength, the TOI a goalie needs for a shutout to count, the
// games cap (the season length; nhl-baseline-v8 replaces it with the target
// season's when the input knows it), the interval z-score with the uncertainty bounds it is clamped
// to, and the games below which a history is insufficient; the
// team-environment and goalie start-share defaults are described below.
const (
	DefaultLookbackSeasons            = 3
	DefaultSeasonDecay                = 0.40
	DefaultSkaterPriorTOISeconds      = 9_000
	DefaultLinemateRegressionStrength = 0.25
	DefaultGoaliePriorShots           = 500
	DefaultGoalieShutoutMinTOI        = 59 * 60
	DefaultMaxGames                   = 82
	DefaultIntervalZ                  = 1.28
	DefaultMinimumUncertainty         = 0.10
	DefaultMaximumUncertainty         = 1.00
	DefaultMinimumHistoryGames        = 10

	// DefaultTeamEnvironmentPriorGames regresses a club's scoring, shot and
	// power-play-opportunity rates toward the league average by this many
	// weighted games of league-average play (four seasons; see teamenv.go).
	// The 2024-25 and 2025-26 mover backtests
	// (https://wiki.spe.quebec/en/puckdb/projections) found no reliable gain
	// from lighter regression, so the adjustment is kept small.
	DefaultTeamEnvironmentPriorGames = 4 * DefaultMaxGames
	// DefaultTeamEnvironmentMaxChange caps how far a team change can move a
	// skater's team-dependent rates, as a fraction in either direction.
	DefaultTeamEnvironmentMaxChange = 0.05

	// The goalie start-share defaults are provisional: they were chosen
	// conservatively before the v6-vs-v7 backtest
	// (https://wiki.spe.quebec/en/puckdb/projections) has run against
	// production data. DefaultGoalieShareWindowGames is how many
	// of a club's most recent started games the share reads,
	// DefaultGoalieShareHalfLifeGames the recency half-life in games,
	// DefaultGoaliePlayoffWeight the weight of a playoff start relative to a
	// regular-season one, and DefaultGoalieShareBlend the weight of the
	// recent share against the season-average starts rate.
	DefaultGoalieShareWindowGames   = 60
	DefaultGoalieShareHalfLifeGames = 20
	DefaultGoaliePlayoffWeight      = 1
	DefaultGoalieShareBlend         = 0.5
)

// Config contains every parameter that can affect a baseline snapshot.
// Persisting it with the snapshot makes model output reproducible.
type Config struct {
	ModelVersion               string
	LookbackSeasons            int
	SeasonDecay                float64
	SkaterPriorTOISeconds      float64
	LinemateRegressionStrength float64
	GoaliePriorShots           float64
	GoalieShutoutMinTOI        int
	MaxGames                   float64
	IntervalZ                  float64
	MinimumUncertainty         float64
	MaximumUncertainty         float64
	MinimumHistoryGames        int
	AgingCurve                 *AgingCurve `json:",omitempty"`
	// TeamEnvironmentPriorGames and TeamEnvironmentMaxChange configure the
	// team-environment adjustment of skaters whose target-season club
	// differs from the clubs behind their history (see teamenv.go). Only
	// nhl-baseline-v5 and later support it, and a zero TeamEnvironmentMaxChange
	// disables it; omitempty keeps the config hash of earlier versions'
	// stored snapshots unchanged.
	TeamEnvironmentPriorGames float64 `json:",omitempty"`
	TeamEnvironmentMaxChange  float64 `json:",omitempty"`
	// GoalieShareWindowGames, GoalieShareHalfLifeGames, GoaliePlayoffWeight
	// and GoalieShareBlend configure the goalie start share (see
	// goalie_share.go). Only nhl-baseline-v7 and later support it, and a
	// zero GoalieShareBlend disables it; omitempty keeps the config hash of
	// earlier versions' stored snapshots unchanged.
	GoalieShareWindowGames   int     `json:",omitempty"`
	GoalieShareHalfLifeGames float64 `json:",omitempty"`
	GoaliePlayoffWeight      float64 `json:",omitempty"`
	GoalieShareBlend         float64 `json:",omitempty"`
}

// DefaultConfig returns the current model version with its default
// parameters.
func DefaultConfig() Config {
	return Config{
		ModelVersion:               CurrentModelVersion,
		LookbackSeasons:            DefaultLookbackSeasons,
		SeasonDecay:                DefaultSeasonDecay,
		SkaterPriorTOISeconds:      DefaultSkaterPriorTOISeconds,
		LinemateRegressionStrength: DefaultLinemateRegressionStrength,
		GoaliePriorShots:           DefaultGoaliePriorShots,
		GoalieShutoutMinTOI:        DefaultGoalieShutoutMinTOI,
		MaxGames:                   DefaultMaxGames,
		IntervalZ:                  DefaultIntervalZ,
		MinimumUncertainty:         DefaultMinimumUncertainty,
		MaximumUncertainty:         DefaultMaximumUncertainty,
		MinimumHistoryGames:        DefaultMinimumHistoryGames,

		TeamEnvironmentPriorGames: DefaultTeamEnvironmentPriorGames,
		TeamEnvironmentMaxChange:  DefaultTeamEnvironmentMaxChange,

		GoalieShareWindowGames:   DefaultGoalieShareWindowGames,
		GoalieShareHalfLifeGames: DefaultGoalieShareHalfLifeGames,
		GoaliePlayoffWeight:      DefaultGoaliePlayoffWeight,
		GoalieShareBlend:         DefaultGoalieShareBlend,
	}
}

// SeasonGames is the club games a snapshot's season totals spread over:
// MaxGames, which caps projected games played. Before nhl-baseline-v8,
// expected games come from the history seasons' games played, so the totals
// are a line over a season of that length whatever the target season's
// schedule; from v8, Generate sets MaxGames to the target season's scheduled
// games per club when the input knows them and scales the history to it. A
// consumer turning a total into a per-game line or a share of the season
// divides by it.
func (c Config) SeasonGames() float64 {
	return c.MaxGames
}

// HistoryFloorSeason returns the oldest NHL season ID (inclusive) whose
// games count toward a player's history when projecting targetSeason: the
// model looks back LookbackSeasons seasons from the one immediately before
// targetSeason and never reads targetSeason itself (see seasonAge in
// model.go, and historyFloorSeason, which this delegates to so the two
// cannot drift). Exported so a caller that builds a candidate pool for
// projection — such as draft.LoadStandInPool — can tell ahead of time
// whether a player will have any history, without duplicating the model's
// window logic.
func (c Config) HistoryFloorSeason(targetSeason int) int {
	return historyFloorSeason(targetSeason, c.LookbackSeasons)
}

// Validate refuses a config with a missing or unknown model version, non-finite or
// out-of-range parameters, or settings its model version does not support.
func (c Config) Validate() error {
	switch {
	case c.ModelVersion == "":
		return fmt.Errorf("model version is required")
	case !knownModelVersion(c.ModelVersion):
		return fmt.Errorf("unknown model version %q", c.ModelVersion)
	case c.LookbackSeasons <= 0:
		return fmt.Errorf("lookback seasons must be positive")
	case !finite(c.SeasonDecay) || !finite(c.SkaterPriorTOISeconds) ||
		!finite(c.LinemateRegressionStrength) ||
		!finite(c.GoaliePriorShots) || !finite(c.MaxGames) ||
		!finite(c.IntervalZ) || !finite(c.MinimumUncertainty) ||
		!finite(c.MaximumUncertainty) || !finite(c.TeamEnvironmentPriorGames) ||
		!finite(c.TeamEnvironmentMaxChange) || !finite(c.GoalieShareHalfLifeGames) ||
		!finite(c.GoaliePlayoffWeight) || !finite(c.GoalieShareBlend):
		return fmt.Errorf("projection config values must be finite")
	case c.SeasonDecay <= 0 || c.SeasonDecay > 1:
		return fmt.Errorf("season decay must be in (0, 1]")
	case c.SkaterPriorTOISeconds < 0:
		return fmt.Errorf("skater prior TOI must not be negative")
	case c.LinemateRegressionStrength < 0 || c.LinemateRegressionStrength > 1:
		return fmt.Errorf("linemate regression strength must be in [0, 1]")
	case !supportsLinemateContext(c.ModelVersion) && c.LinemateRegressionStrength != 0:
		return fmt.Errorf("model %q does not support linemate regression", c.ModelVersion)
	case !supportsAgingCurve(c.ModelVersion) && c.AgingCurve != nil:
		return fmt.Errorf("model %q does not support aging curves", c.ModelVersion)
	case c.GoaliePriorShots < 0:
		return fmt.Errorf("goalie prior shots must not be negative")
	case c.GoalieShutoutMinTOI <= 0:
		return fmt.Errorf("goalie shutout minimum TOI must be positive")
	case c.MaxGames <= 0:
		return fmt.Errorf("max games must be positive")
	case c.IntervalZ <= 0:
		return fmt.Errorf("interval z-score must be positive")
	case c.MinimumUncertainty < 0:
		return fmt.Errorf("minimum uncertainty must not be negative")
	case c.MaximumUncertainty < c.MinimumUncertainty:
		return fmt.Errorf("maximum uncertainty must be at least the minimum")
	case c.MinimumHistoryGames < 0:
		return fmt.Errorf("minimum history games must not be negative")
	case c.TeamEnvironmentPriorGames < 0:
		return fmt.Errorf("team environment prior games must not be negative")
	case c.TeamEnvironmentMaxChange < 0 || c.TeamEnvironmentMaxChange >= 1:
		return fmt.Errorf("team environment max change must be in [0, 1)")
	case !supportsTeamEnvironment(c.ModelVersion) &&
		(c.TeamEnvironmentPriorGames != 0 || c.TeamEnvironmentMaxChange != 0):
		return fmt.Errorf("model %q does not support the team-environment adjustment", c.ModelVersion)
	}
	if err := c.validateGoalieShare(); err != nil {
		return err
	}
	if c.AgingCurve != nil {
		return validateAgingCurve(c.AgingCurve)
	}
	return nil
}

func (c Config) validateGoalieShare() error {
	switch {
	case !supportsGoalieStartShare(c.ModelVersion) &&
		(c.GoalieShareWindowGames != 0 || c.GoalieShareHalfLifeGames != 0 ||
			c.GoaliePlayoffWeight != 0 || c.GoalieShareBlend != 0):
		return fmt.Errorf("model %q does not support the goalie start share", c.ModelVersion)
	case c.GoalieShareBlend < 0 || c.GoalieShareBlend > 1:
		return fmt.Errorf("goalie share blend must be in [0, 1]")
	case c.GoaliePlayoffWeight < 0:
		return fmt.Errorf("goalie playoff weight must not be negative")
	case c.GoalieShareBlend > 0 && c.GoalieShareWindowGames <= 0:
		return fmt.Errorf("goalie share window must be positive")
	case c.GoalieShareBlend > 0 && c.GoalieShareHalfLifeGames <= 0:
		return fmt.Errorf("goalie share half-life must be positive")
	}
	return nil
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
