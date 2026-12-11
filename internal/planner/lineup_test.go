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
