package forecast

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

func TestQuantile(t *testing.T) {
	tests := []struct {
		name   string
		sorted []float64
		q      float64
		want   float64
	}{
		{"empty", nil, 0.5, 0},
		{"single value low", []float64{7}, 0.1, 7},
		{"single value high", []float64{7}, 0.9, 7},
		{"minimum", []float64{1, 2, 3, 4}, 0, 1},
		{"maximum", []float64{1, 2, 3, 4}, 1, 4},
		{"exact order statistic", []float64{10, 20, 30}, 0.5, 20},
		{"interpolated", []float64{1, 2, 3, 4}, 0.5, 2.5},
		{"interpolated at 0.1", []float64{0, 10, 20, 30, 40}, 0.1, 4},
		{"interpolated at 0.9", []float64{0, 10, 20, 30, 40}, 0.9, 36},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.InDelta(t, tt.want, quantile(tt.sorted, tt.q), 1e-12)
		})
	}
}

func TestDistributionOf(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		require.Equal(t, Distribution{}, distributionOf(nil))
	})
	t.Run("sorts in place and uses the population SD", func(t *testing.T) {
		values := []float64{3, 0, 2, 1}
		got := distributionOf(values)
		require.Equal(t, []float64{0, 1, 2, 3}, values)
		require.InDelta(t, 1.5, got.Mean, 1e-12)
		require.InDelta(t, math.Sqrt(1.25), got.SD, 1e-12)
		require.InDelta(t, 0.3, got.P10, 1e-12)
		require.InDelta(t, 1.5, got.P50, 1e-12)
		require.InDelta(t, 2.7, got.P90, 1e-12)
	})
	t.Run("constant", func(t *testing.T) {
		require.Equal(t, Distribution{Mean: 5, P10: 5, P50: 5, P90: 5}, distributionOf([]float64{5, 5, 5}))
	})
}

func summaryFixture() (*drawPlan, [][]Line, *dateAccumulator) {
	plan := &drawPlan{
		games: []Game{{ID: 11, Date: date(5)}, {ID: 12, Date: date(7)}},
		players: []player{
			{id: 1, kind: projection.PlayerKindSkater, position: "C", team: 10, source: PriorProjection, games: 3},
			{id: 2, kind: projection.PlayerKindGoalie, position: "G", team: 20, source: PriorCohort, games: 20},
		},
		sides: [][]side{{{game: 0, home: true}, {game: 1}}, {{game: 1, home: true}}},
	}
	skater := make([]Line, 4)
	for d := range skater {
		skater[d][lineGoals] = int32(d)
	}
	goalie := make([]Line, 4)
	goalie[0][lineShotsAgainst], goalie[0][lineSaves], goalie[0][lineGoalsAgainst], goalie[0][lineTOISeconds] = 30, 27, 3, 3600
	goalie[1][lineShotsAgainst], goalie[1][lineSaves], goalie[1][lineTOISeconds] = 20, 20, 3600
	goalie[3][lineShotsAgainst], goalie[3][lineSaves], goalie[3][lineGoalsAgainst], goalie[3][lineTOISeconds] = 40, 36, 4, 7200

	acc := newDateAccumulator(plan)
	acc.sums[0][0][lineGoals], acc.played[0][0] = 6, 3
	acc.sums[0][1][lineGoals], acc.played[0][1] = 2, 4
	acc.sums[1][0][lineSaves], acc.played[1][0] = 8, 1
	return plan, [][]Line{skater, goalie}, acc
}

func TestSummarizeSkater(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Draws = 4
	cfg.SparseGames = 5
	plan, lines, acc := summaryFixture()
	got := summarize(cfg, plan, lines, acc)[0]

	require.Equal(t, int64(1), got.PlayerID)
	require.Equal(t, projection.PlayerKindSkater, got.Kind)
	require.Equal(t, "C", got.Position)
	require.Equal(t, int64(10), got.TeamID)
	require.Equal(t, PriorProjection, got.Prior)
	require.Equal(t, 3, got.InSeasonGames)
	require.True(t, got.Sparse)
	require.Equal(t, 2, got.ClubGames)
	require.Nil(t, got.Undefined)
	require.Len(t, got.Stats, len(skaterLineStats))
	require.NotContains(t, got.Stats, projection.StatSavePercentage)

	goals := got.Stats[projection.StatGoals]
	require.InDelta(t, 1.5, goals.Mean, 1e-12)
	require.InDelta(t, math.Sqrt(1.25), goals.SD, 1e-12)
	require.InDelta(t, 0.3, goals.P10, 1e-12)
	require.InDelta(t, 2.7, goals.P90, 1e-12)
	require.Equal(t, Distribution{}, got.Stats[projection.StatAssists])

	require.Equal(t, []DateForecast{
		{Date: date(5), GameID: 11, PlayProb: 0.75, Means: skaterGoalMeans(1.5)},
		{Date: date(7), GameID: 12, PlayProb: 1, Means: skaterGoalMeans(0.5)},
	}, got.Dates)
}

// skaterGoalMeans is the per-date means of a skater whose only counted
// statistic is goals.
func skaterGoalMeans(goals float64) map[projection.Stat]float64 {
	m := map[projection.Stat]float64{}
	for _, stat := range skaterLineStats {
		m[lineStats[stat]] = 0
	}
	m[projection.StatGoals] = goals
	return m
}

func TestSummarizeGoalieRatios(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Draws = 4
	cfg.SparseGames = 5
	plan, lines, acc := summaryFixture()
	got := summarize(cfg, plan, lines, acc)[1]

	require.Equal(t, PriorCohort, got.Prior)
	require.False(t, got.Sparse)
	require.Equal(t, 1, got.ClubGames)
	require.Len(t, got.Stats, len(goalieLineStats)+2)

	// Draws with shots against: 27/30, 20/20, 36/40, sorted 0.9, 0.9, 1.
	sv := got.Stats[projection.StatSavePercentage]
	require.InDelta(t, (0.9+1+0.9)/3, sv.Mean, 1e-12)
	require.InDelta(t, 0.9, sv.P50, 1e-12)
	require.Equal(t, 1, got.Undefined[projection.StatSavePercentage])

	// Draws with time on ice: 3*3600/3600, 0, 4*3600/7200 -> 0, 2, 3.
	gaa := got.Stats[projection.StatGoalsAgainstAvg]
	require.InDelta(t, 5.0/3, gaa.Mean, 1e-12)
	require.InDelta(t, 2, gaa.P50, 1e-12)
	require.InDelta(t, 2.8, gaa.P90, 1e-12)
	require.Equal(t, 1, got.Undefined[projection.StatGoalsAgainstAvg])

	saves := got.Stats[projection.StatSaves]
	require.InDelta(t, 20.75, saves.Mean, 1e-12)

	require.Len(t, got.Dates, 1)
	means := map[projection.Stat]float64{}
	for _, stat := range goalieLineStats {
		means[lineStats[stat]] = 0
	}
	means[projection.StatSaves] = 2
	require.Equal(t, DateForecast{Date: date(7), GameID: 12, PlayProb: 0.25, Means: means}, got.Dates[0])
}

func TestSummarizeRatiosAllUndefined(t *testing.T) {
	f := PlayerForecast{Stats: map[projection.Stat]Distribution{}}
	summarizeRatios(&f, make([]Line, 4))
	require.Equal(t, map[projection.Stat]int{
		projection.StatSavePercentage: 4, projection.StatGoalsAgainstAvg: 4,
	}, f.Undefined)
	require.Equal(t, Distribution{}, f.Stats[projection.StatSavePercentage])
	require.Equal(t, Distribution{}, f.Stats[projection.StatGoalsAgainstAvg])
}
