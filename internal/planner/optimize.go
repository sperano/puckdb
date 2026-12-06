package planner

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
)

// Search bounds of Optimize.
const (
	// MaxSearchAdds bounds the adds one plan may use.
	MaxSearchAdds = 4
	// MaxSearchCandidates bounds the free agents the search combines; the
	// others are reported in OptimizeResult.SkippedCandidates.
	MaxSearchCandidates = 10
	// maxUniversePlayers is the roster plus candidates a plan's roster
	// bitmask can hold.
	maxUniversePlayers = 64
)

var (
	// ErrInvalidPlanInput means the optimizer input is unusable.
	ErrInvalidPlanInput = errors.New("invalid plan input")
	// ErrInfeasibleRoster means the current roster breaks the league's
	// roster limits, so no move sequence starts from a legal roster.
	ErrInfeasibleRoster = errors.New("infeasible roster")
)

// Candidate is a player the team may add.
type Candidate struct {
	Player RosterPlayer
	// AvailableFrom is the first fantasy day the player can start once
	// added: the current day for a free agent, the claim's process day
	// (Constraints.ClaimProcessDate) for a player on waivers.
	AvailableFrom time.Time
}

// OptimizeInput is one team's window and what the optimizer may do in it.
type OptimizeInput struct {
	// Starts holds the window, clock, roster and games; pending claims are
	// not supported and must be empty.
	Starts StartsInput
	// Budget is the team's remaining adds (Constraints.RemainingAdds).
	Budget AddBudget
	// MaxAdds bounds the adds a plan uses, at most MaxSearchAdds; the
	// search uses the smaller of it and a stated budget.
	MaxAdds    int
	Candidates []Candidate
	// Projections are season projections by Yahoo player ID, for the roster
	// and the candidates.
	Projections map[int]projection.PlayerProjection
	// SeasonGames is the club games the projections' season totals spread
	// over, projection.Config.SeasonGames of their snapshot: a player's
	// per-game line is his projected total divided by it. It follows the
	// projection, not the season's schedule, so a projection made for a
	// shorter season than scheduled still gives its own per-game line.
	SeasonGames float64
	// Weights give each scoring category's value per unit of per-game
	// contribution, by Yahoo stat ID (PoolWeights computes them).
	Weights map[int]float64
	// CarryGames are club games after the window credited to the roster the
	// plan ends with, so dropping a player costs his value beyond the
	// window too; 0 values the window alone.
	CarryGames float64
}

// CategoryTotal is an expected window total of one scoring category.
type CategoryTotal struct {
	StatID    int
	Abbr      string
	Direction draft.Direction
	Value     float64
	// Defined is false for a ratio category with no shot or minute behind
	// it; Value is then 0 and means nothing.
	Defined bool
}

// CategoryDelta compares a plan's expected window total with the no-move
// baseline's; Delta is Plan - Baseline, better when its sign follows
// Direction.
type CategoryDelta struct {
	StatID    int
	Abbr      string
	Direction draft.Direction
	Baseline  float64
	Plan      float64
	Delta     float64
	// Defined is false when a ratio category is undefined in either plan.
	Defined bool
}

// PlannedMove is one add, with its drop, made on one fantasy day.
type PlannedMove struct {
	Day time.Time
	// AddYahooPlayerID joins the bench on Day; DropYahooPlayerID (0 for
	// none) leaves the roster on Day.
	AddYahooPlayerID  int
	DropYahooPlayerID int
	// AddedStarts and AddedTotals are what the added player starts in the
	// plan, from Day until a later move drops him or the window ends.
	AddedStarts int
	AddedTotals []CategoryTotal
	// DropCost is what the dropped player would have given had this move
	// and the ones after it not been made.
	DropCost DropCost
}

// DropCost is the opportunity cost of a drop.
type DropCost struct {
	// Starts and Totals are the dropped player's starts from the move's day
	// to the window's end in the lineup of the plan without this move and
	// the later ones.
	Starts int
	Totals []CategoryTotal
	// WindowValue is the weighted value of those starts; CarryValue is his
	// per-game value times CarryGames.
	WindowValue float64
	CarryValue  float64
}

// PlanDay is one day of a plan.
type PlanDay struct {
	Date        time.Time
	Started     []int
	Assignments []draft.SlotAssignment
	Value       float64
}

// Plan is a move sequence and the lineups it allows.
type Plan struct {
	Moves []PlannedMove
	// Value is the weighted objective: every day's lineup value plus
	// CarryGames times the per-game value of the roster at the window's
	// end.
	Value        float64
	Starts       int
	GoalieStarts int
	Totals       []CategoryTotal
	Days         []PlanDay
}

// OptimizeResult compares the no-move baseline with the best move sequence.
type OptimizeResult struct {
	Baseline Plan
	// Best is the plan of highest value; it is the baseline (no move) when
	// no legal sequence within the search bounds beats it.
	Best Plan
	// Deltas compare Best with Baseline, category by category.
	Deltas []CategoryDelta
	// AddsAllowed is the add bound the search used; AddsUsed the adds of
	// Best.
	AddsAllowed int
	AddsUsed    int
	References  RatioReferences
	// Unprojected lists roster players whose projection is missing or
	// unusable: they are valued at nothing, so the plan starts one only
	// when he is locked in a starting seat.
	Unprojected []int
	// SkippedCandidates explains each candidate the search left out.
	SkippedCandidates []string
	// Assumptions explain how projections and rules were applied.
	Assumptions []string
	// ProjectionNotes flag the projections behind Best's moves that rest on
	// short history, an outside source or missing statistics.
	ProjectionNotes []string
}

// Optimize compares the no-move baseline with every legal sequence of up to
// the allowed adds (each with a drop when the active roster is full) over
// the window, using each player's projected per-game line on the days his
// club plays, and returns the best one. The window must start on or after
// the current fantasy day and stay in one fantasy week, so the weekly add
// limit applies to all of it.
func Optimize(c Constraints, in OptimizeInput) (OptimizeResult, error) {
	if err := c.Err(); err != nil {
		return OptimizeResult{}, err
	}
	days, err := c.planDays(in)
	if err != nil {
		return OptimizeResult{}, err
	}
	stats := scoringStats(c)
	if err := validateWeights(stats, in.Weights); err != nil {
		return OptimizeResult{}, err
	}
	if err := c.validateRoster(in.Starts.Roster); err != nil {
		return OptimizeResult{}, err
	}
	s, err := newSearch(c, in, days, stats)
	if err != nil {
		return OptimizeResult{}, err
	}
	best := s.run()
	result := OptimizeResult{
		Baseline: s.plan(nil), Best: s.plan(best), AddsAllowed: s.maxAdds, AddsUsed: len(best),
		References: s.refs, Unprojected: s.unprojected, SkippedCandidates: s.skipped,
	}
	result.Deltas = deltas(result.Baseline.Totals, result.Best.Totals)
	result.Assumptions = s.assumptions()
	result.ProjectionNotes = s.projectionNotes(best)
	return result, nil
}

// planDays checks the window and returns its days.
func (c Constraints) planDays(in OptimizeInput) ([]time.Time, error) {
	days, err := windowDays(in.Starts)
	if err != nil {
		return nil, err
	}
	today := c.FantasyDay(in.Starts.Now)
	switch {
	case days[0].Before(today):
		return nil, fmt.Errorf("%w: %s is before the current fantasy day %s",
			ErrInvalidWindow, days[0].Format(time.DateOnly), today.Format(time.DateOnly))
	case !weekStart(days[0]).Equal(weekStart(days[len(days)-1])):
		return nil, fmt.Errorf("%w: %s and %s are in different fantasy weeks",
			ErrInvalidWindow, days[0].Format(time.DateOnly), days[len(days)-1].Format(time.DateOnly))
	case len(in.Starts.Claims) > 0:
		return nil, fmt.Errorf("%w: pending claims are not supported by the optimizer", ErrInvalidPlanInput)
	case in.MaxAdds < 0 || in.MaxAdds > MaxSearchAdds:
		return nil, fmt.Errorf("%w: max adds %d is outside 0..%d", ErrInvalidPlanInput, in.MaxAdds, MaxSearchAdds)
	case in.CarryGames < 0 || math.IsNaN(in.CarryGames) || math.IsInf(in.CarryGames, 0):
		return nil, fmt.Errorf("%w: carry games %v is not a non-negative number", ErrInvalidPlanInput, in.CarryGames)
	}
	if err := validSeasonGames(in.SeasonGames); err != nil {
		return nil, err
	}
	return days, nil
}

// validateRoster refuses a roster no legal lineup holds: a player listed
// twice, or more players outside reserve slots than the starting and bench
// seats, or more in reserve slots than the reserve seats.
func (c Constraints) validateRoster(roster []RosterPlayer) error {
	seen := make(map[int]bool, len(roster))
	active, reserve := 0, 0
	for _, player := range roster {
		if seen[player.YahooPlayerID] {
			return fmt.Errorf("%w: Yahoo player %d is listed twice", ErrInfeasibleRoster, player.YahooPlayerID)
		}
		seen[player.YahooPlayerID] = true
		if isReserve(player.Slot) {
			reserve++
		} else {
			active++
		}
	}
	reserveSeats := 0
	for _, slot := range c.ReserveSlots {
		reserveSeats += slot.Count
	}
	if active > c.ActiveRosterSize() {
		return fmt.Errorf("%w: %d players outside reserve slots, over the %d starting and bench seats",
			ErrInfeasibleRoster, active, c.ActiveRosterSize())
	}
	if reserve > reserveSeats {
		return fmt.Errorf("%w: %d players in reserve slots, over the %d reserve seats", ErrInfeasibleRoster, reserve, reserveSeats)
	}
	return nil
}
