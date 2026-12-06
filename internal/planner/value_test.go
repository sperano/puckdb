package planner

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
)

// goalieWeek: goalie 2 stops 27 of 30 shots a game (0.900, 3.00 GAA),
// free agent 4 stops 28.5 of 30 (0.950, 1.50 GAA); the pool reference is
// their sum, 0.925 and 2.25.
func goalieWeek() OptimizeInput {
	roster := []RosterPlayer{skater(1, "C", "C"), skater(2, "G", "G"), skater(3, "BN", "C")}
	projections := map[int]projection.PlayerProjection{
		1: skaterProjection(perGame(1), 0), 3: skaterProjection(perGame(1), 0),
		2: goalieProjection(perGame(27), perGame(30), perGame(3), perGame(60)),
		4: goalieProjection(perGame(28.5), perGame(30), perGame(1.5), perGame(60)),
	}
	in := optimizeInput(roster, eveningGames(monToThu, 1, 2, 4), []Candidate{freeAgent(4, day(12, 7), "G")}, projections)
	in.Weights = map[int]float64{statGoals: 1, statGAA: 1, statSavePct: 1}
	return in
}

func TestOptimizeValuesRatioCategoriesAgainstThePoolReference(t *testing.T) {
	got, err := Optimize(goalieConstraints(t), goalieWeek())
	require.NoError(t, err)

	assert.True(t, got.References.SavePercentageKnown)
	assert.True(t, got.References.GoalsAgainstAverageKnown)
	assert.InDelta(t, 0.925, got.References.SavePercentage, valueEpsilon)
	assert.InDelta(t, 2.25, got.References.GoalsAgainstAverage, valueEpsilon)
	// Goalie 2 is 0.75 saves and 0.75 goals a game worse than the
	// reference: worth -1.5, he is benched, so the baseline has no ratio.
	assert.Equal(t, 0, got.Baseline.GoalieStarts)
	assert.False(t, totalOf(t, got.Baseline.Totals, statSavePct).Defined)
	require.Len(t, got.Best.Moves, 1)
	assert.Equal(t, []int{4, 2}, []int{got.Best.Moves[0].AddYahooPlayerID, got.Best.Moves[0].DropYahooPlayerID},
		"the benched goalie is the first drop that costs nothing")
	assert.Equal(t, 4, got.Best.GoalieStarts)
	assert.InDelta(t, 0.95, totalOf(t, got.Best.Totals, statSavePct).Value, valueEpsilon)
	assert.InDelta(t, 1.5, totalOf(t, got.Best.Totals, statGAA).Value, valueEpsilon)
	assert.InDelta(t, 4*1.5, got.Best.Value-got.Baseline.Value, valueEpsilon)
	gaa := deltaOf(t, got.Deltas, statGAA)
	assert.Equal(t, CategoryDelta{StatID: statGAA, Abbr: "GAA", Direction: draft.LowerIsBetter, Plan: gaa.Plan}, gaa,
		"a ratio undefined in the baseline has no delta")
	assert.False(t, totalOf(t, got.Best.Moves[0].DropCost.Totals, statGAA).Defined, "the dropped goalie would not have started")
}

func TestOptimizeComparesDefinedRatios(t *testing.T) {
	in := goalieWeek()
	in.Weights = map[int]float64{statGoals: 1, statGAA: 0, statSavePct: 0}
	// Without ratio weights a goalie start is worth nothing, so neither
	// goalie starts; with goals weighted only, no move helps.
	got, err := Optimize(goalieConstraints(t), in)
	require.NoError(t, err)
	assert.Empty(t, got.Best.Moves)
	assert.False(t, deltaOf(t, got.Deltas, statSavePct).Defined)

	in.Weights = map[int]float64{statGoals: 1, statGAA: 1, statSavePct: 1}
	in.Projections[2] = goalieProjection(perGame(28), perGame(30), perGame(2), perGame(60))
	// A worse goalie in the pool lifts goalie 2 above the reference, so he
	// starts in the baseline.
	in.Projections[9] = goalieProjection(perGame(25), perGame(30), perGame(4), perGame(60))
	got, err = Optimize(goalieConstraints(t), in)
	require.NoError(t, err)
	sv := deltaOf(t, got.Deltas, statSavePct)
	assert.True(t, sv.Defined)
	assert.InDelta(t, 28.0/30, sv.Baseline, valueEpsilon)
	assert.InDelta(t, 0.95, sv.Plan, valueEpsilon)
	assert.InDelta(t, 0.95-28.0/30, sv.Delta, valueEpsilon)
	assert.InDelta(t, -0.5, deltaOf(t, got.Deltas, statGAA).Delta, valueEpsilon)
}

func TestOptimizeWithoutGoaliesValuesRatiosAtNothing(t *testing.T) {
	in := goalieWeek()
	in.Starts.Roster = in.Starts.Roster[:1]
	in.Candidates = nil
	delete(in.Projections, 2)
	delete(in.Projections, 4)

	got, err := Optimize(goalieConstraints(t), in)
	require.NoError(t, err)

	assert.Equal(t, RatioReferences{}, got.References)
	assert.Contains(t, got.Assumptions, "no projected goalie plays a minute: GAA adds nothing to a plan's value")
	assert.Contains(t, got.Assumptions, "no projected goalie faces a shot: SV% adds nothing to a plan's value")
	assert.InDelta(t, 4.0, got.Baseline.Value, valueEpsilon)
}

// oneRatioConstraints is goalieConstraints scoring goals and one ratio.
func oneRatioConstraints(t *testing.T, ratio int) Constraints {
	t.Helper()
	snapshot := testSnapshot()
	categories := map[int]draft.StatCategory{
		statGAA:     {StatID: statGAA, Abbr: "GAA", PositionTypes: []string{"G"}, Direction: draft.LowerIsBetter, Enabled: true},
		statSavePct: {StatID: statSavePct, Abbr: "SV%", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
	}
	snapshot.Rules.Categories = []draft.StatCategory{
		{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
		categories[ratio],
	}
	snapshot.Rules.RosterSlots = []draft.RosterSlot{
		{Position: "C", Count: 1, Starting: true}, {Position: "G", Count: 1, Starting: true}, {Position: "BN", Count: 1},
	}
	c := ConstraintsFor(snapshot)
	require.NoError(t, c.Err())
	return c
}

func TestOptimizeValuesALeaguesOnlyRatioCategory(t *testing.T) {
	tests := []struct {
		name       string
		ratio      int
		want       RatioReferences
		assumption string
	}{
		{"GAA only", statGAA, RatioReferences{GoalsAgainstAverage: 2.25, GoalsAgainstAverageKnown: true},
			"GAA values a start by the goals below a 2.250 goals-against average (the input's projected goalies)"},
		{"SV% only", statSavePct, RatioReferences{SavePercentage: 0.925, SavePercentageKnown: true},
			"SV% values a start by the saves above a 0.9250 save percentage (the input's projected goalies)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := goalieWeek()
			in.Weights = map[int]float64{statGoals: 1, tt.ratio: 1}

			got, err := Optimize(oneRatioConstraints(t, tt.ratio), in)
			require.NoError(t, err)

			assert.InDelta(t, tt.want.SavePercentage, got.References.SavePercentage, valueEpsilon)
			assert.InDelta(t, tt.want.GoalsAgainstAverage, got.References.GoalsAgainstAverage, valueEpsilon)
			assert.Equal(t, tt.want.SavePercentageKnown, got.References.SavePercentageKnown)
			assert.Equal(t, tt.want.GoalsAgainstAverageKnown, got.References.GoalsAgainstAverageKnown)
			assert.Contains(t, got.Assumptions, tt.assumption)
			// Free agent 4 is 0.75 a game better than the reference in
			// either ratio and goalie 2 0.75 worse: the swap gains 0.75
			// on each of the four days.
			require.Len(t, got.Best.Moves, 1)
			assert.Equal(t, []int{4, 2}, []int{got.Best.Moves[0].AddYahooPlayerID, got.Best.Moves[0].DropYahooPlayerID})
			assert.InDelta(t, 4*0.75, got.Best.Value-got.Baseline.Value, valueEpsilon)
		})
	}
}

func TestPoolWeightsWeighALeaguesOnlyRatioCategory(t *testing.T) {
	projections := goalieWeek().Projections

	weights, notes, err := PoolWeights(oneRatioConstraints(t, statGAA), projections, testSeasonGames)
	require.NoError(t, err)

	assert.InDelta(t, 1/0.75, weights[statGAA], valueEpsilon, "the goalies are 0.75 goals a game either side of the reference")
	assert.Equal(t, []string{"category G (stat 1) does not vary over the pool: weight 0"}, notes)
}

func TestPoolWeightsEqualizeCategorySpreads(t *testing.T) {
	unusable := skaterProjection(perGame(100), 0)
	delete(unusable.Values, projection.StatAssists)
	projections := map[int]projection.PlayerProjection{
		1: skaterProjection(perGame(1), perGame(1)), 2: skaterProjection(perGame(2), perGame(1)),
		3: skaterProjection(perGame(3), perGame(1)), 4: unusable,
	}

	weights, notes, err := PoolWeights(smallConstraints(t), projections, testSeasonGames)
	require.NoError(t, err)

	assert.InDelta(t, 1/math.Sqrt(2.0/3), weights[statGoals], valueEpsilon, "goals 1, 2, 3 a game; the unusable line is left out")
	assert.Equal(t, 0.0, weights[statAssists])
	assert.Equal(t, []string{"category A (stat 2) does not vary over the pool: weight 0"}, notes)
}

func TestOptimizeDividesSeasonTotalsByTheProjectionsSeasonGames(t *testing.T) {
	in := streamingWeek()
	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	in.SeasonGames = testSeasonGames / 2
	halved, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	require.NotZero(t, got.Baseline.Value)
	assert.InDelta(t, 2*got.Baseline.Value, halved.Baseline.Value, valueEpsilon,
		"the same season totals over half the games are worth twice as much a game")
	assert.InDelta(t, 2*totalOf(t, got.Baseline.Totals, statGoals).Value,
		totalOf(t, halved.Baseline.Totals, statGoals).Value, valueEpsilon)
}

func TestPoolWeightsDivideSeasonTotalsByTheProjectionsSeasonGames(t *testing.T) {
	projections := map[int]projection.PlayerProjection{
		1: skaterProjection(perGame(1), perGame(1)), 2: skaterProjection(perGame(3), perGame(1)),
	}
	weights, _, err := PoolWeights(smallConstraints(t), projections, testSeasonGames)
	require.NoError(t, err)
	assert.InDelta(t, 1.0, weights[statGoals], valueEpsilon, "goals 1 and 3 a game: spread 1")

	weights, _, err = PoolWeights(smallConstraints(t), projections, 2*testSeasonGames)
	require.NoError(t, err)
	assert.InDelta(t, 2.0, weights[statGoals], valueEpsilon, "goals 0.5 and 1.5 a game: spread 0.5")
}

func TestPoolWeightsRefuseUnusableSeasonGames(t *testing.T) {
	for _, games := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		_, _, err := PoolWeights(smallConstraints(t), nil, games)
		require.ErrorIs(t, err, ErrInvalidPlanInput, "season games %v", games)
		assert.EqualError(t, err, fmt.Sprintf("invalid plan input: season games %v is not a positive number", games))
	}
}

func TestPoolWeightsRefusesBlockedLeagues(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Source = draft.SourceTemporaryStandIn
	_, _, err := PoolWeights(ConstraintsFor(snapshot), nil, testSeasonGames)
	require.ErrorIs(t, err, ErrUnsupportedLeague)
}

func TestBestDayLineupMaximizesValue(t *testing.T) {
	c := smallConstraints(t)
	d := day(12, 7)
	values := map[int]float64{1: 3, 2: 2.5, 3: 0.1, 4: -1, 5: 1, 6: 1, 7: 3}
	value := func(id int) float64 { return values[id] }
	tests := []struct {
		name   string
		now    time.Time
		roster []RosterPlayer
		games  []Game
		want   []int
		total  float64
	}{
		{"the C/LW moves to LW for the better C", morning,
			[]RosterPlayer{skater(1, "BN", "C", "LW"), skater(3, "LW", "LW"), skater(2, "C", "C")},
			gamesFor(d, eveningUTCHour, 1, 2, 3), []int{1, 2}, 5.5},
		{"a player worth less than nothing sits", morning,
			[]RosterPlayer{skater(2, "C", "C"), skater(4, "LW", "LW")}, gamesFor(d, eveningUTCHour, 2, 4), []int{2}, 2.5},
		{"a locked starter counts whatever his value", d.Add(20 * time.Hour),
			[]RosterPlayer{skater(4, "LW", "LW"), skater(2, "C", "C")},
			append(gamesFor(d, 19, 4), gamesFor(d, eveningUTCHour, 2)...), []int{4, 2}, 1.5},
		{"a locked starter who cannot play holds his seat without a start", d.Add(20 * time.Hour),
			[]RosterPlayer{withStatus(skater(7, "C", "C"), AvailableOut), skater(6, "BN", "LW")},
			append(gamesFor(d, 19, 7), gamesFor(d, eveningUTCHour, 6)...), []int{6}, 1},
		{"a tie starts the healthy player", morning,
			[]RosterPlayer{withStatus(skater(5, "C", "C"), AvailableDayToDay), skater(6, "BN", "C")},
			gamesFor(d, eveningUTCHour, 5, 6), []int{6}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := c.bestDayLineup(d, tt.now, tt.roster, gamesByTeam(d, tt.games), value)

			assert.ElementsMatch(t, tt.want, got.started)
			assert.InDelta(t, tt.total, got.value, valueEpsilon)
		})
	}
}
