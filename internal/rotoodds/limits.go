package rotoodds

// noLimit marks a position whose games are not limited.
const noLimit = -1

// positionLimits are the games limit of each starting position, in
// Rules.Starting's order, noLimit where none applies.
func (r Rules) positionLimits() []int64 {
	limits := make([]int64, len(r.Starting))
	for p, position := range r.Starting {
		limits[p] = noLimit
		if limit, ok := r.Limits[position]; ok {
			limits[p] = limit
		}
	}
	return limits
}

// position returns a slot's index in Rules.Starting, and false for a
// bench or reserve slot.
func (r Rules) position(slot string) (int, bool) {
	for p, position := range r.Starting {
		if position == slot {
			return p, true
		}
	}
	return 0, false
}

// usageOf maps per-position games to positions by name.
func (r Rules) usageOf(used []int64) map[string]int64 {
	out := make(map[string]int64, len(used))
	for p, games := range used {
		out[r.Starting[p]] = games
	}
	return out
}

// limitDay applies the games limits to one fantasy day of a team: start i
// fills position positions[i] and played games[i] games in it (a skater
// dressed, a goalie with time on ice: Yahoo counts a game from one second
// of playing time). A start counts when its position had games left at the
// start of the day, so every stat of the day the limit is reached counts
// (Yahoo: "Managers will receive credit for all stats earned at a position
// on the day the cap is reached"), and its games then use the position's
// games; count is called for it. It returns the games played at positions
// whose limit was reached before the day, which count nothing. open is
// scratch space of one flag per position.
func limitDay(limits, used []int64, open []bool, positions []int, games []int64, count func(i int)) (lost int64) {
	for p, limit := range limits {
		open[p] = limit == noLimit || used[p] < limit
	}
	for i, p := range positions {
		if !open[p] {
			lost += games[i]
			continue
		}
		count(i)
		used[p] += games[i]
	}
	return lost
}
