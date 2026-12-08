package trade

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/planner"
)

func TestBuildListsReplacementsForAnOpenedSeat(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{9, 10}
	in.Sides[1].Sends = []int{26, 27}
	in.Games = gamesOn([]int{40, 41, 42}, day(12, 10), day(12, 12))
	in.Games = append(in.Games, gamesOn([]int{43, 47, 48}, day(12, 12))...)
	in.Replacements = []planner.Candidate{
		{Player: player(40, "", "C"), AvailableFrom: day(12, 7)},
		{Player: player(41, "", "G"), AvailableFrom: day(12, 11)},
		{Player: player(42, "", "C"), AvailableFrom: day(12, 11)},
		{Player: player(43, "", "C"), AvailableFrom: day(12, 7)},
		{Player: player(1, "", "C"), AvailableFrom: day(12, 7)},   // rostered by A
		{Player: player(44, "", "IR"), AvailableFrom: day(12, 7)}, // no base position
		{Player: player(45, "", "C")},                             // no availability date
		{Player: player(46, "", "C"), AvailableFrom: day(12, 14)}, // after the horizon
		{Player: player(48, "", "C"), AvailableFrom: day(12, 7)},
		{Player: player(47, "", "C"), AvailableFrom: day(12, 7)},
	}

	s := build(t, in)

	b := s.Teams[1]
	assert.Equal(t, 1, b.OpenSeats)
	assert.Equal(t, 1, b.AddsAllowed)
	assert.Equal(t, 6, b.ReplacementPool)
	assert.Equal(t, []Replacement{
		{Player: player(41, "", "G"), JoinDay: day(12, 11), Fills: []string{"G"}, Games: 1, ClubKnown: true},
		{Player: player(40, "", "C"), JoinDay: day(12, 9), Games: 2, ClubKnown: true},
		{Player: player(43, "", "C"), JoinDay: day(12, 9), Games: 1, ClubKnown: true},
		{Player: player(47, "", "C"), JoinDay: day(12, 9), Games: 1, ClubKnown: true},
		{Player: player(48, "", "C"), JoinDay: day(12, 9), Games: 1, ClubKnown: true},
		{Player: player(42, "", "C"), JoinDay: day(12, 11), Games: 1, ClubKnown: true},
	}, b.Replacements, "an unfilled-slot filler first, then join day, games and ID; no one joins before processing")
	assert.Equal(t, 0, s.Teams[0].AddsAllowed)
	assert.Empty(t, s.Teams[0].Replacements)
}

func TestBuildCapsReplacementsByTheAddBudgetAndTheListLength(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{21, 22}
	in.Sides[0].Drops = []int{10}
	in.Sides[1].Budget = planner.AddBudget{Remaining: 0, Limited: true}
	for id := 100; id < 100+MaxReplacements+5; id++ {
		in.Replacements = append(in.Replacements, planner.Candidate{Player: player(id, "", "C"), AvailableFrom: day(12, 7)})
	}

	s := build(t, in)

	assert.Equal(t, 2, s.Teams[1].OpenSeats)
	assert.Equal(t, 0, s.Teams[1].AddsAllowed, "no add left")
	assert.Empty(t, s.Teams[1].Replacements)

	in.Sides[1].Budget = planner.AddBudget{Remaining: 1, Limited: true}
	s = build(t, in)

	assert.Equal(t, 1, s.Teams[1].AddsAllowed, "one add left for two open seats")
	assert.Len(t, s.Teams[1].Replacements, MaxReplacements, "the list is not cut to the adds allowed")

	in.Sides[1].Budget = planner.AddBudget{Unstated: []string{planner.RuleMaxAdds, planner.RuleMaxWeeklyAdds}}
	s = build(t, in)

	assert.Equal(t, 2, s.Teams[1].AddsAllowed, "an unstated budget leaves the open seats")
	assert.Equal(t, MaxReplacements+5, s.Teams[1].ReplacementPool)
	assert.Len(t, s.Teams[1].Replacements, MaxReplacements)
	require.Len(t, s.Teams[1].ReplacementCandidates, MaxReplacements+5, "every candidate is kept")
	assert.Equal(t, s.Teams[1].Replacements, s.Teams[1].ReplacementCandidates[:MaxReplacements], "in the listed order")
	assert.Equal(t, 100+MaxReplacements+4, s.Teams[1].ReplacementCandidates[MaxReplacements+4].Player.YahooPlayerID)
}
