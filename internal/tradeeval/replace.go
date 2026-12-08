package tradeeval

import (
	"cmp"
	"slices"

	"github.com/sperano/puckdb/internal/trade"
)

// minReplacementGain is the expected lineup value below which adding a
// replacement is not worth an add.
const minReplacementGain = 1e-9

// scoredReplacement is a candidate with his own expected value: the sum of
// his positive per-game values from his join day to the horizon's end.
type scoredReplacement struct {
	trade.Replacement
	alone float64
}

// chooseReplacements fills the team's allowed adds, one at a time, with the
// shortlisted replacement adding the most expected lineup value to its
// after rosters, stopping when none adds any.
func (e *evaluator) chooseReplacements(t *team) {
	if t.scenario.AddsAllowed == 0 {
		return
	}
	shortlist := e.shortlist(t.scenario.ReplacementCandidates)
	t.considered = len(shortlist)
	base := e.afterValue(t, nil)
	for len(t.added) < t.scenario.AddsAllowed {
		best, bestValue := -1, base
		for k, candidate := range shortlist {
			if e.chosen(t, candidate.Player.YahooPlayerID) {
				continue
			}
			with := append(slices.Clone(t.added), ChosenReplacement{Replacement: candidate.Replacement})
			if v := e.afterValue(t, with); v > bestValue+minReplacementGain {
				best, bestValue = k, v
			}
		}
		if best < 0 {
			return
		}
		t.added = append(t.added, ChosenReplacement{Replacement: shortlist[best].Replacement, ExpectedGain: bestValue - base})
		base = bestValue
	}
}

func (e *evaluator) chosen(t *team, yahooID int) bool {
	return slices.ContainsFunc(t.added, func(r ChosenReplacement) bool { return r.Player.YahooPlayerID == yahooID })
}

// shortlist keeps the forecast candidates worth something alone: the
// ReplacementShortlist best, and as many again among those filling a
// starting slot left unfilled, best first, ties by Yahoo ID.
func (e *evaluator) shortlist(candidates []trade.Replacement) []scoredReplacement {
	var scored []scoredReplacement
	for _, c := range candidates {
		if _, ok := e.forecastOf(c.Player.YahooPlayerID); !ok {
			continue
		}
		s := scoredReplacement{Replacement: c}
		for _, day := range e.days {
			if !day.Before(c.JoinDay) {
				s.alone += max(e.game(c.Player, day).value, 0)
			}
		}
		if s.alone > 0 {
			scored = append(scored, s)
		}
	}
	slices.SortStableFunc(scored, func(a, b scoredReplacement) int {
		return cmp.Or(cmp.Compare(b.alone, a.alone), cmp.Compare(a.Player.YahooPlayerID, b.Player.YahooPlayerID))
	})
	out := slices.Clone(scored[:min(len(scored), ReplacementShortlist)])
	fillers := 0
	for _, s := range scored[len(out):] {
		if fillers == ReplacementShortlist {
			break
		}
		if len(s.Fills) > 0 {
			out = append(out, s)
			fillers++
		}
	}
	return out
}
