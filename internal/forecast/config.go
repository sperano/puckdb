package forecast

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
)

// RegulationSeconds is a regulation game's length: a goalie start counts
// this much time on ice (overtime and pulled goalies are not modelled), and
// goals-against average is per this much time on ice.
const RegulationSeconds = 60 * 60

// Defaults of Config, chosen on the 2023-24 season before the 2024-25 and
// 2025-26 holdouts were scored (see wiki puckdb/in-season-forecasts.md).
const (
	// DefaultDraws is the number of Monte Carlo draws, DefaultSeed their seed.
	DefaultDraws = 1000
	DefaultSeed  = 1
	// DefaultRatePriorGames is how many games of the prior rate a projected
	// player's per-game rates start from; DefaultCohortPriorGames the same
	// for a player without a projection, who starts from his cohort.
	DefaultRatePriorGames   = 20
	DefaultCohortPriorGames = 5
	// DefaultAvailabilityPriorGames is the weight, in club games, of the
	// prior share of club games a player plays (a goalie: starts);
	// DefaultAvailabilityHalfLifeGames the recency half-life of the observed
	// club games, so an injury or a call-up shows quickly.
	DefaultAvailabilityPriorGames    = 2
	DefaultAvailabilityHalfLifeGames = 4
	// DefaultShootingPriorShots, DefaultSavePriorShots and
	// DefaultFaceoffPriorDraws are the beta prior strengths of shooting
	// percentage, save percentage and faceoff win rate.
	DefaultShootingPriorShots = 300
	DefaultSavePriorShots     = 1000
	DefaultFaceoffPriorDraws  = 200
	// DefaultPowerPlayPriorPoints is the beta prior strength, in points, of
	// the share of a skater's points scored on the power play.
	DefaultPowerPlayPriorPoints = 50
	// DefaultTeamGameShape is the gamma shape of a club's scoring
	// environment in one game (mean 1), shared by its skaters' shots and
	// assists and the opposing goalie's shots against; DefaultPlayerGameShape
	// that of a player's involvement in one game (ice time and every count).
	DefaultTeamGameShape   = 60
	DefaultPlayerGameShape = 25
	// DefaultPlusMinusEventsPerGame is the even-strength goals a skater is on
	// ice for per game on each side, around which plus-minus varies.
	DefaultPlusMinusEventsPerGame = 0.8
	// DefaultLeagueGoalsPerGame is the goals per game of a club with no
	// forecast skater, against which its opponent's goalie decision is made.
	DefaultLeagueGoalsPerGame = 3.0
	// DefaultSparseGames is the in-season games below which a history is
	// flagged sparse.
	DefaultSparseGames = 10
	// MaxDraws bounds Config.Draws, so a forecast's memory stays bounded.
	MaxDraws = 20_000
)

// Config holds every parameter of a forecast; the same config, input and
// seed always give the same draws. A zero TeamGameShape or PlayerGameShape
// turns that shared factor off (every game at its mean).
type Config struct {
	Draws                     int
	Seed                      uint64
	RatePriorGames            float64
	CohortPriorGames          float64
	AvailabilityPriorGames    float64
	AvailabilityHalfLifeGames float64
	ShootingPriorShots        float64
	SavePriorShots            float64
	FaceoffPriorDraws         float64
	PowerPlayPriorPoints      float64
	TeamGameShape             float64
	PlayerGameShape           float64
	PlusMinusEventsPerGame    float64
	LeagueGoalsPerGame        float64
	SparseGames               int
}

// DefaultConfig returns the default forecast parameters.
func DefaultConfig() Config {
	return Config{
		Draws:                     DefaultDraws,
		Seed:                      DefaultSeed,
		RatePriorGames:            DefaultRatePriorGames,
		CohortPriorGames:          DefaultCohortPriorGames,
		AvailabilityPriorGames:    DefaultAvailabilityPriorGames,
		AvailabilityHalfLifeGames: DefaultAvailabilityHalfLifeGames,
		ShootingPriorShots:        DefaultShootingPriorShots,
		SavePriorShots:            DefaultSavePriorShots,
		FaceoffPriorDraws:         DefaultFaceoffPriorDraws,
		PowerPlayPriorPoints:      DefaultPowerPlayPriorPoints,
		TeamGameShape:             DefaultTeamGameShape,
		PlayerGameShape:           DefaultPlayerGameShape,
		PlusMinusEventsPerGame:    DefaultPlusMinusEventsPerGame,
		LeagueGoalsPerGame:        DefaultLeagueGoalsPerGame,
		SparseGames:               DefaultSparseGames,
	}
}

// Validate refuses a config whose values are not finite or out of range.
func (c Config) Validate() error {
	if c.Draws <= 0 || c.Draws > MaxDraws {
		return fmt.Errorf("draws must be in [1, %d], got %d", MaxDraws, c.Draws)
	}
	if c.SparseGames < 0 {
		return errors.New("sparse games must not be negative")
	}
	positive := map[string]float64{
		"rate prior games": c.RatePriorGames, "cohort prior games": c.CohortPriorGames,
		"availability prior games": c.AvailabilityPriorGames,
		"availability half-life":   c.AvailabilityHalfLifeGames,
		"shooting prior shots":     c.ShootingPriorShots, "save prior shots": c.SavePriorShots,
		"faceoff prior draws": c.FaceoffPriorDraws, "power-play prior points": c.PowerPlayPriorPoints,
		"league goals per game": c.LeagueGoalsPerGame,
	}
	nonNegative := map[string]float64{
		"team game shape": c.TeamGameShape, "player game shape": c.PlayerGameShape,
		"plus-minus events per game": c.PlusMinusEventsPerGame,
	}
	for _, name := range slices.Sorted(maps.Keys(positive)) {
		if v := positive[name]; !finite(v) || v <= 0 {
			return fmt.Errorf("%s must be positive and finite, got %v", name, v)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(nonNegative)) {
		if v := nonNegative[name]; !finite(v) || v < 0 {
			return fmt.Errorf("%s must be non-negative and finite, got %v", name, v)
		}
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
