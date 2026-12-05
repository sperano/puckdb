// Package usagefeature extracts league-independent usage features for the
// player change radar: per regular-season skater, time on ice by strength,
// power-play and short-handed shares of the club's time, shot and shot
// attempt rates, power-play points and even-strength linemates; per goalie,
// starts against the club's games and shots against per 60. Each comes per
// window (season, last 5/10/20 games, as in playerfeature) with its
// numerator, denominator and the games of the window whose input exists,
// and a Status that keeps a missing input (no shift chart, no play by play,
// no game log) from reading as zero.
//
// ExtractSeries gives the same inputs game by game, for change detection
// (internal/usagechange).
//
// Inputs and coverage requirements are on wiki
// puckdb/usage-feature-inputs.md. Nothing here is stored: the radar's
// alerts (internal/usagealert) store what detection makes of these.
package usagefeature

import (
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
)

// CalculationVersion identifies the extraction. Bump it whenever the same
// input would give different features.
const CalculationVersion = "usage-features-v2"

const (
	// MinCoverageShare is the share of a window's games whose input must
	// exist for a metric to be computed (over those games, StatusPartial);
	// below it the metric is StatusMissing.
	MinCoverageShare = 0.8
	// TopLinemates is how many even-strength linemates a window lists.
	TopLinemates   = 3
	secondsPerHour = 3600
)

// Status says whether a metric's value can be read.
type Status string

const (
	// StatusOK: the input exists for every game of the window.
	StatusOK Status = "ok"
	// StatusPartial: the input exists for at least MinCoverageShare of the
	// window's games; the value is over those games only.
	StatusPartial Status = "partial"
	// StatusMissing: too few games have the input; the value is unset.
	StatusMissing Status = "missing"
	// StatusNotApplicable: the input exists but the denominator is zero
	// (the club had no power play, the goalie made no appearance).
	StatusNotApplicable Status = "not_applicable"
)

// Readable reports whether the metric carries a value.
func (s Status) Readable() bool {
	return s == StatusOK || s == StatusPartial
}

// LogCoverage says whether a game's player game logs were imported: only
// they fill game_skater_stats.power_play_points, game_winning_goals and
// ot_goals, which otherwise read 0.
type LogCoverage string

const (
	// LogsImported: the game has its game-winning goal, so its logs were
	// imported.
	LogsImported LogCoverage = "imported"
	// LogsMissing: a game decided before the shootout without a
	// game-winning goal, or with fewer power-play points than power-play
	// goals.
	LogsMissing LogCoverage = "missing"
	// LogsUnverifiable: a shootout game with no contradiction; shootout
	// games have no game-winning goal, so nothing tells.
	LogsUnverifiable LogCoverage = "unverifiable"
)

// Game is one regular-season game dated on or before the cutoff, with the
// inputs it has.
type Game struct {
	playerfeature.Game
	ShiftChart bool // regular shifts imported
	PlayByPlay bool // play by play imported
	Logs       LogCoverage
}

// SkaterGame is a skater's box-score row, with the inputs other sources
// give for the same game.
type SkaterGame struct {
	GameID, PlayerID, TeamID int64
	TOISeconds               int
	ShotsOnGoal              int
	PowerPlayPoints          int
}

// StrengthTOI is time on ice by strength, in seconds.
type StrengthTOI struct {
	Even, PowerPlay, ShortHanded int
}

// SkaterStrength is a skater's time on ice by strength in one game, from
// the shift chart.
type SkaterStrength struct {
	GameID, PlayerID, TeamID int64
	StrengthTOI
}

// ClubStrength is a club's time in each strength in one game.
type ClubStrength struct {
	GameID, TeamID int64
	StrengthTOI
}

// Pair is the even-strength time a skater shared with a teammate in one
// game (one row per direction).
type Pair struct {
	GameID, PlayerID, TeammateID int64
	SharedSeconds                int
}

// ShotAttempts is a skater's individual shot attempts in one game, from the
// play by play.
type ShotAttempts struct {
	GameID, PlayerID int64
	Attempts         int
}

// GoalieGame is a goalie's box-score row. Starter is nil when the box score
// does not say.
type GoalieGame struct {
	GameID, PlayerID, TeamID int64
	Starter                  *bool
	TOISeconds               int
	ShotsAgainst             int
}

// Input is everything one season's usage features are extracted from.
type Input struct {
	Season         int
	Cutoff         time.Time
	Games          []Game
	Skaters        []SkaterGame
	SkaterStrength []SkaterStrength
	ClubStrength   []ClubStrength
	Pairs          []Pair
	ShotAttempts   []ShotAttempts
	Goalies        []GoalieGame
	// InputRevision is the season's input revision (shared with
	// playerfeature, bumped by every import that may change the rows),
	// read in the same snapshot as the rows, so a snapshot built from them
	// can tell when it turns stale.
	InputRevision int64
}

// Metric is one rate or share over a window, computed over the
// CoveredGames of the window's Games whose input exists. Numerator and
// Denominator are in raw units (seconds, games, shots); Value is their
// ratio in the unit the field names (minutes per game, per 60 minutes, a
// share in [0, 1]) and is set only when Status.Readable().
type Metric struct {
	Status       Status
	Value        float64
	Numerator    float64
	Denominator  float64
	CoveredGames int
	Games        int
}

// Linemate is a teammate's even-strength time shared with the skater over a
// window's covered games; Share is of the skater's own even-strength time.
type Linemate struct {
	TeammateID    int64
	SharedSeconds int
	GamesTogether int
	Share         float64
}

// Linemates is a window's TopLinemates, by shared time then teammate ID;
// empty unless Status.Readable().
type Linemates struct {
	Status       Status
	CoveredGames int
	Games        int
	Top          []Linemate
}

// SkaterUsage is one skater's usage over one window of games played.
type SkaterUsage struct {
	PlayerID int64
	playerfeature.Span
	TOIPerGame             Metric // minutes per game, box score
	EvenTOIPerGame         Metric // minutes, shift chart
	PowerPlayTOIPerGame    Metric // minutes, shift chart
	ShortHandedTOIPerGame  Metric // minutes, shift chart
	PowerPlayShare         Metric // of the club's power-play time, shift chart
	ShortHandedShare       Metric // of the club's short-handed time, shift chart
	ShotsPer60             Metric // box score
	ShotAttemptsPer60      Metric // play by play
	PowerPlayPointsPerGame Metric // game logs
	Linemates              Linemates
}

// GoalieUsage is one goalie's workload over one window of his current
// club's games (the club of his latest appearance): games he did not play
// count, so StartShare reads a lost crease.
type GoalieUsage struct {
	PlayerID          int64
	Window            playerfeature.Window
	TeamID            int64
	ClubGames         int
	FirstGameDate     time.Time
	LastGameDate      time.Time
	Appearances       int
	Starts            int
	StartShare        Metric // starts over club games whose starter is known
	ShotsAgainstPer60 Metric // over his appearances
}

// Features is one extraction.
type Features struct {
	Season             int
	Cutoff             time.Time
	CalculationVersion string
	Skaters            []SkaterUsage // by player, then window order
	Goalies            []GoalieUsage // by player, then window order
}
