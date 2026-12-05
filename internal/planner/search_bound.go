package planner

import (
	"cmp"
	"slices"
)

// bound is an upper bound of any extension of moves. Moves come on the
// last move's day or later, so only those days can change. Adds never lower
// a day's best lineup and drops never raise it, so a day gains at most what
// adding every candidate still unused (and available by then) would give;
// and each add gains at most its player's value on his game days (a start
// adds at most its own value to a day's best lineup). The final roster's
// carry gains at most each add's positive value, less the cheapest player
// a drop could remove for every add past the open active seats, or plus
// that player's negative value for an add whose drop is optional.
func (s *search) bound(moves []move, current, added uint64, value float64) float64 {
	from := 0
	if n := len(moves); n > 0 {
		from = moves[n-1].day
	}
	remaining := s.maxAdds - len(moves)
	var gains, carries []float64
	cheapest := 0.0
	first := true
	for i := range s.players {
		unused := added&(1<<i) == 0 && s.isCandidate(i)
		if unused {
			gains = append(gains, s.gainFrom[i][from])
			carries = append(carries, max(s.values[i], 0))
		}
		if unused || current&(1<<i) != 0 {
			cheapest = s.lowest(cheapest, s.values[i], first)
			first = false
		}
	}
	window := min(sumTop(gains, remaining), s.allAddedGain(moves, added, from))
	open := max(s.c.ActiveRosterSize()-s.activeCount(current), 0)
	return value + window + s.in.CarryGames*carryBound(carries, remaining, open, cheapest)
}

func (s *search) isCandidate(i int) bool {
	return s.candidateMask&(1<<i) != 0
}

func (s *search) lowest(current, value float64, first bool) float64 {
	if first {
		return value
	}
	return min(current, value)
}

// allAddedGain sums, over the days from from, the lineup value gained by
// adding to that day's roster every unused candidate available by then.
func (s *search) allAddedGain(moves []move, added uint64, from int) float64 {
	masks := s.dayMasks(moves)
	gain := 0.0
	for d := from; d < len(s.days); d++ {
		all := masks[d] | s.availableBy[d]&^added
		gain += s.dayValue(d, all) - s.dayValue(d, masks[d])
	}
	return gain
}

// carryBound is the most k <= remaining adds can raise the carry value,
// per carry game: the k largest add values, less cheapest for each add
// that needs a drop because the open seats are taken. An add within the
// open seats may still drop a player, which raises the carry when he is
// worth less than nothing, so it gains up to -cheapest more.
func carryBound(values []float64, remaining, open int, cheapest float64) float64 {
	slices.SortFunc(values, func(a, b float64) int { return cmp.Compare(b, a) })
	best, sum := 0.0, 0.0
	for k := 1; k <= remaining && k <= len(values); k++ {
		sum += values[k-1]
		if k > open {
			sum -= cheapest
		} else {
			sum += max(-cheapest, 0)
		}
		best = max(best, sum)
	}
	return best
}

func sumTop(values []float64, n int) float64 {
	slices.SortFunc(values, func(a, b float64) int { return cmp.Compare(b, a) })
	sum := 0.0
	for i := 0; i < n && i < len(values); i++ {
		sum += values[i]
	}
	return sum
}
