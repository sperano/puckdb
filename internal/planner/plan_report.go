package planner

import (
	"fmt"
	"strings"

	"github.com/sperano/puckdb/internal/projection"
)

// evaluated is a plan's daily lineups and each player's started days.
type evaluated struct {
	days      []PlanDay
	startedOn map[int][]int // universe index -> day indices started
	starts    int
	value     float64
	finalMask uint64
}

func (s *search) evaluate(moves []move) evaluated {
	masks := s.dayMasks(moves)
	e := evaluated{startedOn: make(map[int][]int), finalMask: masks[len(masks)-1]}
	for d, mask := range masks {
		lineup := s.lineup(d, mask)
		e.days = append(e.days, PlanDay{
			Date: s.days[d], Started: lineup.started, Assignments: lineup.assignments, Value: lineup.value,
		})
		for _, id := range lineup.started {
			i := s.index[id]
			e.startedOn[i] = append(e.startedOn[i], d)
		}
		e.starts += len(lineup.started)
		e.value += lineup.value
	}
	e.value += s.carryValue(e.finalMask)
	return e
}

// plan builds the full report of a move sequence.
func (s *search) plan(moves []move) Plan {
	e := s.evaluate(moves)
	plan := Plan{Value: e.value, Starts: e.starts, Days: e.days}
	sums := make(map[projection.Stat]float64)
	for i := range s.players {
		started := e.startedOn[i]
		s.addLine(sums, i, len(started))
		if s.lines[i].kind == projection.PlayerKindGoalie && s.projected[i] {
			plan.GoalieStarts += len(started)
		}
	}
	plan.Totals = s.categoryTotals(sums)
	for k, m := range moves {
		plan.Moves = append(plan.Moves, s.plannedMove(moves[:k], m, e))
	}
	return plan
}

// plannedMove reports one move: what the added player starts in the plan,
// and what the dropped one would have started in the plan made of the
// moves before it.
func (s *search) plannedMove(before []move, m move, e evaluated) PlannedMove {
	added := s.players[m.add]
	planned := PlannedMove{Day: s.days[m.day], AddYahooPlayerID: added.YahooPlayerID}
	planned.AddedStarts = len(e.startedOn[m.add])
	planned.AddedTotals = s.playerTotals(m.add, planned.AddedStarts)
	if m.drop == noDrop {
		return planned
	}
	planned.DropYahooPlayerID = s.players[m.drop].YahooPlayerID
	without := s.evaluate(before)
	starts := 0
	for _, d := range without.startedOn[m.drop] {
		if d >= m.day {
			starts++
		}
	}
	planned.DropCost = DropCost{
		Starts: starts, Totals: s.playerTotals(m.drop, starts),
		WindowValue: float64(starts) * s.values[m.drop], CarryValue: s.in.CarryGames * s.values[m.drop],
	}
	return planned
}

func (s *search) playerTotals(i, games int) []CategoryTotal {
	sums := make(map[projection.Stat]float64)
	s.addLine(sums, i, games)
	return s.categoryTotals(sums)
}

// addLine adds games of player i's per-game line to sums; an unprojected
// player adds nothing.
func (s *search) addLine(sums map[projection.Stat]float64, i, games int) {
	if !s.projected[i] {
		return
	}
	for stat, perGame := range s.lines[i].perGame {
		sums[stat] += perGame * float64(games)
	}
}

// categoryTotals turns component sums into category totals: a counting
// category is its sum, a ratio category its ratio of sums.
func (s *search) categoryTotals(sums map[projection.Stat]float64) []CategoryTotal {
	totals := make([]CategoryTotal, 0, len(s.stats))
	for _, stat := range s.stats {
		total := CategoryTotal{StatID: stat.StatID, Abbr: stat.Abbr, Direction: stat.Direction, Defined: true}
		switch stat.stat {
		case projection.StatSavePercentage:
			total.Value, total.Defined = ratio(sums[projection.StatSaves], sums[projection.StatShotsAgainst], 1)
		case projection.StatGoalsAgainstAvg:
			total.Value, total.Defined = ratio(sums[projection.StatGoalsAgainst], sums[projection.StatTOISeconds], secondsPerHour)
		default:
			total.Value = sums[stat.stat]
		}
		totals = append(totals, total)
	}
	return totals
}

func ratio(numerator, denominator, scale float64) (float64, bool) {
	if denominator <= 0 {
		return 0, false
	}
	return numerator * scale / denominator, true
}

func deltas(baseline, plan []CategoryTotal) []CategoryDelta {
	out := make([]CategoryDelta, 0, len(baseline))
	for i, base := range baseline {
		delta := CategoryDelta{
			StatID: base.StatID, Abbr: base.Abbr, Direction: base.Direction,
			Baseline: base.Value, Plan: plan[i].Value, Defined: base.Defined && plan[i].Defined,
		}
		if delta.Defined {
			delta.Delta = delta.Plan - delta.Baseline
		}
		out = append(out, delta)
	}
	return out
}

// Assumptions every OptimizeResult carries.
var optimizeAssumptions = []string{
	"a start counts the full per-game line whatever the player's status: day-to-day and unknown statuses are not discounted",
	"each day's lineup maximizes the weighted value; a player whose line is worth nothing or less stays on the bench",
	"an added player joins the bench on his move day and can start that day only if his game has not started; a player whose game started today cannot be dropped today",
	"a candidate is added at most once in the window and a dropped player is not added back",
	"players in IR, IR+ or NA slots stay there unless a move drops them: moves into or out of reserve slots are not planned",
}

func (s *search) assumptions() []string {
	out := []string{fmt.Sprintf("a player's expected line for one game of his club is his projected season total divided by the %g club games the projection spreads it over, so projected missed games and a goalie's start share lower it", s.in.SeasonGames)}
	out = append(out, optimizeAssumptions...)
	out = append(out, s.ratioAssumptions()...)
	out = append(out, fmt.Sprintf("the roster at the window's end is credited %g more club games of each player's per-game value", s.in.CarryGames))
	switch {
	case !s.in.Budget.Limited:
		out = append(out, fmt.Sprintf("the league states no add limit (%s): only the search bound of %d adds applies",
			strings.Join(s.in.Budget.Unstated, ", "), s.maxAdds))
	case len(s.in.Budget.Unstated) > 0:
		out = append(out, fmt.Sprintf("the add budget of %d is an upper bound: the league does not state %s",
			s.in.Budget.Remaining, strings.Join(s.in.Budget.Unstated, ", ")))
	}
	if s.c.MinGoalieGames.Stated {
		out = append(out, fmt.Sprintf("the league's minimum of %d goalie games is not enforced: compare GoalieStarts", s.c.MinGoalieGames.Value))
	}
	return out
}

// ratioAssumptions explain how each ratio category the league scores is
// valued, or that it adds nothing without a reference.
func (s *search) ratioAssumptions() []string {
	var out []string
	for _, stat := range s.stats {
		switch {
		case stat.stat == projection.StatSavePercentage && s.refs.SavePercentageKnown:
			out = append(out, fmt.Sprintf("%s values a start by the saves above a %.4f save percentage (the input's projected goalies)",
				stat.Abbr, s.refs.SavePercentage))
		case stat.stat == projection.StatSavePercentage:
			out = append(out, fmt.Sprintf("no projected goalie faces a shot: %s adds nothing to a plan's value", stat.Abbr))
		case stat.stat == projection.StatGoalsAgainstAvg && s.refs.GoalsAgainstAverageKnown:
			out = append(out, fmt.Sprintf("%s values a start by the goals below a %.3f goals-against average (the input's projected goalies)",
				stat.Abbr, s.refs.GoalsAgainstAverage))
		case stat.stat == projection.StatGoalsAgainstAvg:
			out = append(out, fmt.Sprintf("no projected goalie plays a minute: %s adds nothing to a plan's value", stat.Abbr))
		}
	}
	return out
}

// projectionNotes flags the projections behind the moves' players that are
// less reliable than a full internal history.
func (s *search) projectionNotes(moves []move) []string {
	var notes []string
	seen := make(map[int]bool)
	for _, m := range moves {
		for _, i := range []int{m.add, m.drop} {
			if i == noDrop || seen[i] {
				continue
			}
			seen[i] = true
			notes = append(notes, s.projectionNote(i)...)
		}
	}
	return notes
}

func (s *search) projectionNote(i int) []string {
	player := s.players[i]
	p, ok := s.in.Projections[player.YahooPlayerID]
	if !ok {
		return []string{fmt.Sprintf("Yahoo %d has no projection: valued at nothing", player.YahooPlayerID)}
	}
	var notes []string
	if p.InsufficientHistory {
		notes = append(notes, fmt.Sprintf("Yahoo %d projection rests on %d games of history, short of the model's minimum", player.YahooPlayerID, p.HistoryGames))
	}
	if p.Source != "" && p.Source != projection.SourceInternal {
		notes = append(notes, fmt.Sprintf("Yahoo %d projection comes from the %s source", player.YahooPlayerID, p.Source))
	}
	if len(p.MissingStats) > 0 {
		missing := make([]string, 0, len(p.MissingStats))
		for _, stat := range p.MissingStats {
			missing = append(missing, string(stat))
		}
		notes = append(notes, fmt.Sprintf("Yahoo %d projection lacks %s", player.YahooPlayerID, strings.Join(missing, ", ")))
	}
	return notes
}
