package usagechange

import (
	"errors"
	"fmt"
	"math"
)

const (
	// DefaultRecentGames is the recent window: a skater's last games
	// played, a goalie's club's last games. On 2024-25 a 15-game window's
	// changes held over the next 10 games far more often than a 10-game
	// window's (wiki page, "Validation").
	DefaultRecentGames = 15
	// DefaultBaselineGames caps the baseline: the games just before the
	// recent window, so an October role does not dilute a December one.
	DefaultBaselineGames = 30
	// DefaultMinRecentGames is the smallest recent sample (covered games)
	// read, so a return of three games stays insufficient.
	DefaultMinRecentGames = 5
	// DefaultMinBaselineGames is the smallest baseline sample read.
	DefaultMinBaselineGames = 10
	// DefaultAbsenceGames consecutive missed club games make an absence
	// break.
	DefaultAbsenceGames = 3
	// DefaultMinZ is the |Delta / StdErr| a change needs (about a 5 %
	// two-sided chance for one stable comparison).
	DefaultMinZ = 2.0
	// DefaultSustainedShare of the recent games with a value must sit
	// beyond the baseline value in the change's direction, so one long
	// overtime or one blowout does not make a change.
	DefaultSustainedShare = 0.7
	// ConfidenceZ gives the 95 % interval of Delta.
	ConfidenceZ = 1.96
)

// Config holds the detection thresholds; DefaultConfig is what the radar
// uses. Minimum effects and resolutions are per metric (skaterMetrics,
// goalieMetrics in metrics.go).
type Config struct {
	RecentGames      int
	BaselineGames    int
	MinRecentGames   int
	MinBaselineGames int
	AbsenceGames     int
	MinZ             float64
	SustainedShare   float64
}

// DefaultConfig returns the default thresholds.
func DefaultConfig() Config {
	return Config{
		RecentGames:      DefaultRecentGames,
		BaselineGames:    DefaultBaselineGames,
		MinRecentGames:   DefaultMinRecentGames,
		MinBaselineGames: DefaultMinBaselineGames,
		AbsenceGames:     DefaultAbsenceGames,
		MinZ:             DefaultMinZ,
		SustainedShare:   DefaultSustainedShare,
	}
}

// Validate refuses a Config whose windows or thresholds cannot work.
func (c Config) Validate() error {
	var errs []error
	if c.MinRecentGames < 2 || c.MinRecentGames > c.RecentGames {
		errs = append(errs, fmt.Errorf("min recent games %d must be in [2, recent games %d]", c.MinRecentGames, c.RecentGames))
	}
	if c.MinBaselineGames < 2 || c.MinBaselineGames > c.BaselineGames {
		errs = append(errs, fmt.Errorf("min baseline games %d must be in [2, baseline games %d]", c.MinBaselineGames, c.BaselineGames))
	}
	if c.AbsenceGames < 1 {
		errs = append(errs, fmt.Errorf("absence games %d must be at least 1", c.AbsenceGames))
	}
	// Negated comparisons, so NaN (false in every comparison) is refused.
	if !(c.MinZ > 0) || math.IsInf(c.MinZ, 1) {
		errs = append(errs, fmt.Errorf("min z %g must be positive and finite", c.MinZ))
	}
	if !(c.SustainedShare > 0 && c.SustainedShare <= 1) {
		errs = append(errs, fmt.Errorf("sustained share %g must be in (0, 1]", c.SustainedShare))
	}
	return errors.Join(errs...)
}
