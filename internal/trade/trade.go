// Package trade builds read-only multi-player trade scenarios between two
// teams of an imported Yahoo league: each team's roster before the trade and
// after it processes, with the drops the receiving roster's capacity forces,
// the starting slots its players' eligibility leaves unfilled, the
// unrostered pool players (taken to be on waivers) that could fill the seats
// an uneven trade opens, and each player's
// games on each team over an evaluation horizon. League rules come from
// internal/planner (slots, waivers, add limits) plus the league's trade
// settings (Rules). A scenario that breaks a rule is infeasible; one that
// depends on something the data or the rules do not state is unknown. It
// proposes and submits nothing.
package trade

import (
	"errors"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
)

// MaxHorizonDays bounds the evaluation horizon: a full regular season.
const MaxHorizonDays = 200

// MaxReplacements bounds the replacement players listed per team.
const MaxReplacements = 20

// ErrInvalidTrade means the trade request is malformed: no scenario, legal
// or not, can be built from it.
var ErrInvalidTrade = errors.New("invalid trade request")

// Side is one team of the trade.
type Side struct {
	TeamID int
	// Roster is the team's current roster.
	Roster []planner.RosterPlayer
	// Budget is the team's remaining adds (planner.Constraints.RemainingAdds).
	Budget planner.AddBudget
	// Sends are the Yahoo player IDs the team gives.
	Sends []int
	// Drops are the players the team releases to make room for what it
	// receives; the caller chooses them.
	Drops []int
}

// Input is a proposed trade and what is known around it.
type Input struct {
	// Now is the current time; the trade is taken as accepted now.
	Now time.Time
	// From and To are the first and last fantasy days of the evaluation
	// horizon, at midnight UTC.
	From, To time.Time
	Sides    [2]Side
	// Games are the regular-season games of the horizon for the clubs of
	// every player above and of the replacements.
	Games []planner.Game
	// ScheduledThrough is the last fantasy day whose games are known: the
	// last imported game's, or the cached club schedules' end when every
	// club's schedule was read and ends later; zero when neither is
	// imported. Later horizon days have unknown games.
	ScheduledThrough time.Time
	// Replacements are the players a team could add to fill an opened seat,
	// with the first day each can play once added.
	Replacements []planner.Candidate
	// Assumptions are the caller's own, added to the scenario's.
	Assumptions []string
}

// Status is the verdict on a scenario.
type Status string

const (
	// StatusLegal scenarios break no rule and depend on nothing unknown.
	StatusLegal Status = "legal"
	// StatusInfeasible scenarios break a league rule or name a player who
	// is not where the trade says.
	StatusInfeasible Status = "infeasible"
	// StatusUnknown scenarios break no known rule but depend on a rule,
	// player detail or schedule the data does not state.
	StatusUnknown Status = "unknown"
)

// ProblemCode names why a scenario is not legal.
type ProblemCode string

// Codes of infeasible scenarios.
const (
	ProblemNotOnRoster   ProblemCode = "not_on_roster"
	ProblemDropNotOnTeam ProblemCode = "drop_not_on_roster"
	ProblemUnneededDrop  ProblemCode = "unneeded_drop"
	ProblemOverCapacity  ProblemCode = "over_capacity"
	ProblemIllegalRoster ProblemCode = "illegal_roster"
	ProblemPastDeadline  ProblemCode = "past_trade_deadline"
)

// Codes of unknown scenarios.
const (
	ProblemDeadlineUnknown    ProblemCode = "trade_deadline_unknown"
	ProblemProcessUnknown     ProblemCode = "process_day_unknown"
	ProblemAfterDeadline      ProblemCode = "processes_after_deadline"
	ProblemEligibilityUnknown ProblemCode = "eligibility_unknown"
	ProblemClubUnknown        ProblemCode = "club_unknown"
	ProblemScheduleUnknown    ProblemCode = "schedule_unknown"
	ProblemCantCutUnverified  ProblemCode = "cant_cut_unverified"
)

// Problem is one reason a scenario is infeasible or unknown.
type Problem struct {
	Code ProblemCode
	// TeamID is the team concerned; 0 for the whole trade.
	TeamID int
	// YahooPlayerID is the player concerned; 0 for none.
	YahooPlayerID int
	Detail        string
}

func (p Problem) String() string {
	return fmt.Sprintf("%s: %s", p.Code, p.Detail)
}

// Horizon is the evaluation window and how much of it the schedule covers.
type Horizon struct {
	From, To time.Time
	// Days counts the horizon's fantasy days; UnscheduledDays those after
	// the imported schedule, whose games are unknown.
	Days            int
	UnscheduledDays int
}

// Scenario is a trade's before and after rosters for both teams.
type Scenario struct {
	Status Status
	// Infeasible and Unknown list the problems behind Status.
	Infeasible []Problem
	Unknown    []Problem
	Rules      Rules
	// ProcessDay is the first fantasy day the traded players play for their
	// new team; zero when unknown.
	ProcessDay time.Time
	Horizon    Horizon
	Teams      [2]TeamScenario
	// Assumptions are the platform rules applied without the league stating
	// them, the planner's included.
	Assumptions []string
}

// assumptions every scenario carries besides planner.Constraints.Assumptions.
var tradeAssumptions = []string{
	"the other manager accepts the trade on the current fantasy day",
	"a reviewed trade processes when its review period ends (a commissioner may approve it earlier)",
	"traded players play for their new team from the processing day and join its bench",
	"forced drops happen on the processing day; moving a received player to a reserve slot instead is not modeled",
	"a replacement can join no earlier than the processing day, the day the caller gives for him and the horizon's first day",
}

// Build constructs the scenario of a trade. It fails on a malformed request
// and on league rules the planner cannot use; a trade that breaks a rule or
// depends on unknowns is a scenario with that status, not an error.
func Build(c planner.Constraints, rules Rules, in Input) (Scenario, error) {
	if err := c.Err(); err != nil {
		return Scenario{}, err
	}
	today := c.FantasyDay(in.Now)
	if err := validate(today, in); err != nil {
		return Scenario{}, err
	}
	b := builder{c: c, rules: rules, in: in, today: today, games: indexGames(in.Games)}
	b.scenario.Rules = rules
	b.scenario.Assumptions = append(append([]string(nil), c.Assumptions...), tradeAssumptions...)
	b.scenario.Assumptions = append(b.scenario.Assumptions, in.Assumptions...)
	b.checkDates()
	b.scenario.Horizon = b.horizon()
	for i := range in.Sides {
		b.scenario.Teams[i] = b.team(i)
	}
	b.scenario.Status = b.status()
	return b.scenario, nil
}

type builder struct {
	c        planner.Constraints
	rules    Rules
	in       Input
	today    time.Time
	games    gameIndex
	scenario Scenario
}

func (b *builder) infeasible(code ProblemCode, team, player int, format string, args ...any) {
	b.scenario.Infeasible = append(b.scenario.Infeasible,
		Problem{Code: code, TeamID: team, YahooPlayerID: player, Detail: fmt.Sprintf(format, args...)})
}

func (b *builder) unknown(code ProblemCode, team, player int, format string, args ...any) {
	b.scenario.Unknown = append(b.scenario.Unknown,
		Problem{Code: code, TeamID: team, YahooPlayerID: player, Detail: fmt.Sprintf(format, args...)})
}

func (b *builder) status() Status {
	switch {
	case len(b.scenario.Infeasible) > 0:
		return StatusInfeasible
	case len(b.scenario.Unknown) > 0:
		return StatusUnknown
	default:
		return StatusLegal
	}
}

// checkDates applies the trade deadline and finds the processing day.
func (b *builder) checkDates() {
	process, known := b.rules.ProcessDay(b.today)
	if known {
		b.scenario.ProcessDay = process
	} else {
		b.unknown(ProblemProcessUnknown, 0, 0, "the league's trade review (%s, %s) is not stated in a form the planner reads",
			RuleTradeRatifyType, RuleTradeRejectTime)
	}
	switch {
	case !b.rules.DeadlineStated:
		b.unknown(ProblemDeadlineUnknown, 0, 0, "the league's %s is not stated in a form the planner reads", RuleTradeEndDate)
	case b.today.After(b.rules.Deadline):
		b.infeasible(ProblemPastDeadline, 0, 0, "the trade deadline %s has passed", b.rules.Deadline.Format(time.DateOnly))
	case known && process.After(b.rules.Deadline):
		b.unknown(ProblemAfterDeadline, 0, 0, "the trade would process on %s, after the trade deadline %s; Yahoo does not state whether it still processes",
			process.Format(time.DateOnly), b.rules.Deadline.Format(time.DateOnly))
	}
}

// validate refuses a request no scenario can be built from.
func validate(today time.Time, in Input) error {
	if in.Now.IsZero() {
		return fmt.Errorf("%w: no current time", ErrInvalidTrade)
	}
	if err := validateHorizon(today, in.From, in.To); err != nil {
		return err
	}
	if in.Sides[0].TeamID == in.Sides[1].TeamID {
		return fmt.Errorf("%w: team %d trades with itself", ErrInvalidTrade, in.Sides[0].TeamID)
	}
	if len(in.Sides[0].Sends)+len(in.Sides[1].Sends) == 0 {
		return fmt.Errorf("%w: no player is traded", ErrInvalidTrade)
	}
	seen := map[int]string{}
	for _, side := range in.Sides {
		for _, list := range []struct {
			name string
			ids  []int
		}{{"sent", side.Sends}, {"dropped", side.Drops}} {
			for _, id := range list.ids {
				where := fmt.Sprintf("%s by team %d", list.name, side.TeamID)
				if previous, dup := seen[id]; dup {
					return fmt.Errorf("%w: Yahoo player %d is %s and %s", ErrInvalidTrade, id, previous, where)
				}
				seen[id] = where
			}
		}
	}
	return validateRosters(in.Sides)
}

func validateHorizon(today, from, to time.Time) error {
	switch {
	case to.Before(from):
		return fmt.Errorf("%w: horizon %s is after %s", ErrInvalidTrade, from.Format(time.DateOnly), to.Format(time.DateOnly))
	case from.Before(today):
		return fmt.Errorf("%w: horizon %s is before the current fantasy day %s",
			ErrInvalidTrade, from.Format(time.DateOnly), today.Format(time.DateOnly))
	case dayCount(from, to) > MaxHorizonDays:
		return fmt.Errorf("%w: horizon of %d days, over %d", ErrInvalidTrade, dayCount(from, to), MaxHorizonDays)
	}
	return nil
}

// validateRosters refuses a player listed twice on one roster or on both.
func validateRosters(sides [2]Side) error {
	owner := map[int]int{}
	for _, side := range sides {
		for _, player := range side.Roster {
			if team, dup := owner[player.YahooPlayerID]; dup {
				return fmt.Errorf("%w: Yahoo player %d is on team %d and team %d", ErrInvalidTrade, player.YahooPlayerID, team, side.TeamID)
			}
			owner[player.YahooPlayerID] = side.TeamID
		}
	}
	return nil
}

func dayCount(from, to time.Time) int {
	return int(to.Sub(from).Hours()/hoursPerDay) + 1
}

const hoursPerDay = 24

func isReserve(slot string) bool {
	return draft.RosterSlot{Position: slot}.Kind() == draft.SlotKindReserve
}
