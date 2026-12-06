// Package weekplan ranks one Yahoo team's weekly roster plans for Maurice:
// it loads the team's week (internal/planner), the league's unrostered
// players and the projection behind the league's served draft ranking,
// runs the planner's optimizer once per add count, and reports the no-move
// baseline, the plans that beat it ranked by value, and every reason to
// doubt them (stale roster, projection or schedule, unprojected players,
// uncertain starts). It only recommends: nothing is submitted to Yahoo.
package weekplan

import (
	"cmp"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

// Defaults and bounds of a request.
const (
	// DefaultCarryGames credits the roster a plan ends with about one more
	// week of club games, so a drop costs the dropped player's next week.
	DefaultCarryGames = 3.5
	// MaxCarryGames is a whole regular season of club games, the most a
	// projection spreads a season line over.
	MaxCarryGames = projection.DefaultMaxGames
)

// ErrNoProjection means the league has no draft ranking snapshot, so no
// projection to value players with.
var ErrNoProjection = errors.New("no draft ranking projection")

// ErrInvalidRequest means the request's bounds are unusable.
var ErrInvalidRequest = errors.New("invalid plan request")

// Request names one team of an imported league and how to plan its week.
type Request struct {
	Season, LeagueID, TeamID int
	// From and To are the window's first and last fantasy days; zero From
	// is the current fantasy day, zero To the fantasy week's Sunday.
	From, To time.Time
	Now      time.Time
	// MaxAdds bounds the adds of the largest plan, 0 to
	// planner.MaxSearchAdds; 0 reports the baseline alone.
	MaxAdds int
	// CarryGames are the club games after the window credited to the final
	// roster, 0 to MaxCarryGames.
	CarryGames float64
}

// Player is what the report names a player by.
type Player struct {
	Name              string
	Team              string
	EligiblePositions []string
	Availability      planner.Availability
	// Projected is false when the player has no usable projection; then
	// Uncertainty means nothing.
	Projected   bool
	Uncertainty float64
	// OnRoster is false for a player the team may add.
	OnRoster bool
}

// RankedPlan is one plan that beats the baseline.
type RankedPlan struct {
	Rank int
	planner.Plan
	// Gain is the plan's value over the baseline's, in the weighted units
	// of planner.Plan.Value.
	Gain   float64
	Deltas []planner.CategoryDelta
	// ProjectionNotes flag the projections behind the plan's moves that
	// rest on short history, an outside source or missing statistics.
	ProjectionNotes []string
}

// Warning is one reason to doubt the plans, with a stable code.
type Warning struct {
	Code    string
	Message string
}

// Report is the ranked plans of one team's window.
type Report struct {
	Season, LeagueID, TeamID int
	LeagueKey                string
	Now                      time.Time
	From, To                 time.Time
	// Blocking lists the league rules the planner cannot plan with; when it
	// is not empty there is no plan: only the identity, the window and
	// Issues are set, every field below Issues is empty.
	Blocking []planner.RuleIssue
	// Issues are the non-blocking rules the planner could not read.
	Issues     []planner.RuleIssue
	RosterDate time.Time
	SeasonAdds int
	WeekAdds   int
	Budget     planner.AddBudget
	Schedule   planner.ScheduleCoverage
	// ScheduledThrough is the latest imported regular-season game date.
	ScheduledThrough time.Time
	RankingSnapshot  uuid.UUID
	Projection       draftrank.ProjectionInfo
	MaxAdds          int
	CarryGames       float64
	Baseline         planner.Plan
	// Plans beat the baseline, best first; empty when no move helps.
	Plans      []RankedPlan
	References planner.RatioReferences
	// Unprojected roster players are valued at nothing.
	Unprojected []int
	// Candidates counts the unrostered players offered to the optimizer;
	// NotOffered those left out (no projection, no NHL club, cannot play).
	Candidates  int
	NotOffered  int
	Assumptions []string
	WeightNotes []string
	Warnings    []Warning
	Players     map[int]Player
}

// planned is what rank needs besides the request.
type planned struct {
	constraints planner.Constraints
	input       planner.OptimizeInput
	maxAdds     int
}

// rank runs the optimizer once per add count from 1 to maxAdds and keeps
// each count's best plan when it uses exactly that many adds and beats the
// baseline: a best plan with fewer adds than allowed is the best plan of a
// smaller count already kept. The plans are ordered by value, best first;
// the returned result is the run with the most adds allowed, whose
// baseline, references and assumptions the report shows.
func rank(p planned) (planner.OptimizeResult, []RankedPlan, error) {
	in := p.input
	in.MaxAdds = 0
	widest, err := planner.Optimize(p.constraints, in)
	if err != nil {
		return planner.OptimizeResult{}, nil, err
	}
	var plans []RankedPlan
	for adds := 1; adds <= p.maxAdds; adds++ {
		in.MaxAdds = adds
		result, err := planner.Optimize(p.constraints, in)
		if err != nil {
			return planner.OptimizeResult{}, nil, err
		}
		widest = result
		if result.AddsAllowed < adds {
			break
		}
		if result.AddsUsed != adds || result.Best.Value <= result.Baseline.Value {
			continue
		}
		plans = append(plans, RankedPlan{
			Plan: result.Best, Gain: result.Best.Value - result.Baseline.Value,
			Deltas: result.Deltas, ProjectionNotes: result.ProjectionNotes,
		})
	}
	slices.SortStableFunc(plans, func(a, b RankedPlan) int {
		return cmp.Or(cmp.Compare(b.Value, a.Value), cmp.Compare(len(a.Moves), len(b.Moves)))
	})
	for i := range plans {
		plans[i].Rank = i + 1
	}
	return widest, plans, nil
}

// window resolves the request's window: From defaults to the current
// fantasy day, To to the Sunday of From's fantasy week.
func window(c planner.Constraints, req Request) (time.Time, time.Time) {
	from := req.From
	if from.IsZero() {
		from = c.FantasyDay(req.Now)
	}
	to := req.To
	if to.IsZero() {
		to = weekSunday(from)
	}
	return from, to
}

// daysPerWeek and daysToSunday follow Yahoo's Monday-to-Sunday NHL weeks.
const (
	daysPerWeek  = 7
	daysToSunday = daysPerWeek - 1
)

// weekSunday is the Sunday ending day's Monday-to-Sunday fantasy week.
func weekSunday(day time.Time) time.Time {
	sinceMonday := (int(day.Weekday()) - int(time.Monday) + daysPerWeek) % daysPerWeek
	return day.AddDate(0, 0, daysToSunday-sinceMonday)
}

// projectionsByYahooID keys a projection snapshot's players by the Yahoo
// player ID of their NHL player in the league's pool (nhlToYahoo), the key
// every roster and pool row carries; a projection without an NHL player, or
// whose NHL player maps to no pool player, is left out.
func projectionsByYahooID(players []projection.PlayerProjection, nhlToYahoo map[int64]int) map[int]projection.PlayerProjection {
	out := make(map[int]projection.PlayerProjection, len(players))
	for _, player := range players {
		if player.PlayerID == nil {
			continue
		}
		if id, ok := nhlToYahoo[*player.PlayerID]; ok {
			out[id] = player
		}
	}
	return out
}
