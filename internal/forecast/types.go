// Package forecast turns a preseason projection snapshot and the season's
// games so far into dated, joint outcome distributions of skaters and
// goalies over a window of upcoming games: seeded Monte Carlo draws in
// which each player's rates carry their parameter uncertainty (gamma-Poisson
// and beta-binomial posteriors of the projection prior and the observed
// games), each upcoming game has a club-level scoring environment shared by
// the club's skaters and the opposing goalie, each goal draws its assists
// among the scorer's dressed teammates, a club's goalies share its starts
// and a goalie's decision weighs his club's simulated goals. Goalie lines keep their numerators and denominators (saves, shots
// against, goals against, time on ice); save percentage and goals-against
// average are ratios of a draw's sums. Evaluate scores the forecasts against
// held-out games beside simple baselines and reports calibration.
package forecast

import (
	"time"

	"github.com/sperano/puckdb/internal/projection"
)

// Game is one regular-season game between two NHL clubs.
type Game struct {
	ID         int64
	Date       time.Time
	HomeTeamID int64
	AwayTeamID int64
}

// SkaterGame is one skater's box-score line of a played game (faceoffs from
// the play by play).
type SkaterGame struct {
	PlayerID        int64
	GameID          int64
	TeamID          int64
	Date            time.Time
	Position        string
	TOISeconds      int
	Goals           int
	Assists         int
	PlusMinus       int
	PenaltyMinutes  int
	PowerPlayPoints int
	ShotsOnGoal     int
	Hits            int
	BlockedShots    int
	FaceoffsWon     int
	FaceoffsLost    int
}

// GoalieGame is one goalie's box-score line of a played game, a dressed
// backup who never entered included (zero time on ice).
type GoalieGame struct {
	PlayerID     int64
	GameID       int64
	TeamID       int64
	Date         time.Time
	Started      bool
	Won          bool
	TOISeconds   int
	ShotsAgainst int
	Saves        int
	GoalsAgainst int
}

// Input is everything Simulate reads. Played, Skaters and Goalies are the
// season's games before Cutoff (a row on or after it is refused, so a
// held-out game can never leak into its own forecast); Schedule the games of
// the window [From, Through], both dates inclusive and From not before
// Cutoff. Prior is the preseason projection the posteriors start from; a
// player it lacks starts from his position cohort.
type Input struct {
	Season   int
	Cutoff   time.Time
	From     time.Time
	Through  time.Time
	Prior    projection.Snapshot
	Played   []Game
	Schedule []Game
	Skaters  []SkaterGame
	Goalies  []GoalieGame
}

// PriorSource says where a player's prior rates come from.
type PriorSource string

// Prior sources: the projection snapshot's line, or the position cohort's
// median line for a player the snapshot lacks (a rookie, a call-up).
const (
	PriorProjection PriorSource = "projection"
	PriorCohort     PriorSource = "cohort"
)

// Distribution summarizes one statistic's draws: mean, standard deviation
// and the 10th, 50th and 90th percentiles.
type Distribution struct {
	Mean float64
	SD   float64
	P10  float64
	P50  float64
	P90  float64
}

// DateForecast is a player's expected line in one of his club's games of
// the window: the probability he plays it (dresses as a skater, starts as a
// goalie) and the mean of each statistic over the draws.
type DateForecast struct {
	Date     time.Time
	GameID   int64
	PlayProb float64
	Means    map[projection.Stat]float64
}

// PlayerForecast is one player's forecast over the window. InSeasonGames
// counts his games before the cutoff, Sparse marks fewer than
// Config.SparseGames of them, ClubGames the window games of his club.
// Undefined counts the draws in which a ratio statistic (save percentage,
// goals-against average) has a zero denominator; its distribution is over
// the other draws.
type PlayerForecast struct {
	PlayerID      int64
	Kind          projection.PlayerKind
	Position      string
	TeamID        int64
	Prior         PriorSource
	InSeasonGames int
	Sparse        bool
	ClubGames     int
	Stats         map[projection.Stat]Distribution
	Undefined     map[projection.Stat]int
	Dates         []DateForecast
}

// Coverage counts the players behind a forecast: forecast players by prior
// source, sparse ones, and the players skipped: those no club could be
// assigned to (no game before the cutoff and no projected club) and the
// projection rows carrying no player ID, both in SkippedNoClub.
type Coverage struct {
	Players         int
	ProjectionPrior int
	CohortPrior     int
	Sparse          int
	SkippedNoClub   int
	PlayedGames     int
	ScheduledGames  int
}

// Result is a forecast: the players sorted by ID with their summaries,
// and the joint draws, Lines[i][d] being player i's window totals in draw
// d. Every player's draw d comes from the same simulated games, so sums
// across players of one draw (a fantasy roster's totals) keep the
// dependence between them.
type Result struct {
	Season   int
	Cutoff   time.Time
	From     time.Time
	Through  time.Time
	Config   Config
	Coverage Coverage
	Players  []PlayerForecast
	Lines    [][]Line
}
