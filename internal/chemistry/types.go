// Package chemistry describes teammate together/apart results from normalized
// game timelines. The splits are descriptive associations, not causal effects.
package chemistry

import "time"

const (
	CalculationVersion = "teammate-chemistry-v1"
	DefaultLimit       = 15
	MaxLimit           = 30
	LowSampleSeconds   = 5 * 60
)

type Request struct {
	PlayerID int64
	Season   int
	AsOf     time.Time
	Limit    int
}

type Split struct {
	TOISeconds               int
	RateSeconds              int
	GoalsFor                 int
	GoalsAgainst             int
	ShotAttemptsFor          int
	ShotAttemptsAgainst      int
	GoalsForPer60            *float64
	GoalsAgainstPer60        *float64
	ShotAttemptsForPer60     *float64
	ShotAttemptsAgainstPer60 *float64
}

type Edge struct {
	TeammateID            int64
	GamesTogether         int
	Together              Split
	PlayerApart           Split
	TeammateApart         Split
	SharedTOIShare        float64
	HomeTOIShare          float64
	OffensiveStarts       int
	DefensiveStarts       int
	NeutralStarts         int
	TopOpponentID         int64
	TopOpponentSeconds    int
	NetGoalRateDifference *float64
	NetGoalRateLow95      *float64
	NetGoalRateHigh95     *float64
	Sample                string
}

type Coverage struct {
	EligibleGames     int
	TimelineGames     int
	ShiftCoveredGames int
	EventCoveredGames int
	ShiftGapGames     int
	EventGapGames     int
	Partial           bool
}

type Result struct {
	PlayerID           int64
	Season             int
	AsOf               time.Time
	CalculationVersion string
	Strength           string
	Coverage           Coverage
	Edges              []Edge
	Uncertainty        string
	Interpretation     string
}
