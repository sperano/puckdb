package planner

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestDayLineupStartsTheBestPlacementOfTheDay(t *testing.T) {
	c := smallConstraints(t)
	d := day(12, 7)
	values := map[int]float64{1: 3, 2: 2.5, 3: 0.1}
	roster := []RosterPlayer{skater(1, "BN", "C", "LW"), skater(3, "LW", "LW"), skater(2, "C", "C")}
	games := append(gamesFor(d, eveningUTCHour, 1, 2, 3), gamesFor(d.AddDate(0, 0, 1), eveningUTCHour, 3)...)

	got := c.DayLineup(d.Add(3*time.Hour), morning, roster, games, func(id int) float64 { return values[id] })

	assert.ElementsMatch(t, []int{1, 2}, got, "the C/LW moves to LW for the better C; the next day's game is not this day's")
	assert.Empty(t, c.DayLineup(d.AddDate(0, 0, 2), morning, roster, games, func(id int) float64 { return values[id] }),
		"no game, no start")
}

func TestDayLineupIgnoresGamesOfOtherDays(t *testing.T) {
	c := smallConstraints(t)
	d := day(12, 7)
	values := map[int]float64{1: 1, 2: 1, 3: 10}
	roster := []RosterPlayer{skater(1, "C", "C"), skater(2, "LW", "LW"), skater(3, "BN", "LW")}
	games := append(gamesFor(d, eveningUTCHour, 1, 2), gamesFor(d.AddDate(0, 0, 1), eveningUTCHour, 3)...)

	got := c.DayLineup(d.Add(3*time.Hour), morning, roster, games, func(id int) float64 { return values[id] })

	assert.ElementsMatch(t, []int{1, 2}, got, "the best LW plays only the next day")
}

func TestDayStartsNamesEachStartersSlot(t *testing.T) {
	c := smallConstraints(t)
	d := day(12, 7)
	values := map[int]float64{1: 3, 2: 2.5, 3: 0.1, 4: 1}
	value := func(id int) float64 { return values[id] }
	roster := []RosterPlayer{skater(1, "BN", "C", "LW"), skater(3, "LW", "LW"), skater(2, "C", "C"), skater(4, "LW", "LW")}
	games := append(gamesFor(d, 19, 4), gamesFor(d, eveningUTCHour, 1, 2, 3)...)
	locked := d.Add(20 * time.Hour)

	got := c.DayStarts(d, locked, roster, games, value)

	assert.ElementsMatch(t, []DayStart{{YahooPlayerID: 4, Slot: "LW"}, {YahooPlayerID: 1, Slot: "C"}}, got,
		"the locked LW keeps his seat, so the best player, the C/LW, takes the free C seat")
	ids := make([]int, len(got))
	for i, s := range got {
		ids[i] = s.YahooPlayerID
	}
	assert.Equal(t, c.DayLineup(d, locked, roster, games, value), ids, "the same starters as DayLineup, in its order")
}
