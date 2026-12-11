package matchupodds

import (
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/sperano/puckdb/internal/planner"
)

// Bounds of a scenario request.
const (
	// MaxScenarios bounds the scenarios compared in one request: each is
	// one more pass over the shared draws.
	MaxScenarios = 6
	// MaxScenarioMoves bounds a scenario's pickups, benchings and forced
	// starts together.
	MaxScenarioMoves = 6
	// MaxScenarioNameRunes bounds a scenario's name.
	MaxScenarioNameRunes = 80
)

// ErrWeekOver means the matchup has no day left to play, so no move can
// change it.
var ErrWeekOver = errors.New("the matchup week has no day left to play")

// Pickup adds an unrostered player of the league's pool to Teams[0],
// optionally dropping one of its players when the add processes.
type Pickup struct {
	AddYahooPlayerID int
	// DropYahooPlayerID is the player dropped; 0 for none.
	DropYahooPlayerID int
	// From is the first fantasy day the added player can start; zero takes
	// the processing day of a waiver claim made now
	// (planner.Constraints.ClaimProcessDate), the pool not telling free
	// agents from players on waivers.
	From time.Time
}

// LineupChange names one player of Teams[0] and the days a scenario
// benches him or forces him into the lineup.
type LineupChange struct {
	YahooPlayerID int
	// Dates are fantasy days of the rest of the week; empty means every day
	// left.
	Dates []time.Time
}

// Scenario is a set of moves of Teams[0] for the rest of the week, compared
// with the baseline (the latest roster, each day's lineup set by forecast
// value).
type Scenario struct {
	Name    string
	Pickups []Pickup
	// Bench keeps players out of the lineup.
	Bench []LineupChange
	// Start puts players in the lineup ahead of everyone else (a goalie
	// start, say) when they have a game and a seat can take them.
	Start []LineupChange
}

func (s Scenario) moves() int {
	return len(s.Pickups) + len(s.Bench) + len(s.Start)
}

// ScenarioRequest is a matchup odds request plus the scenarios to compare
// with its baseline.
type ScenarioRequest struct {
	Request
	Scenarios []Scenario
}

// ScenarioResult is one scenario on the baseline's draws.
type ScenarioResult struct {
	Scenario Scenario
	// Problems make the scenario impossible (a player not in the pool, a
	// drop not on the roster, an overfull roster, no add left); it is not
	// simulated.
	Problems []string
	// Notes say what the scenario changes and what its lineups could not
	// honor.
	Notes []string
	// Lineups are Teams[0]'s daily lineups under the scenario.
	Lineups  []Lineup
	Coverage TeamCoverage
	Odds     Odds
	Change   OddsChange
	Verdict  Verdict
}

// Simulated reports whether the scenario was played.
func (r ScenarioResult) Simulated() bool {
	return len(r.Problems) == 0
}

// ScenarioReport is the baseline (Report, on the draws every scenario
// shares) and each scenario's paired change against it.
type ScenarioReport struct {
	Report
	// PointsStdErr is the Monte Carlo standard error of the baseline's
	// matchup points (P(win) plus half P(tie)).
	PointsStdErr float64
	Scenarios    []ScenarioResult
}

// Points is the baseline's matchup points expected.
func (o Odds) Points() float64 {
	return o.Win + o.Tie*tiePoints
}

func validateScenarios(scenarios []Scenario) error {
	if len(scenarios) > MaxScenarios {
		return fmt.Errorf("%w: %d scenarios, at most %d", ErrInvalidRequest, len(scenarios), MaxScenarios)
	}
	for i, s := range scenarios {
		if err := validateScenario(s); err != nil {
			return fmt.Errorf("%w: scenario %d: %w", ErrInvalidRequest, i+1, err)
		}
	}
	return nil
}

func validateScenario(s Scenario) error {
	switch {
	case utf8.RuneCountInString(s.Name) > MaxScenarioNameRunes:
		return fmt.Errorf("name longer than %d characters", MaxScenarioNameRunes)
	case s.moves() == 0:
		return errors.New("no pickup, bench or start")
	case s.moves() > MaxScenarioMoves:
		return fmt.Errorf("%d moves, at most %d", s.moves(), MaxScenarioMoves)
	}
	added := map[int]bool{}
	for _, p := range s.Pickups {
		switch {
		case p.AddYahooPlayerID <= 0 || p.DropYahooPlayerID < 0:
			return fmt.Errorf("pickup of player %d dropping %d", p.AddYahooPlayerID, p.DropYahooPlayerID)
		case p.AddYahooPlayerID == p.DropYahooPlayerID:
			return fmt.Errorf("pickup adds and drops player %d", p.AddYahooPlayerID)
		case added[p.AddYahooPlayerID]:
			return fmt.Errorf("player %d is added twice", p.AddYahooPlayerID)
		}
		added[p.AddYahooPlayerID] = true
	}
	for _, change := range append(append([]LineupChange(nil), s.Bench...), s.Start...) {
		if change.YahooPlayerID <= 0 {
			return fmt.Errorf("lineup change of player %d", change.YahooPlayerID)
		}
		if len(change.Dates) > planner.MaxWindowDays {
			return fmt.Errorf("player %d: %d dates, at most %d", change.YahooPlayerID, len(change.Dates), planner.MaxWindowDays)
		}
		for _, d := range change.Dates {
			if d.IsZero() {
				return fmt.Errorf("player %d: a zero date", change.YahooPlayerID)
			}
		}
	}
	return nil
}
