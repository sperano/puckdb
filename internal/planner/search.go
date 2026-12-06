package planner

import (
	"math/bits"
	"slices"
	"time"
)

// valueEpsilon is the gain a plan needs over the best so far to replace it;
// within it, values are equal and the plan with fewer adds wins, so
// floating-point noise never trades a plan for one with more adds.
const valueEpsilon = 1e-9

// noDrop marks a move that drops nobody.
const noDrop = -1

// move adds universe player add on day index day and drops universe player
// drop (noDrop for none).
type move struct {
	day, add, drop int
}

// search holds the universe (roster, then candidates) of one Optimize call.
type search struct {
	c          Constraints
	in         OptimizeInput
	days       []time.Time
	today      time.Time
	stats      []scoringStat
	refs       RatioReferences
	players    []RosterPlayer
	index      map[int]int
	lines      []playerLine
	projected  []bool
	values     []float64
	gamesByDay []map[int64]Game
	rosterMask uint64
	// candidates are universe indices, by decreasing optimistic gain.
	candidates []int
	// avail is each universe player's first day index; gainFrom[i][d] his
	// optimistic gain when added on day d or later.
	avail    []int
	gainFrom [][]float64
	maxAdds  int
	memo     []map[uint64]float64
	// playing[d] has the bit of every universe player whose club plays on
	// day d.
	playing []uint64
	// reserveMask has the bit of every player in an IR, IR+ or NA slot.
	reserveMask uint64
	// availableBy[d] has the bit of every candidate who can start by day d.
	availableBy []uint64
	// candidateMask has the bit of every candidate.
	candidateMask uint64

	unprojected []int
	skipped     []string
	best        []move
	bestValue   float64
}

func newSearch(c Constraints, in OptimizeInput, days []time.Time, stats []scoringStat) (*search, error) {
	s := &search{
		c: c, in: in, days: days, today: c.FantasyDay(in.Starts.Now), stats: stats,
		refs: referencesOf(usableLines(stats, in.Projections, in.SeasonGames)), memo: make([]map[uint64]float64, len(days)),
		index: make(map[int]int),
	}
	for i, day := range days {
		s.gamesByDay = append(s.gamesByDay, gamesByTeam(day, in.Starts.Games))
		s.memo[i] = make(map[uint64]float64)
	}
	for _, player := range in.Starts.Roster {
		if !s.addPlayer(player, 0) {
			s.unprojected = append(s.unprojected, player.YahooPlayerID)
		}
		s.rosterMask |= 1 << (len(s.players) - 1)
	}
	if err := s.addCandidates(in.Candidates); err != nil {
		return nil, err
	}
	s.indexMasks()
	s.maxAdds = in.MaxAdds
	if in.Budget.Limited {
		s.maxAdds = min(s.maxAdds, in.Budget.Remaining)
	}
	return s, nil
}

// indexMasks sets the bitmasks of the players who play each day and of
// those in reserve slots.
func (s *search) indexMasks() {
	s.playing = make([]uint64, len(s.days))
	s.availableBy = make([]uint64, len(s.days))
	for _, i := range s.candidates {
		s.candidateMask |= 1 << i
		for d := s.avail[i]; d < len(s.days); d++ {
			s.availableBy[d] |= 1 << i
		}
	}
	for i, player := range s.players {
		if isReserve(player.Slot) {
			s.reserveMask |= 1 << i
		}
		for d := range s.days {
			if s.hasGame(player, d) {
				s.playing[d] |= 1 << i
			}
		}
	}
}

// addPlayer adds a player to the universe with his line, and reports
// whether his projection is usable.
func (s *search) addPlayer(player RosterPlayer, avail int) bool {
	var line playerLine
	usable := false
	if projection, ok := s.in.Projections[player.YahooPlayerID]; ok {
		var err error
		line, err = lineFor(s.stats, projection, s.in.SeasonGames)
		usable = err == nil
	}
	value := 0.0
	if usable {
		value = lineValue(s.stats, s.in.Weights, line, s.refs)
	}
	s.index[player.YahooPlayerID] = len(s.players)
	s.players = append(s.players, player)
	s.lines = append(s.lines, line)
	s.projected = append(s.projected, usable)
	s.values = append(s.values, value)
	s.avail = append(s.avail, avail)
	s.gainFrom = append(s.gainFrom, s.optimisticGains(player, value, avail))
	return usable
}

// optimisticGains bounds what adding a player on day d or later can add to
// the window's lineups: his positive value on each of his game days from
// then on, since a start adds at most its own value to a day's best lineup.
func (s *search) optimisticGains(player RosterPlayer, value float64, avail int) []float64 {
	gains := make([]float64, len(s.days)+1)
	positive := max(value, 0)
	for d := len(s.days) - 1; d >= 0; d-- {
		gains[d] = gains[d+1]
		if d >= avail && s.hasGame(player, d) {
			gains[d] += positive
		}
	}
	return gains
}

func (s *search) hasGame(player RosterPlayer, d int) bool {
	if player.NHLTeamID == 0 {
		return false
	}
	_, ok := s.gamesByDay[d][player.NHLTeamID]
	return ok
}

// run explores every canonical move sequence within the add bound, with
// branch and bound, and returns the best one (nil when no move helps).
func (s *search) run() []move {
	s.bestValue = s.planValue(nil)
	if s.maxAdds > 0 {
		s.extend(nil, s.rosterMask, 0, s.bestValue)
	}
	return s.best
}

// extend tries every next move after moves. Sequences are canonical: moves
// sorted by day, then candidate, since moves on one day commute. A move's
// legality depends on the active count, which no move lowers, so a count
// that holds after both moves holds after either; on whether the dropped
// player's game started, which depends on the day alone; and on whether he
// was added that day, which refuses him in either order (before his add he
// is not on the roster to drop).
func (s *search) extend(moves []move, current, added uint64, value float64) {
	if len(moves) == s.maxAdds || !s.improves(s.bound(moves, current, added, value), len(moves)+1) {
		return
	}
	lastDay, lastAdd := 0, -1
	if n := len(moves); n > 0 {
		lastDay, lastAdd = moves[n-1].day, moves[n-1].add
	}
	for _, candidate := range s.candidates {
		if added&(1<<candidate) != 0 {
			continue
		}
		for _, d := range s.moveDays(candidate) {
			if d < lastDay || d == lastDay && candidate <= lastAdd {
				continue
			}
			for _, drop := range s.drops(current, moves, d, candidate) {
				next := append(slices.Clone(moves), move{day: d, add: candidate, drop: drop})
				nextValue := s.planValue(next)
				if s.improves(nextValue, len(next)) {
					s.bestValue, s.best = nextValue, next
				}
				s.extend(next, apply(current, next[len(next)-1]), added|1<<candidate, nextValue)
			}
		}
	}
}

// improves reports whether a plan of value and adds, or any extension
// bounded by value with at least adds adds, beats the best so far: a
// higher value, or the same value with fewer adds.
func (s *search) improves(value float64, adds int) bool {
	return value > s.bestValue+valueEpsilon || value > s.bestValue-valueEpsilon && adds < len(s.best)
}

// moveDays are the days worth adding a candidate on: his game days from his
// first available day, and the window's last day. Moving an add later, to
// his next game day or, with none left, to the last day, never lowers a
// plan's value: he gains no start in between and the dropped player keeps
// his. When a later move drops him before that day, he gave nothing, and
// that move alone, dropping the first move's drop instead, is worth as
// much with one add fewer.
func (s *search) moveDays(candidate int) []int {
	last := len(s.days) - 1
	var days []int
	for d := s.avail[candidate]; d < last; d++ {
		if s.hasGame(s.players[candidate], d) {
			days = append(days, d)
		}
	}
	return append(days, last)
}

// drops lists the legal drops of a move adding candidate on day d: nobody,
// or a player on the roster who was not added that same day and whose game
// has not started when d is today, as long as the active roster (starting
// and bench seats) stays within its size afterwards.
func (s *search) drops(current uint64, moves []move, d, candidate int) []int {
	var drops []int
	if s.activeCount(current|1<<candidate) <= s.c.ActiveRosterSize() {
		drops = append(drops, noDrop)
	}
	for i := range s.players {
		if current&(1<<i) == 0 || addedOn(moves, i, d) || s.lockedToday(i, d) {
			continue
		}
		if s.activeCount((current|1<<candidate)&^(1<<i)) <= s.c.ActiveRosterSize() {
			drops = append(drops, i)
		}
	}
	return drops
}

func addedOn(moves []move, player, d int) bool {
	return slices.ContainsFunc(moves, func(m move) bool { return m.add == player && m.day == d })
}

// lockedToday reports whether player's game of day d started already: a
// locked player cannot be dropped that day.
func (s *search) lockedToday(player, d int) bool {
	if !s.days[d].Equal(s.today) {
		return false
	}
	game, ok := s.gamesByDay[d][s.players[player].NHLTeamID]
	return ok && s.players[player].NHLTeamID != 0 && gameLocked(game, s.days[d], s.today, s.in.Starts.Now)
}

func (s *search) activeCount(mask uint64) int {
	return bits.OnesCount64(mask &^ s.reserveMask)
}

func apply(mask uint64, m move) uint64 {
	mask |= 1 << m.add
	if m.drop != noDrop {
		mask &^= 1 << m.drop
	}
	return mask
}

// dayMasks returns the roster of every day after moves, sorted by day.
func (s *search) dayMasks(moves []move) []uint64 {
	masks := make([]uint64, len(s.days))
	current := s.rosterMask
	next := 0
	for d := range s.days {
		for next < len(moves) && moves[next].day == d {
			current = apply(current, moves[next])
			next++
		}
		masks[d] = current
	}
	return masks
}

// planValue is the plan's objective: each day's best lineup value plus the
// carry value of the final roster.
func (s *search) planValue(moves []move) float64 {
	masks := s.dayMasks(moves)
	value := 0.0
	for d, mask := range masks {
		value += s.dayValue(d, mask)
	}
	return value + s.carryValue(masks[len(masks)-1])
}

func (s *search) carryValue(mask uint64) float64 {
	value := 0.0
	for i := range s.players {
		if mask&(1<<i) != 0 {
			value += s.values[i]
		}
	}
	return s.in.CarryGames * value
}

// dayValue memoizes a day's best lineup value by the roster players who
// have a game that day, the only ones a lineup depends on.
func (s *search) dayValue(d int, mask uint64) float64 {
	mask &= s.playing[d]
	if value, ok := s.memo[d][mask]; ok {
		return value
	}
	value := s.lineup(d, mask).value
	s.memo[d][mask] = value
	return value
}

func (s *search) lineup(d int, mask uint64) dayLineup {
	return s.c.bestDayLineup(s.days[d], s.in.Starts.Now, s.rosterOf(mask), s.gamesByDay[d], s.valueOf)
}

func (s *search) rosterOf(mask uint64) []RosterPlayer {
	roster := make([]RosterPlayer, 0, bits.OnesCount64(mask))
	for i := range s.players {
		if mask&(1<<i) != 0 {
			roster = append(roster, s.players[i])
		}
	}
	return roster
}

// valueOf is the per-game value of a player by Yahoo ID.
func (s *search) valueOf(yahooID int) float64 {
	if i, ok := s.index[yahooID]; ok {
		return s.values[i]
	}
	return 0
}
