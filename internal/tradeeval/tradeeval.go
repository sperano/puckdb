// Package tradeeval evaluates the category and roster consequences of a
// trade scenario (internal/trade) for both teams over its horizon, with
// in-season forecast draws (internal/forecast): each team's daily lineups
// before and after the trade, the after roster's open seats filled by the
// replacements worth most to its lineups, and in every forecast draw the
// totals of the players those lineups start. Before and after, and both
// teams, read the same draw, so each category's change is a paired
// distribution (mean, spread, percentiles, chance of improving), never a
// single rank sum. It recommends, proposes and submits nothing.
package tradeeval

import (
	"errors"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/trade"
)

// ReplacementShortlist bounds the replacements whose effect on the lineups
// is computed when choosing a team's adds: the best by their own expected
// value, and as many again among those filling a starting slot the trade
// leaves unfilled.
const ReplacementShortlist = 15

// ErrNotEvaluable means the scenario has no after roster to evaluate: it is
// infeasible, or its processing day is unknown.
var ErrNotEvaluable = errors.New("trade scenario cannot be evaluated")

// ErrInvalidInput means the evaluation input is unusable.
var ErrInvalidInput = errors.New("invalid trade evaluation input")

// ChangeAdded marks a replacement the evaluation adds to fill an open seat.
const ChangeAdded trade.Change = "added"

// DrawSource returns the per-game forecast draws of the listed NHL players:
// forecast.SimulateGames with the config and input of Input.Forecast.
type DrawSource func(keep []int64) (forecast.GameDraws, error)

// Input is what the evaluation reads besides the scenario.
type Input struct {
	// Now is the scenario's current time (trade.Input.Now): lineups keep
	// the players locked in by then.
	Now time.Time
	// Games are the horizon's games (trade.Input.Games).
	Games []planner.Game
	// NHLPlayerIDs maps Yahoo player IDs to NHL player IDs; a player
	// without one is not forecast.
	NHLPlayerIDs map[int]int64
	// Forecast is the in-season forecast over the horizon; its per-game
	// means set the lineups and choose the replacements.
	Forecast forecast.Result
	// Weights are each scoring category's worth of one unit of its
	// per-game contribution (planner.PoolWeights), by Yahoo stat ID.
	Weights map[int]float64
	// Draws gives the per-game draws of the players the lineups may start.
	Draws DrawSource
}

// Category is one scoring category of the league.
type Category struct {
	StatID    int
	Abbr      string
	Direction draft.Direction
	// Ratio is true for save percentage and goals-against average, whose
	// totals are a draw's ratio of sums.
	Ratio bool
}

// CategoryOutcome is one team's category total over the horizon without
// and with the trade, and their paired difference (after − before), over
// the draws.
type CategoryOutcome struct {
	Category
	Before, After, Delta forecast.Distribution
	// Better and Worse are the shares of the defined draws in which the
	// trade improves or worsens the category in its own direction (lower
	// is better for goals against, for instance); the rest are ties.
	Better, Worse float64
	// Undefined counts the draws whose ratio has no denominator before or
	// after the trade (no shot against, no minute); the distributions are
	// over the others.
	Undefined int
	// Defined is false when no draw defines the category (Undefined is
	// every draw): Before, After and Delta are then zero, not a measured
	// total, and must read as not available.
	Defined bool
}

// ValueOutcome is a team's weighted category value (Input.Weights times
// each category's contribution, ratio categories as saves above and goals
// below the forecast pool's rates) without and with the trade over the
// draws, the replacements included: one number per draw, so its spread
// shows how sure the change is.
type ValueOutcome struct {
	Before, After, Delta forecast.Distribution
	// Gain is the share of draws in which the trade raises the value.
	Gain float64
}

// ChosenReplacement is a replacement the evaluation adds to fill a seat
// the trade opens.
type ChosenReplacement struct {
	trade.Replacement
	// ExpectedGain is his expected addition to the team's lineup value
	// over the horizon, given the replacements chosen before him.
	ExpectedGain float64
}

// PlayerUsage is one player's place in a team's lineups over the horizon.
type PlayerUsage struct {
	YahooPlayerID int
	NHLPlayerID   int64
	Change        trade.Change
	// Forecast is false for a player without an NHL ID or a forecast:
	// valued at nothing, he starts only when locked in.
	Forecast bool
	// StartsBefore and StartsAfter count the days he is in the lineup with
	// a game, without and with the trade; GamesBefore and GamesAfter the
	// expected games he plays on those days (forecast play probability).
	StartsBefore, StartsAfter int
	GamesBefore, GamesAfter   float64
}

// TeamEvaluation is one team's consequences of the trade.
type TeamEvaluation struct {
	TeamID       int
	Categories   []CategoryOutcome
	Value        ValueOutcome
	Replacements []ChosenReplacement
	// ReplacementsConsidered counts the candidates whose lineup effect was
	// computed (at most twice ReplacementShortlist).
	ReplacementsConsidered int
	Players                []PlayerUsage
}

// Evaluation is the trade's consequences for both teams.
type Evaluation struct {
	Status trade.Status
	// Caveats are the scenario's unknowns (trade.Scenario.Unknown): the
	// outcomes hold only as far as they allow (the games of days past the
	// imported schedule are missing from every total).
	Caveats    []trade.Problem
	Horizon    trade.Horizon
	ProcessDay time.Time
	Draws      int
	Teams      [2]TeamEvaluation
	// Assumptions are the scenario's and the evaluation's own.
	Assumptions []string
}

// evaluationAssumptions every evaluation carries besides the scenario's.
var evaluationAssumptions = []string{
	"each day's lineup is set from the forecast's expected per-game value, before the day's outcomes are known, and every draw keeps it",
	"before and after the trade, and both teams, read the same forecast draws, so each change is paired within a draw",
	"a team's open seats are filled greedily, one add at a time, by the replacement adding the most expected lineup value; every claim succeeds",
	"a player with no NHL ID or no forecast is worth nothing and starts only when his game has already begun",
	"the league's minimum goalie games are not modelled",
	"the forecast reads no news: availability comes only from recent games",
}

// Evaluate computes the trade's consequences for both teams of scenario s.
// It fails on a scenario that cannot be evaluated (ErrNotEvaluable), on
// league rules the planner cannot use and on an unusable input
// (ErrInvalidInput).
func Evaluate(c planner.Constraints, s trade.Scenario, in Input) (Evaluation, error) {
	if err := c.Err(); err != nil {
		return Evaluation{}, err
	}
	if err := evaluable(s); err != nil {
		return Evaluation{}, err
	}
	categories, err := categoriesOf(c.Scoring.Stats, in.Weights)
	if err != nil {
		return Evaluation{}, err
	}
	if in.Draws == nil {
		return Evaluation{}, fmt.Errorf("%w: no draw source", ErrInvalidInput)
	}
	e := newEvaluator(c, s, in, categories)
	for i := range s.Teams {
		e.teams[i] = e.newTeam(s.Teams[i])
		e.chooseReplacements(&e.teams[i])
	}
	draws, err := in.Draws(e.keep())
	if err != nil {
		return Evaluation{}, fmt.Errorf("forecast draws: %w", err)
	}
	if draws.Draws <= 0 {
		return Evaluation{}, fmt.Errorf("%w: the draw source returned %d draws", ErrInvalidInput, draws.Draws)
	}
	ev := Evaluation{
		Status: s.Status, Caveats: s.Unknown, Horizon: s.Horizon, ProcessDay: s.ProcessDay, Draws: draws.Draws,
		Assumptions: append(append([]string(nil), s.Assumptions...), evaluationAssumptions...),
	}
	for i := range e.teams {
		ev.Teams[i] = e.evaluateTeam(&e.teams[i], draws)
	}
	return ev, nil
}

// evaluable refuses a scenario without an after roster.
func evaluable(s trade.Scenario) error {
	switch {
	case s.Status == trade.StatusInfeasible:
		return fmt.Errorf("%w: the scenario is infeasible (%v)", ErrNotEvaluable, s.Infeasible)
	case s.ProcessDay.IsZero():
		return fmt.Errorf("%w: the trade's processing day is unknown", ErrNotEvaluable)
	}
	return nil
}
