// Package xgfeature builds auditable shot-attempt features without model fitting.
package xgfeature

// Version identifies the canonical feature definition and hash shape.
const Version = "xgfeature-v1"

// Input contains a game's header and its complete play-by-play, including events
// that are not shot candidates. The last row for an event ID is its correction.
type Input struct {
	Game   Game
	Events []RawEvent
}

type Game struct {
	ID         int64  `json:"id"`
	Season     int32  `json:"season"`
	Date       string `json:"date"`
	GameType   string `json:"gameType"`
	HomeTeamID int64  `json:"homeTeamId"`
	AwayTeamID int64  `json:"awayTeamId"`
}

// RawEvent preserves nullable source fields; nil is different from zero.
type RawEvent struct {
	EventID               int64
	Period                int32
	PeriodType            string
	Clock                 string
	SortOrder             int32
	Type                  string
	OwnerTeamID           *int64
	X, Y                  *int32
	HomeTeamDefendingSide string
	Situation             *int32
	ShootingPlayerID      *int64
	ScoringPlayerID       *int64
	GoalieInNetID         *int64
	ShotType              string
}

type Exclusion string

const (
	ExcludeShootout          Exclusion = "shootout"
	ExcludeMissingClock      Exclusion = "missing_clock"
	ExcludeInvalidClock      Exclusion = "invalid_clock"
	ExcludeInvalidPeriod     Exclusion = "invalid_period"
	ExcludeMissingOwner      Exclusion = "missing_owner"
	ExcludeInvalidOwner      Exclusion = "invalid_owner"
	ExcludeMissingCoordinate Exclusion = "missing_coordinates"
	ExcludeInvalidCoordinate Exclusion = "invalid_coordinates"
	ExcludeMissingDirection  Exclusion = "missing_direction"
	ExcludeInvalidDirection  Exclusion = "invalid_direction"
	ExcludeMissingSituation  Exclusion = "missing_situation"
	ExcludeInvalidSituation  Exclusion = "invalid_situation"
	ExcludeMissingShooter    Exclusion = "missing_shooter"
	ExcludeInvalidShooter    Exclusion = "invalid_shooter"
)

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Strength string

const (
	StrengthEven          Strength = "even_strength"
	StrengthPowerPlay     Strength = "power_play"
	StrengthShortHanded   Strength = "short_handed"
	StrengthEmptyNet      Strength = "empty_net"
	StrengthExtraAttacker Strength = "extra_attacker"
)

// Situation is relative to the shooting team. EmptyNet means the opposing
// goalie is absent; ShootingGoaliePresent also records an extra attacker.
type Situation struct {
	Code                  int32    `json:"code"`
	ShootingSkaters       int32    `json:"shootingSkaters"`
	DefendingSkaters      int32    `json:"defendingSkaters"`
	ShootingGoaliePresent bool     `json:"shootingGoaliePresent"`
	EmptyNet              bool     `json:"emptyNet"`
	Strength              Strength `json:"strength"`
}

// Prior names only the immediately preceding timed event in this period.
// Distance is absent when either event lacks a valid recorded coordinate or
// the shooter's attack direction is unknown.
type Prior struct {
	EventID  int64    `json:"eventId"`
	Type     string   `json:"type"`
	TeamID   *int64   `json:"teamId"`
	Seconds  int32    `json:"seconds"`
	Location *Point   `json:"location"`
	Distance *float64 `json:"distance"`
}

type Row struct {
	GameID                int64       `json:"gameId"`
	Season                int32       `json:"season"`
	GameDate              string      `json:"gameDate"`
	GameType              string      `json:"gameType"`
	EventID               int64       `json:"eventId"`
	Period                int32       `json:"period"`
	PeriodType            string      `json:"periodType"`
	Clock                 string      `json:"clock"`
	ElapsedSeconds        *int32      `json:"elapsedSeconds"`
	SortOrder             int32       `json:"sortOrder"`
	Type                  string      `json:"type"`
	IsGoal                bool        `json:"isGoal"`
	TeamID                *int64      `json:"teamId"`
	ShooterID             *int64      `json:"shooterId"`
	GoalieID              *int64      `json:"goalieId"`
	ShotType              string      `json:"shotType"`
	RawX                  *int32      `json:"rawX"`
	RawY                  *int32      `json:"rawY"`
	HomeTeamDefendingSide string      `json:"homeTeamDefendingSide"`
	AttackDirection       *int32      `json:"attackDirection"` // +1 or -1 in raw rink frame
	Location              *Point      `json:"location"`
	Distance              *float64    `json:"distance"`
	Angle                 *float64    `json:"angle"` // absolute degrees, 0..180
	Situation             *Situation  `json:"situation"`
	RawSituation          *int32      `json:"rawSituation"`
	Prior                 *Prior      `json:"prior"`
	Eligible              bool        `json:"eligible"`
	Exclusions            []Exclusion `json:"exclusions"`
}

// Coverage is one season, source owner team and period. TeamID zero denotes a
// missing owner. Invalid foreign owners retain their source ID for auditing.
type Coverage struct {
	Season          int32 `json:"season"`
	TeamID          int64 `json:"teamId"`
	Period          int32 `json:"period"`
	Attempts        int   `json:"attempts"`
	WithCoordinates int   `json:"withCoordinates"`
	WithDirection   int   `json:"withDirection"`
	Eligible        int   `json:"eligible"`
}

type Dataset struct {
	Version           string     `json:"version"`
	SourceHash        string     `json:"sourceHash"`
	SourceMaxGameDate string     `json:"sourceMaxGameDate"`
	Rows              []Row      `json:"rows"`
	Coverage          []Coverage `json:"coverage"`
}
