package planner

import (
	"cmp"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/draft"
)

// dayLineup is the best lineup of one fantasy day for a roster.
type dayLineup struct {
	// started lists the players whose game counts: locked starters who can
	// play and the players placed in the free seats.
	started []int
	// slots are the started players' seats, in started's order.
	slots       []string
	assignments []draft.SlotAssignment
	value       float64
}

// bestDayLineup sets the lineup of maximum value: players locked in a
// starting seat keep it (and count when they can play), and the free seats
// take the set of remaining players with a game whose summed value is the
// largest among the sets the seats can hold. Seat-feasible player sets form
// a transversal matroid, so adding players by decreasing value while the
// set stays placeable is optimal. A player whose line is worth nothing or
// less stays on the bench.
func (c Constraints) bestDayLineup(day, now time.Time, roster []RosterPlayer, games map[int64]Game, value func(int) float64) dayLineup {
	sorted := c.sortDayPlayers(day, now, roster, games)
	var lineup dayLineup
	occupied := make(map[string]int)
	for _, player := range sorted.fixed {
		lineup.assignments = append(lineup.assignments, draft.SlotAssignment{
			Slot: player.Slot, Index: occupied[player.Slot], YahooPlayerID: player.YahooPlayerID,
		})
		occupied[player.Slot]++
		if player.Availability.CanPlay() {
			lineup.started = append(lineup.started, player.YahooPlayerID)
			lineup.slots = append(lineup.slots, player.Slot)
			lineup.value += value(player.YahooPlayerID)
		}
	}
	free := freeSlots(c.StartingSlots, occupied)
	var chosen []draft.RosterPlayer
	var placement draft.Feasibility
	for _, player := range byValue(sorted.candidates, value) {
		if value(player.YahooPlayerID) <= 0 {
			break
		}
		attempt := append(slices.Clone(chosen), draftPlayers([]RosterPlayer{player})...)
		if result := draft.CheckRoster(free, attempt); result.Feasible() {
			chosen, placement = attempt, result
		}
	}
	for _, assignment := range placement.Assignments {
		assignment.Index += occupied[assignment.Slot]
		lineup.assignments = append(lineup.assignments, assignment)
		lineup.started = append(lineup.started, assignment.YahooPlayerID)
		lineup.slots = append(lineup.slots, assignment.Slot)
		lineup.value += value(assignment.YahooPlayerID)
	}
	return lineup
}

// byValue orders players by decreasing value, then confirmed-healthy before
// uncertain, then Yahoo ID, so ties break the same way on every run.
func byValue(players []RosterPlayer, value func(int) float64) []RosterPlayer {
	ordered := slices.Clone(players)
	slices.SortStableFunc(ordered, func(a, b RosterPlayer) int {
		if order := cmp.Compare(value(b.YahooPlayerID), value(a.YahooPlayerID)); order != 0 {
			return order
		}
		if order := boolOrder(a.Availability.Uncertain()) - boolOrder(b.Availability.Uncertain()); order != 0 {
			return order
		}
		return cmp.Compare(a.YahooPlayerID, b.YahooPlayerID)
	})
	return ordered
}

// DayLineup returns the Yahoo IDs of the players whose games count in the
// maximum-value lineup of one fantasy day, as Optimize sets it: players
// locked in a starting seat by now keep it, and the free seats take the
// roster's players with a playable game on day whose summed value is the
// largest (a player worth nothing or less stays on the bench). value gives
// a player's worth on day by Yahoo ID; games may hold other days' games.
func (c Constraints) DayLineup(day, now time.Time, roster []RosterPlayer, games []Game, value func(yahooID int) float64) []int {
	day = truncateDay(day)
	return c.bestDayLineup(day, now, roster, gamesByTeam(day, games), value).started
}

// DayStart is one started player of a day and the starting slot he fills.
type DayStart struct {
	YahooPlayerID int
	Slot          string
}

// DayStarts is DayLineup with each started player's slot, for rules that
// count games by position (a rotisserie league's games limit).
func (c Constraints) DayStarts(day, now time.Time, roster []RosterPlayer, games []Game, value func(yahooID int) float64) []DayStart {
	day = truncateDay(day)
	lineup := c.bestDayLineup(day, now, roster, gamesByTeam(day, games), value)
	starts := make([]DayStart, len(lineup.started))
	for i, id := range lineup.started {
		starts[i] = DayStart{YahooPlayerID: id, Slot: lineup.slots[i]}
	}
	return starts
}
