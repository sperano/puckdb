package planner

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
)

// The brute force below shares no code with the optimizer: it tries every
// seat assignment of every day and every ordered move sequence on any day,
// so it checks the optimizer's lineup matroid greedy, its game-day-only
// move days, its canonical move order and its pruning bound.

type bruteMove struct {
	day  int
	add  Candidate
	drop int // Yahoo ID, 0 for none
}

type bruteCase struct {
	c          Constraints
	days       []time.Time
	roster     []RosterPlayer
	candidates []Candidate
	plays      map[int][]bool // club -> plays on each day
	values     map[int]float64
	carry      float64
	maxAdds    int
}

// dayValue tries every placement of the day's players with a game.
func (b bruteCase) dayValue(d int, roster []RosterPlayer) float64 {
	var seats []string
	for _, slot := range b.c.StartingSlots {
		for range slot.Count {
			seats = append(seats, slot.Position)
		}
	}
	var players []RosterPlayer
	for _, p := range roster {
		if b.plays[int(p.NHLTeamID)][d] && p.Availability.CanPlay() && !isReserve(p.Slot) {
			players = append(players, p)
		}
	}
	used := make([]bool, len(seats))
	var best func(i int) float64
	best = func(i int) float64 {
		if i == len(players) {
			return 0
		}
		top := best(i + 1)
		for s, seat := range seats {
			if !used[s] && draft.SlotAccepts(seat, players[i].EligiblePositions) {
				used[s] = true
				top = max(top, b.values[players[i].YahooPlayerID]+best(i+1))
				used[s] = false
			}
		}
		return top
	}
	return best(0)
}

// value applies the moves in day order (listing order within a day) and
// returns the plan value, or false when a move is illegal.
func (b bruteCase) value(moves []bruteMove) (float64, bool) {
	ordered := slices.Clone(moves)
	slices.SortStableFunc(ordered, func(x, y bruteMove) int { return x.day - y.day })
	roster := slices.Clone(b.roster)
	total, next := 0.0, 0
	for d := range b.days {
		for ; next < len(ordered) && ordered[next].day == d; next++ {
			var ok bool
			if roster, ok = b.applyMove(roster, ordered[:next], ordered[next]); !ok {
				return 0, false
			}
		}
		total += b.dayValue(d, roster)
	}
	for _, p := range roster {
		total += b.carry * b.values[p.YahooPlayerID]
	}
	return total, true
}

func (b bruteCase) applyMove(roster []RosterPlayer, before []bruteMove, m bruteMove) ([]RosterPlayer, bool) {
	onRoster := func(id int) bool {
		return slices.ContainsFunc(roster, func(p RosterPlayer) bool { return p.YahooPlayerID == id })
	}
	sameDayAdd := slices.ContainsFunc(before, func(o bruteMove) bool { return o.day == m.day && o.add.Player.YahooPlayerID == m.drop })
	if onRoster(m.add.Player.YahooPlayerID) || m.drop != 0 && (!onRoster(m.drop) || sameDayAdd) {
		return nil, false
	}
	added := m.add.Player
	added.Slot = draft.SlotBench
	roster = append(slices.DeleteFunc(slices.Clone(roster), func(p RosterPlayer) bool { return p.YahooPlayerID == m.drop }), added)
	active := 0
	for _, p := range roster {
		if !isReserve(p.Slot) {
			active++
		}
	}
	return roster, active <= b.c.ActiveRosterSize()
}

// best tries every sequence of distinct candidates, days and drops, and
// returns the best value and the fewest adds reaching it.
func (b bruteCase) best() (float64, int) {
	top, _ := b.value(nil)
	adds := 0
	var walk func(moves []bruteMove)
	walk = func(moves []bruteMove) {
		if len(moves) == b.maxAdds {
			return
		}
		for _, candidate := range b.candidates {
			if slices.ContainsFunc(moves, func(m bruteMove) bool { return m.add.Player.YahooPlayerID == candidate.Player.YahooPlayerID }) {
				continue
			}
			for d, dayDate := range b.days {
				if dayDate.Before(candidate.AvailableFrom) {
					continue
				}
				for _, drop := range b.dropChoices(moves) {
					next := append(slices.Clone(moves), bruteMove{day: d, add: candidate, drop: drop})
					if v, ok := b.value(next); ok {
						if v > top+valueEpsilon || v > top-valueEpsilon && len(next) < adds {
							top, adds = v, len(next)
						}
						walk(next)
					}
				}
			}
		}
	}
	walk(nil)
	return top, adds
}

func (b bruteCase) dropChoices(moves []bruteMove) []int {
	drops := []int{0}
	for _, p := range b.roster {
		drops = append(drops, p.YahooPlayerID)
	}
	for _, m := range moves {
		drops = append(drops, m.add.Player.YahooPlayerID)
	}
	return drops
}

// exhaustiveCase builds one small scenario from n: three roster players
// (one of them may sit in IR), three candidates (one on waivers until the
// second day), schedules and values varying with n.
func exhaustiveCase(t *testing.T, n int) (bruteCase, OptimizeInput) {
	c := smallConstraints(t)
	days := []time.Time{day(12, 7), day(12, 8), day(12, 9), day(12, 10)}
	positions := [][]string{{"C"}, {"LW"}, {"C", "LW"}}
	b := bruteCase{c: c, days: days, plays: map[int][]bool{}, values: map[int]float64{}, carry: float64(n%3) * 0.5, maxAdds: 2 + n%2}
	projections := map[int]projection.PlayerProjection{}
	var games []Game
	for id := 1; id <= 6; id++ {
		b.plays[id] = make([]bool, len(days))
		for d := range days {
			if (n*7+id*3+d*5)%4 != 0 {
				b.plays[id][d] = true
				games = append(games, gameAt(id, days[d], eveningUTCHour))
			}
		}
		goals := float64((n*5+id*11)%7) / 2
		projections[id] = skaterProjection(perGame(goals), 0)
		b.values[id] = goals
	}
	for id := 1; id <= 3; id++ {
		slot := []string{"C", "LW", "BN"}[id-1]
		if id == 3 && n%4 == 0 {
			slot = "IR"
		}
		b.roster = append(b.roster, skater(id, slot, positions[(id+n)%3]...))
	}
	for id := 4; id <= 6; id++ {
		from := days[0]
		if id == 6 {
			from = days[1]
		}
		b.candidates = append(b.candidates, freeAgent(id, from, positions[(id*2+n)%3]...))
	}
	in := optimizeInput(b.roster, games, b.candidates, projections)
	in.CarryGames, in.MaxAdds = b.carry, b.maxAdds
	return b, in
}

const exhaustiveCases = 48

func TestOptimizeMatchesExhaustiveSearchOnSmallCases(t *testing.T) {
	for n := range exhaustiveCases {
		t.Run(fmt.Sprintf("case %d", n), func(t *testing.T) {
			b, in := exhaustiveCase(t, n)

			got, err := Optimize(b.c, in)
			require.NoError(t, err)

			bestValue, fewestAdds := b.best()
			assert.InDelta(t, bestValue, got.Best.Value, valueEpsilon)
			assert.Equal(t, fewestAdds, got.AddsUsed, "the best value with the fewest adds")
			baseline, ok := b.value(nil)
			require.True(t, ok)
			assert.InDelta(t, baseline, got.Baseline.Value, valueEpsilon)
			var moves []bruteMove
			for _, m := range got.Best.Moves {
				d := slices.IndexFunc(b.days, func(x time.Time) bool { return x.Equal(m.Day) })
				k := slices.IndexFunc(b.candidates, func(x Candidate) bool { return x.Player.YahooPlayerID == m.AddYahooPlayerID })
				moves = append(moves, bruteMove{day: d, add: b.candidates[k], drop: m.DropYahooPlayerID})
			}
			replayed, legal := b.value(moves)
			assert.True(t, legal, "the best plan's moves are legal")
			assert.InDelta(t, replayed, got.Best.Value, valueEpsilon, "the best plan's value is its moves' value")
		})
	}
}
