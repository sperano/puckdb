package matchupodds

import (
	"fmt"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

// forcedStartValue is the start value of a player a scenario forces into
// the lineup: above any forecast value, so the matroid greedy seats him
// first whenever a free seat can take him.
const forcedStartValue = 1e9

// benchedValue is the start value of a player a scenario benches: a player
// worth nothing never takes a free seat (planner.Constraints.DayLineup).
const benchedValue = 0

// scenarioBase is what every scenario of a request shares: the baseline's
// input and draws, Teams[0]'s window and the pool players it may add.
type scenarioBase struct {
	c      planner.Constraints
	rem    remaining
	in     Input
	draws  *drawResults
	report *Report
	pool   map[int]planner.RosterPlayer
	now    time.Time
}

// lineupAction is what a scenario does with one player on one day.
type lineupAction int

const (
	actionBench lineupAction = iota + 1
	actionStart
)

// scenarioPlan is a scenario resolved against the roster.
type scenarioPlan struct {
	claims  []planner.PendingClaim
	roster  []planner.RosterPlayer // the roster plus every added player
	actions map[time.Time]map[int]lineupAction
}

// evaluate plays one scenario on the baseline's draws.
func (b scenarioBase) evaluate(s Scenario) (ScenarioResult, error) {
	result := ScenarioResult{Scenario: s}
	plan := b.plan(s, &result)
	if !result.Simulated() {
		return result, nil
	}
	week := b.rem.weeks[0]
	result.Lineups = b.lineups(plan, &result)
	result.Notes = append(result.Notes, b.redundantNotes(s, plan)...)
	in := b.in
	in.Teams[0].Starts = startsOf(result.Lineups, plan.roster, week.Input.Games, b.rem.players, b.rem.forecasts)
	odds, draws, err := simulate(in, true)
	if err != nil {
		return ScenarioResult{}, fmt.Errorf("scenario %q: %w", s.Name, err)
	}
	result.Odds, result.Coverage = odds, odds.Coverage[0]
	result.Change = compareDraws(in.Rules.Categories, b.draws, draws)
	result.Verdict = verdictOf(result.Change.Points)
	result.Notes = append(result.Notes, b.goalieStartNotes(in, plan)...)
	return result, nil
}

// plan resolves the pickups into claims and the lineup changes into daily
// actions, recording every problem.
func (b scenarioBase) plan(s Scenario, result *ScenarioResult) scenarioPlan {
	week := b.rem.weeks[0]
	plan := scenarioPlan{roster: slices.Clone(week.Input.Roster), actions: map[time.Time]map[int]lineupAction{}}
	claims := b.claims(s, result)
	applicable, issues := b.c.ApplicableClaims(week.Input.Roster, claims)
	result.Problems = append(result.Problems, issues...)
	plan.claims = applicable
	for _, claim := range applicable {
		plan.roster = append(plan.roster, claim.Add)
	}
	if len(claims) > 0 {
		b.checkBudget(claims, result)
	}
	for _, change := range s.Bench {
		b.addActions(plan, change, actionBench, result)
	}
	for _, change := range s.Start {
		b.addActions(plan, change, actionStart, result)
	}
	return plan
}

// claims turns the pickups into claims processing on their first day.
func (b scenarioBase) claims(s Scenario, result *ScenarioResult) []planner.PendingClaim {
	var claims []planner.PendingClaim
	for _, p := range s.Pickups {
		player, ok := b.pool[p.AddYahooPlayerID]
		if !ok {
			result.Problems = append(result.Problems, fmt.Sprintf(
				"%s is not an unrostered player of the league's pool on its latest imported roster day", b.report.Name(p.AddYahooPlayerID)))
			continue
		}
		from, problem := b.pickupFrom(p)
		if problem != "" {
			result.Problems = append(result.Problems, problem)
			continue
		}
		result.Notes = append(result.Notes, b.pickupNotes(p, player, from)...)
		claims = append(claims, planner.PendingClaim{Add: player, DropYahooPlayerID: p.DropYahooPlayerID, ProcessDate: from})
	}
	return claims
}

func (b scenarioBase) pickupFrom(p Pickup) (time.Time, string) {
	if p.From.IsZero() {
		from, err := b.c.ClaimProcessDate(b.now)
		if err != nil {
			return time.Time{}, fmt.Sprintf("adding %s: %v; give the first day he can start", b.report.Name(p.AddYahooPlayerID), err)
		}
		return from, ""
	}
	from := truncateDay(p.From)
	if from.Before(b.report.Today) {
		return time.Time{}, fmt.Sprintf("adding %s: first day %s is before today (%s)",
			b.report.Name(p.AddYahooPlayerID), from.Format(dateLayout), b.report.Today.Format(dateLayout))
	}
	return from, ""
}

func (b scenarioBase) pickupNotes(p Pickup, player planner.RosterPlayer, from time.Time) []string {
	note := fmt.Sprintf("adds %s from %s", b.report.Name(p.AddYahooPlayerID), from.Format(dateLayout))
	if p.DropYahooPlayerID != 0 {
		note += fmt.Sprintf(", dropping %s that day", b.report.Name(p.DropYahooPlayerID))
	}
	notes := []string{note}
	switch {
	case from.After(b.report.WeekEnd):
		notes = append(notes, fmt.Sprintf("%s's add processes after the week ends: it changes nothing this week", b.report.Name(p.AddYahooPlayerID)))
	case player.NHLTeamID == 0:
		notes = append(notes, fmt.Sprintf("%s has no NHL club: no game of his can start", b.report.Name(p.AddYahooPlayerID)))
	case !player.Availability.CanPlay():
		notes = append(notes, fmt.Sprintf("%s is listed %s: he does not start", b.report.Name(p.AddYahooPlayerID), player.Availability))
	}
	return notes
}

// checkBudget refuses more adds than the team has left and notes an
// unstated limit. Only the claims processing by the week's end count
// against this week's budget; one processing after it counts against the
// season's limit alone (a later week's weekly limit is not checked).
func (b scenarioBase) checkBudget(claims []planner.PendingClaim, result *ScenarioResult) {
	week := b.rem.weeks[0]
	budget := week.Budget
	inWeek := 0
	for _, claim := range claims {
		if !claim.ProcessDate.After(b.report.WeekEnd) {
			inWeek++
		}
	}
	if budget.Limited && inWeek > budget.Remaining {
		result.Problems = append(result.Problems, fmt.Sprintf("%d add(s), but the team has %d left", inWeek, budget.Remaining))
	}
	if season := b.c.Acquisitions.Season; inWeek < len(claims) && season.Stated {
		if left := max(season.Value-week.SeasonAdds, 0); len(claims) > left {
			result.Problems = append(result.Problems, fmt.Sprintf("%d add(s) this season, but the team has %d left", len(claims), left))
		}
	}
	if len(budget.Unstated) > 0 {
		result.Notes = append(result.Notes, fmt.Sprintf("add limits not stated (%v): the team may have fewer adds left", budget.Unstated))
	}
}

// addActions records a lineup change on its days, refusing a player not on
// the roster (or added), a day outside the rest of the week, and a player
// both benched and started on one day.
func (b scenarioBase) addActions(plan scenarioPlan, change LineupChange, action lineupAction, result *ScenarioResult) {
	if !slices.ContainsFunc(plan.roster, func(p planner.RosterPlayer) bool { return p.YahooPlayerID == change.YahooPlayerID }) {
		result.Problems = append(result.Problems, fmt.Sprintf("%s is not on the team's roster or added by the scenario", b.report.Name(change.YahooPlayerID)))
		return
	}
	days := b.windowDays()
	if len(change.Dates) > 0 {
		days = nil
		for _, d := range change.Dates {
			day := truncateDay(d)
			if day.Before(b.report.windowStart()) || day.After(b.report.WeekEnd) {
				result.Problems = append(result.Problems, fmt.Sprintf("%s: %s is not a day left in the week (%s to %s)", b.report.Name(change.YahooPlayerID),
					day.Format(dateLayout), b.report.windowStart().Format(dateLayout), b.report.WeekEnd.Format(dateLayout)))
				continue
			}
			days = append(days, day)
		}
	}
	for _, day := range days {
		if plan.actions[day] == nil {
			plan.actions[day] = map[int]lineupAction{}
		}
		if previous, ok := plan.actions[day][change.YahooPlayerID]; ok && previous != action {
			result.Problems = append(result.Problems, fmt.Sprintf("%s is both benched and started on %s", b.report.Name(change.YahooPlayerID), day.Format(dateLayout)))
		}
		plan.actions[day][change.YahooPlayerID] = action
	}
}

func (b scenarioBase) windowDays() []time.Time {
	var days []time.Time
	for day := b.report.windowStart(); !day.After(b.report.WeekEnd); day = day.AddDate(0, 0, 1) {
		days = append(days, day)
	}
	return days
}

// lineups sets each day's lineup of the scenario's roster with its
// benchings and forced starts, noting the ones the day cannot honor.
func (b scenarioBase) lineups(plan scenarioPlan, result *ScenarioResult) []Lineup {
	week := b.rem.weeks[0]
	var lineups []Lineup
	for _, day := range b.windowDays() {
		actions := plan.actions[day]
		value := b.rem.value(func(id int, v float64) float64 {
			switch actions[id] {
			case actionBench:
				return benchedValue
			case actionStart:
				return forcedStartValue
			}
			return v
		})
		roster := planner.RosterOnDay(week.Input.Roster, plan.claims, day)
		started := b.c.DayLineup(day, b.now, roster, week.Input.Games, value)
		lineups = append(lineups, Lineup{Date: day, Started: started})
		result.Notes = append(result.Notes, b.unhonored(day, actions, roster, started)...)
	}
	return lineups
}

// unhonored explains each lineup change of the day the lineup could not
// make, in Yahoo ID order.
func (b scenarioBase) unhonored(day time.Time, actions map[int]lineupAction, roster []planner.RosterPlayer, started []int) []string {
	ids := make([]int, 0, len(actions))
	for id := range actions {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var notes []string
	for _, id := range ids {
		name, date := b.report.Name(id), day.Format(dateLayout)
		inLineup := slices.Contains(started, id)
		player, onRoster := rosterPlayerOf(roster, id)
		hasGame := onRoster && gameOf(b.rem.weeks[0].Input.Games, day, player.NHLTeamID) != 0
		switch {
		case actions[id] == actionBench && inLineup:
			notes = append(notes, fmt.Sprintf("%s stays in the lineup on %s: locked in a starting seat by a game already started", name, date))
		case actions[id] == actionStart && inLineup:
		case actions[id] == actionStart && !onRoster:
			notes = append(notes, fmt.Sprintf("%s cannot start on %s: not on the roster yet (or dropped)", name, date))
		case actions[id] == actionStart && !hasGame:
			notes = append(notes, fmt.Sprintf("%s cannot start on %s: his club has no playable game", name, date))
		case actions[id] == actionStart:
			notes = append(notes, fmt.Sprintf("%s cannot start on %s: his status, a game already started or no free eligible seat keeps him out", name, date))
		}
	}
	return notes
}

func rosterPlayerOf(roster []planner.RosterPlayer, id int) (planner.RosterPlayer, bool) {
	for _, p := range roster {
		if p.YahooPlayerID == id {
			return p, true
		}
	}
	return planner.RosterPlayer{}, false
}

// goalieStartNotes gives, for each forced goalie start the lineup made, the
// share of draws in which his NHL club starts him: the fantasy start adds
// nothing in the others.
func (b scenarioBase) goalieStartNotes(in Input, plan scenarioPlan) []string {
	var notes []string
	for _, start := range in.Teams[0].Starts {
		if start.Kind != projection.PlayerKindGoalie || plan.actions[start.Date][start.YahooPlayerID] != actionStart {
			continue
		}
		lines, ok := in.Games[start.NHLPlayerID].Game(start.GameID)
		if !ok {
			continue
		}
		appeared := 0
		for _, l := range lines {
			if TotalsOf(projection.PlayerKindGoalie, l)[GoalieAppearances] > 0 {
				appeared++
			}
		}
		notes = append(notes, fmt.Sprintf("%s on %s: his NHL club starts him in %s of draws; the fantasy start adds nothing in the others",
			b.report.Name(start.YahooPlayerID), start.Date.Format(dateLayout), pct(float64(appeared)/float64(len(lines)))))
	}
	return notes
}

// redundantNotes names each lineup change the baseline already makes: a
// benched player the baseline starts on none of his days, a forced start
// the baseline makes on every one of them.
func (b scenarioBase) redundantNotes(s Scenario, plan scenarioPlan) []string {
	baseline := map[time.Time][]int{}
	for _, l := range b.report.Teams[0].Lineups {
		baseline[l.Date] = l.Started
	}
	var notes []string
	check := func(changes []LineupChange, action lineupAction, started bool, text string) {
		for _, change := range changes {
			days, same := 0, 0
			for day, actions := range plan.actions {
				if actions[change.YahooPlayerID] != action {
					continue
				}
				days++
				if slices.Contains(baseline[day], change.YahooPlayerID) == started {
					same++
				}
			}
			if days > 0 && same == days {
				notes = append(notes, b.report.Name(change.YahooPlayerID)+text)
			}
		}
	}
	check(s.Bench, actionBench, false, " does not start on those days in the baseline either: benching him changes nothing")
	check(s.Start, actionStart, true, " already starts on those days in the baseline")
	return notes
}
