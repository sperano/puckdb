// Package usagechange detects sustained changes in a player's observed
// usage for the player change radar: per regular-season skater and goalie,
// each usage metric of internal/usagefeature over the recent games is
// compared with a prior baseline of the same season, with minimum samples,
// a standard error from the game-to-game spread, a sustained-games test and
// the evidence games behind each change.
//
// Only observed usage drives a usage signal (ice time by strength, special
// teams shares, goalie starts). Production (shot rates, power-play points,
// shots against) is compared the same way but reported under
// CategoryProduction, so a hot streak never reads as a role change; nothing
// here reads a projection or a predicted role.
//
// Rules, thresholds and their reasons are on wiki
// puckdb/usage-change-detection.md. Pure: internal/usagealert stores and
// serves the changes as the radar's alerts.
package usagechange

import "time"

// DetectionVersion identifies the detection rules and thresholds. Bump it
// whenever the same input and Config would give different comparisons.
const DetectionVersion = "usage-change-v1"

// Role is the kind of player a comparison is about.
type Role string

const (
	RoleSkater Role = "skater"
	RoleGoalie Role = "goalie"
)

// Category separates observed usage from production.
type Category string

const (
	// CategoryUsage: how the club deploys the player (minutes, special
	// teams, starts).
	CategoryUsage Category = "usage"
	// CategoryProduction: what the player did with it (shots, points) or
	// what his team allowed (shots against); outcome variance, not a role.
	CategoryProduction Category = "production"
)

// MetricName names a compared metric.
type MetricName string

const (
	MetricTOIPerGame             MetricName = "toi_per_game"
	MetricEvenTOIPerGame         MetricName = "even_toi_per_game"
	MetricPowerPlayTOIPerGame    MetricName = "power_play_toi_per_game"
	MetricShortHandedTOIPerGame  MetricName = "short_handed_toi_per_game"
	MetricPowerPlayShare         MetricName = "power_play_share"
	MetricShortHandedShare       MetricName = "short_handed_share"
	MetricShotsPer60             MetricName = "shots_per_60"
	MetricShotAttemptsPer60      MetricName = "shot_attempts_per_60"
	MetricPowerPlayPointsPerGame MetricName = "power_play_points_per_game"
	MetricStartShare             MetricName = "start_share"
	MetricShotsAgainstPer60      MetricName = "shots_against_per_60"
)

// Status is the outcome of one comparison.
type Status string

const (
	// StatusChange: the recent value differs from the baseline by at least
	// the metric's minimum effect, beyond the uncertainty, in enough of the
	// recent games.
	StatusChange Status = "change"
	// StatusStable: both windows are readable and no change passes.
	StatusStable Status = "stable"
	// StatusInsufficientSample: a window has fewer games (or covered games)
	// than the minimum sample.
	StatusInsufficientSample Status = "insufficient_sample"
	// StatusMissing: a window's input covers fewer than
	// usagefeature.MinCoverageShare of its games.
	StatusMissing Status = "missing"
	// StatusNotApplicable: a window's denominator is zero (no club power
	// play, no appearance).
	StatusNotApplicable Status = "not_applicable"
)

// Direction is the sign of a change.
type Direction string

const (
	DirectionUp   Direction = "up"
	DirectionDown Direction = "down"
	DirectionNone Direction = "none"
)

// BreakKind is why the recent window starts later than its usual length.
type BreakKind string

const (
	// BreakAbsence: the player missed at least Config.AbsenceGames
	// consecutive games of his club (injury, scratch, suspension; for a
	// goalie, games he was not dressed for).
	BreakAbsence BreakKind = "absence"
	// BreakClubChange: the skater's club changed (trade, waivers).
	BreakClubChange BreakKind = "club_change"
)

// Break is the regime break the recent window starts at: the recent window
// holds only the games after it, the baseline only games before it.
type Break struct {
	Kind BreakKind
	// FirstGameID and FirstGameDate are the first game after the break.
	FirstGameID   int64
	FirstGameDate time.Time
	// MissedGames is the club's games the player missed just before
	// FirstGameDate (his new club's, after a club change).
	MissedGames int
	// FromTeamID and ToTeamID are the clubs on each side (equal for an
	// absence).
	FromTeamID, ToTeamID int64
}

// Window is one side of a comparison.
type Window struct {
	Games         int // games in the window
	CoveredGames  int // games whose input exists
	FirstGameDate time.Time
	LastGameDate  time.Time
	Numerator     float64 // raw units, over covered games
	Denominator   float64
	Value         float64 // metric unit; set once the window is readable
}

// EvidenceGame is one recent game behind a change.
type EvidenceGame struct {
	GameID      int64
	Date        time.Time
	TeamID      int64
	Numerator   float64
	Denominator float64
	Value       float64 // metric unit; zero when Denominator is zero
	// Supports: the game's value is beyond the baseline value in the
	// change's direction.
	Supports bool
}

// Comparison is one metric of one player: recent against baseline.
type Comparison struct {
	PlayerID int64
	Role     Role
	TeamID   int64 // club of the latest game (skater) or current club (goalie)
	Metric   MetricName
	Category Category
	Status   Status
	Baseline Window
	Recent   Window
	// Delta is Recent.Value - Baseline.Value; StdErr its standard error
	// from the game-to-game spread of both windows; Z = Delta / StdErr;
	// CILow and CIHigh the ConfidenceZ interval of Delta. Set when both
	// windows are readable (StatusStable, StatusChange).
	Delta, StdErr, Z, CILow, CIHigh float64
	Direction                       Direction
	// SupportingGames of GamesWithValue recent covered games (those with a
	// non-zero denominator) are beyond the baseline value in Direction.
	SupportingGames, GamesWithValue int
	// Break is the regime break the recent window starts at, if any.
	Break *Break
	// Evidence is the recent window's covered games, in date order; set
	// for StatusChange only.
	Evidence []EvidenceGame
}

// Report is one detection run.
type Report struct {
	Season             int
	Cutoff             time.Time
	CalculationVersion string // usagefeature.CalculationVersion of the input
	DetectionVersion   string
	Config             Config
	// Comparisons by player, role, then metric in skaterMetrics or
	// goalieMetrics order.
	Comparisons []Comparison
}

// Changes returns the comparisons with StatusChange in category c.
func (r Report) Changes(c Category) []Comparison {
	var out []Comparison
	for _, cmp := range r.Comparisons {
		if cmp.Status == StatusChange && cmp.Category == c {
			out = append(out, cmp)
		}
	}
	return out
}
