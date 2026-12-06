package planner

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

var monToThu = []time.Time{day(12, 7), day(12, 8), day(12, 9), day(12, 10)}

// streamingWeek: the C plays every day, the LW only on Thursday and the
// bench C not at all, so the LW seat is open Monday to Wednesday. Free
// agent 4 (LW, 0.5 G + 0.25 A a game) plays Monday and Tuesday, free agent
// 5 (LW, 0.75 G) Wednesday.
func streamingWeek() OptimizeInput {
	roster := []RosterPlayer{skater(1, "C", "C"), skater(2, "LW", "LW"), skater(3, "BN", "C")}
	games := append(eveningGames(monToThu, 1), eveningGames(monToThu[3:], 2)...)
	games = append(games, eveningGames(monToThu[:2], 4)...)
	games = append(games, eveningGames(monToThu[2:3], 5)...)
	projections := map[int]projection.PlayerProjection{
		1: skaterProjection(perGame(1), 0), 2: skaterProjection(perGame(1), 0), 3: skaterProjection(perGame(0.5), 0),
		4: skaterProjection(perGame(0.5), perGame(0.25)), 5: skaterProjection(perGame(0.75), 0),
	}
	return optimizeInput(roster, games, []Candidate{freeAgent(4, day(12, 7), "LW"), freeAgent(5, day(12, 7), "LW")}, projections)
}

func TestOptimizeStreamsOneSeatAcrossTheWeek(t *testing.T) {
	got, err := Optimize(smallConstraints(t), streamingWeek())
	require.NoError(t, err)

	require.Len(t, got.Best.Moves, 2)
	first, second := got.Best.Moves[0], got.Best.Moves[1]
	assert.Equal(t, day(12, 7), first.Day)
	assert.Equal(t, []int{4, 3}, []int{first.AddYahooPlayerID, first.DropYahooPlayerID})
	assert.Equal(t, 2, first.AddedStarts)
	assert.InDelta(t, 1.0, totalOf(t, first.AddedTotals, statGoals).Value, valueEpsilon)
	assert.InDelta(t, 0.5, totalOf(t, first.AddedTotals, statAssists).Value, valueEpsilon)
	assert.Equal(t, 0, first.DropCost.Starts, "the bench C has no game left")
	assert.Zero(t, first.DropCost.WindowValue)
	assert.Zero(t, first.DropCost.CarryValue)
	require.Len(t, first.DropCost.Totals, 2)
	for _, total := range first.DropCost.Totals {
		assert.Zero(t, total.Value, "category %s", total.Abbr)
	}
	assert.Equal(t, day(12, 9), second.Day)
	assert.Equal(t, []int{5, 4}, []int{second.AddYahooPlayerID, second.DropYahooPlayerID})
	assert.Equal(t, 1, second.AddedStarts)
	assert.Equal(t, 0, second.DropCost.Starts, "free agent 4 has no game after Tuesday")
	assert.Equal(t, 2, got.AddsUsed)
	assert.Equal(t, 5, got.Baseline.Starts)
	assert.Equal(t, 8, got.Best.Starts)
	assert.InDelta(t, 5.0, got.Baseline.Value, valueEpsilon)
	assert.InDelta(t, 7.25, got.Best.Value, valueEpsilon)
	goals := deltaOf(t, got.Deltas, statGoals)
	assert.True(t, goals.Defined)
	assert.InDelta(t, 5.0, goals.Baseline, valueEpsilon)
	assert.InDelta(t, 6.75, goals.Plan, valueEpsilon)
	assert.InDelta(t, 1.75, goals.Delta, valueEpsilon)
	assert.InDelta(t, 0.5, deltaOf(t, got.Deltas, statAssists).Delta, valueEpsilon)
	assert.Equal(t, []int{1, 4}, got.Best.Days[0].Started)
	assert.Equal(t, []int{1, 5}, got.Best.Days[2].Started)
}

func TestOptimizeRespectsZeroAddLimits(t *testing.T) {
	tests := []struct {
		name    string
		budget  AddBudget
		maxAdds int
	}{
		{"weekly limit used up", AddBudget{Remaining: 0, Limited: true}, 2},
		{"search bound of zero", unlimited(), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := streamingWeek()
			in.Budget, in.MaxAdds = tt.budget, tt.maxAdds

			got, err := Optimize(smallConstraints(t), in)
			require.NoError(t, err)

			assert.Equal(t, 0, got.AddsAllowed)
			assert.Equal(t, 0, got.AddsUsed)
			assert.Empty(t, got.Best.Moves)
			assert.InDelta(t, got.Baseline.Value, got.Best.Value, valueEpsilon)
			for _, delta := range got.Deltas {
				assert.Zero(t, delta.Delta, delta.Abbr)
			}
		})
	}
}

func TestOptimizeCapsAddsAtTheStatedBudget(t *testing.T) {
	in := streamingWeek()
	in.Budget = AddBudget{Remaining: 1, Limited: true}

	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	assert.Equal(t, 1, got.AddsAllowed)
	require.Len(t, got.Best.Moves, 1)
	assert.Equal(t, 4, got.Best.Moves[0].AddYahooPlayerID, "two starts of free agent 4 beat one of free agent 5")
	assert.InDelta(t, 6.5, got.Best.Value, valueEpsilon)
}

// carryWeek: the C and the LW are worth one a game, the LW plays only
// Monday and Tuesday and the bench C, worth one too, not at all.
func carryWeek(candidateValue float64, carry float64) OptimizeInput {
	roster := []RosterPlayer{skater(1, "C", "C"), skater(2, "LW", "LW"), skater(3, "BN", "C")}
	games := append(eveningGames(monToThu, 1, 4), eveningGames(monToThu[:2], 2)...)
	projections := map[int]projection.PlayerProjection{
		1: skaterProjection(perGame(1), 0), 2: skaterProjection(perGame(1), 0), 3: skaterProjection(perGame(1), 0),
		4: skaterProjection(perGame(candidateValue), 0),
	}
	in := optimizeInput(roster, games, []Candidate{freeAgent(4, day(12, 7), "C", "LW")}, projections)
	in.Starts.To, in.CarryGames = day(12, 10), carry
	return in
}

func TestOptimizeWeighsTheDroppedPlayersValueBeyondTheWindow(t *testing.T) {
	t.Run("a weak streamer is worth a drop only without carry games", func(t *testing.T) {
		got, err := Optimize(smallConstraints(t), carryWeek(0.25, 0))
		require.NoError(t, err)
		require.Len(t, got.Best.Moves, 1)
		assert.Equal(t, []int{4, 3}, []int{got.Best.Moves[0].AddYahooPlayerID, got.Best.Moves[0].DropYahooPlayerID})
		assert.InDelta(t, 0.5, got.Best.Value-got.Baseline.Value, valueEpsilon)

		got, err = Optimize(smallConstraints(t), carryWeek(0.25, 10))
		require.NoError(t, err)
		assert.Empty(t, got.Best.Moves, "every drop would cost 10 games of a better player")
	})
	t.Run("a strong add reports what the drop gives up", func(t *testing.T) {
		got, err := Optimize(smallConstraints(t), carryWeek(1.5, 10))
		require.NoError(t, err)
		require.Len(t, got.Best.Moves, 1)
		m := got.Best.Moves[0]
		assert.Equal(t, []int{4, 2}, []int{m.AddYahooPlayerID, m.DropYahooPlayerID})
		assert.Equal(t, 2, m.DropCost.Starts)
		assert.InDelta(t, 2.0, totalOf(t, m.DropCost.Totals, statGoals).Value, valueEpsilon)
		assert.InDelta(t, 2.0, m.DropCost.WindowValue, valueEpsilon)
		assert.InDelta(t, 10.0, m.DropCost.CarryValue, valueEpsilon)
		assert.InDelta(t, 4.0+5.0, got.Best.Value-got.Baseline.Value, valueEpsilon)
	})
}

func TestOptimizeNeverDropsAPlayerWhoseGameStartedToday(t *testing.T) {
	// At 12:00 PT the C's 11:00 PT game has started: he holds the C seat
	// today and cannot be dropped today, though dropping him for free
	// agent 4 (C, evening games today and tomorrow) would be worth most.
	// Free agent 5's only game started already, so he is worth nothing.
	now := day(12, 7).Add(20 * time.Hour)
	days := monToThu[:2]
	roster := []RosterPlayer{skater(1, "C", "C"), skater(2, "LW", "LW"), skater(3, "BN", "C")}
	games := append(gamesFor(days[0], 19, 1, 5), gamesFor(days[1], eveningUTCHour, 1, 3)...)
	games = append(games, eveningGames(days, 2, 4)...)
	projections := map[int]projection.PlayerProjection{
		1: skaterProjection(perGame(0.1), 0), 2: skaterProjection(perGame(1), 0), 3: skaterProjection(perGame(1), 0),
		4: skaterProjection(perGame(2), 0), 5: skaterProjection(perGame(5), 0),
	}
	in := optimizeInput(roster, games, []Candidate{freeAgent(4, days[0], "C"), freeAgent(5, days[0], "LW")}, projections)
	in.Starts.To, in.Starts.Now = days[1], now

	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	require.Len(t, got.Best.Moves, 1)
	assert.Equal(t, PlannedMove{
		Day: days[0], AddYahooPlayerID: 4, DropYahooPlayerID: 3, AddedStarts: 1,
		AddedTotals: got.Best.Moves[0].AddedTotals, DropCost: got.Best.Moves[0].DropCost,
	}, got.Best.Moves[0])
	assert.InDelta(t, 1.0, got.Best.Value-got.Baseline.Value, valueEpsilon, "free agent 4 replaces the C tomorrow only")
	assert.Equal(t, []int{1, 2}, got.Best.Days[0].Started, "the locked C keeps his start")
}

func TestOptimizeRejectsInfeasibleRosters(t *testing.T) {
	tests := []struct {
		name   string
		roster []RosterPlayer
		want   string
	}{
		{"active roster over its seats", []RosterPlayer{skater(1, "C", "C"), skater(2, "LW", "LW"), skater(3, "BN", "C"), skater(4, "BN", "C")},
			"infeasible roster: 4 players outside reserve slots, over the 3 starting and bench seats"},
		{"reserve over its seats", []RosterPlayer{skater(1, "C", "C"), skater(2, "IR", "C"), skater(3, "IR", "C")},
			"infeasible roster: 2 players in reserve slots, over the 1 reserve seats"},
		{"player listed twice", []RosterPlayer{skater(1, "C", "C"), skater(1, "BN", "C")},
			"infeasible roster: Yahoo player 1 is listed twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := streamingWeek()
			in.Starts.Roster = tt.roster

			_, err := Optimize(smallConstraints(t), in)

			require.ErrorIs(t, err, ErrInfeasibleRoster)
			assert.EqualError(t, err, tt.want)
		})
	}
}
