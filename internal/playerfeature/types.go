// Package playerfeature builds league-independent player feature snapshots:
// for every regular-season skater and goalie of one NHL season, totals over
// the season and over the last 5, 10 and 20 games played, up to a cutoff
// date, from the imported box scores (game_skater_stats, game_goalie_stats).
// A snapshot records its cutoff, the coverage of the games it read, the
// calculation version and the hash of its input rows, so the same inputs
// always give the same snapshot and a corrected input gives a new one.
//
// Nothing here knows a fantasy league: no league key, scoring category,
// roster or weight. League-specific (personalized) calculations read these
// snapshots and live in their own packages (TestPackageImportsNoLeagueCode).
// See wiki puckdb/player-feature-snapshots.md.
package playerfeature

import "time"

// CalculationVersion identifies the computation behind a snapshot. Bump it
// whenever the same input rows would give different stored values or a
// different input hash.
const CalculationVersion = "player-features-v1"

// ShutoutMinTOISeconds is the time a starter must play without a goal
// against for a shutout, the projection model's default
// (projection.DefaultGoalieShutoutMinTOI).
const ShutoutMinTOISeconds = 59 * 60

// Window is one span of a player's games.
type Window string

const (
	WindowSeason Window = "season"
	WindowLast5  Window = "last5"
	WindowLast10 Window = "last10"
	WindowLast20 Window = "last20"
)

// windows lists every window a snapshot stores for each player, in order.
var windows = [...]Window{WindowSeason, WindowLast5, WindowLast10, WindowLast20}

// Windows returns every window a snapshot stores for each player, in order.
func Windows() []Window {
	return windows[:]
}

// Games is how many of the player's latest games the window covers; zero
// for the whole season.
func (w Window) Games() int {
	switch w {
	case WindowLast5:
		return 5
	case WindowLast10:
		return 10
	case WindowLast20:
		return 20
	default:
		return 0
	}
}

// GameState is the part of a game's state the features read.
type GameState string

const (
	// GameFinal is a game whose box score is final (NHL OFF or FINAL).
	GameFinal GameState = "final"
	// GameUnfinished is a game not played or not over yet.
	GameUnfinished GameState = "unfinished"
	// GameCalledOff is a postponed or cancelled game: it is not expected
	// to have a box score on its date.
	GameCalledOff GameState = "called_off"
)

// Game is one regular-season game dated on or before the cutoff.
type Game struct {
	ID         int64
	Date       time.Time
	State      GameState
	HomeTeamID int64
	AwayTeamID int64
}

// SkaterGame is one skater's box-score row.
type SkaterGame struct {
	GameID, PlayerID, TeamID int64
	TOISeconds               int
	Goals, Assists, Points   int
	PlusMinus, ShotsOnGoal   int
	PowerPlayGoals           int
	PowerPlayPoints          int
	Hits, BlockedShots       int
	PenaltyMinutes           int
}

// GoalieDecision is a goalie's decision in one game; empty for none.
type GoalieDecision string

const (
	DecisionWin          GoalieDecision = "W"
	DecisionLoss         GoalieDecision = "L"
	DecisionTie          GoalieDecision = "T"
	DecisionOvertimeLoss GoalieDecision = "OTL"
	DecisionNone         GoalieDecision = ""
)

// GoalieGame is one goalie's box-score row. A row with no time on ice (the
// dressed backup) is not an appearance.
type GoalieGame struct {
	GameID, PlayerID, TeamID int64
	Starter                  bool
	Decision                 GoalieDecision
	TOISeconds               int
	ShotsAgainst, Saves      int
	GoalsAgainst             int
}

// Input is every row one snapshot is computed from.
type Input struct {
	Season  int // full season ID, e.g. 20242025
	Cutoff  time.Time
	Games   []Game
	Skaters []SkaterGame
	Goalies []GoalieGame
	// Revision is the season's input revision read with the rows (see
	// PGStore.MarkInputsChanged); not part of the input identity: a bump
	// with unchanged rows gives the same hash, and the reused snapshot is
	// fresh again.
	Revision int64
}

// Coverage describes the regular-season games dated on or before the
// cutoff: final games by the state of their box score, and the games not
// final yet. Players of a partial or missing game lose that game silently,
// so a reader states the coverage with the features.
type Coverage struct {
	FinalGames      int
	CompleteGames   int // both clubs have skater and goalie rows
	PartialGames    int // some rows, not all of the above
	MissingGames    int // no box-score row
	UnfinishedGames int
	// LatestGameDate is the date of the latest final game; zero when none.
	LatestGameDate time.Time
}

// Complete reports whether every final game has a complete box score.
func (c Coverage) Complete() bool {
	return c.FinalGames == c.CompleteGames
}

// Span is the games a window line covers.
type Span struct {
	Window        Window
	TeamID        int64 // club of the latest game in the window
	GamesPlayed   int
	FirstGameDate time.Time
	LastGameDate  time.Time
}

// SkaterLine is one skater's totals over one window.
type SkaterLine struct {
	PlayerID int64
	Span
	TOISeconds             int
	Goals, Assists, Points int
	PlusMinus, ShotsOnGoal int
	PowerPlayGoals         int
	PowerPlayPoints        int
	Hits, BlockedShots     int
	PenaltyMinutes         int
}

// GoalieLine is one goalie's totals over one window of appearances.
type GoalieLine struct {
	PlayerID int64
	Span
	GamesStarted        int
	TOISeconds          int
	ShotsAgainst, Saves int
	GoalsAgainst        int
	Wins, Losses        int
	OvertimeLosses      int
	Shutouts            int
}

// Features is one computed snapshot, before it is stored.
type Features struct {
	Season             int
	Cutoff             time.Time
	CalculationVersion string
	InputHash          string
	// InputRevision is Input.Revision: the season's input revision the
	// build read (a stored snapshot: the greatest any build of it read).
	InputRevision int64
	Coverage      Coverage
	Skaters       []SkaterLine // by player, then window order
	Goalies       []GoalieLine // by player, then window order
}
