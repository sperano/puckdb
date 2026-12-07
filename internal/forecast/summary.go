package forecast

import (
	"maps"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/projection"
)

// Quantile levels of a Distribution.
const (
	lowQuantile    = 0.10
	medianQuantile = 0.50
	highQuantile   = 0.90
)

// quantile returns the q-quantile of sorted values, interpolating linearly
// between order statistics; zero for no values.
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	position := q * float64(len(sorted)-1)
	low := int(math.Floor(position))
	high := min(low+1, len(sorted)-1)
	return sorted[low] + (position-float64(low))*(sorted[high]-sorted[low])
}

// distributionOf summarizes values (sorted in place).
func distributionOf(values []float64) Distribution {
	if len(values) == 0 {
		return Distribution{}
	}
	slices.Sort(values)
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))
	squares := 0.0
	for _, v := range values {
		squares += (v - mean) * (v - mean)
	}
	return Distribution{
		Mean: mean,
		SD:   math.Sqrt(squares / float64(len(values))),
		P10:  quantile(values, lowQuantile),
		P50:  quantile(values, medianQuantile),
		P90:  quantile(values, highQuantile),
	}
}

// summarize builds every player's forecast from the draws.
func summarize(cfg Config, plan *drawPlan, lines [][]Line, acc *dateAccumulator) []PlayerForecast {
	result := make([]PlayerForecast, len(plan.players))
	values := make([]float64, cfg.Draws)
	for i, p := range plan.players {
		stats := skaterLineStats
		if p.kind == projection.PlayerKindGoalie {
			stats = goalieLineStats
		}
		f := PlayerForecast{
			PlayerID: p.id, Kind: p.kind, Position: p.position, TeamID: p.team, Prior: p.source,
			InSeasonGames: p.games, Sparse: p.games < cfg.SparseGames, ClubGames: len(plan.sides[i]),
			Stats: map[projection.Stat]Distribution{},
		}
		for _, stat := range stats {
			for d, line := range lines[i] {
				values[d] = float64(line[stat])
			}
			f.Stats[lineStats[stat]] = distributionOf(values)
		}
		if p.kind == projection.PlayerKindGoalie {
			summarizeRatios(&f, lines[i])
		}
		f.Dates = dateForecasts(cfg, plan, i, stats, acc)
		result[i] = f
	}
	return result
}

// summarizeRatios adds save percentage and goals-against average, each the
// ratio of one draw's sums, over the draws where it is defined.
func summarizeRatios(f *PlayerForecast, lines []Line) {
	f.Undefined = map[projection.Stat]int{}
	ratios := map[projection.Stat]func(Line) (float64, bool){
		projection.StatSavePercentage:  Line.SavePercentage,
		projection.StatGoalsAgainstAvg: Line.GoalsAgainstAverage,
	}
	for _, stat := range slices.Sorted(maps.Keys(ratios)) {
		var values []float64
		for _, line := range lines {
			if v, ok := ratios[stat](line); ok {
				values = append(values, v)
			}
		}
		f.Undefined[stat] = len(lines) - len(values)
		f.Stats[stat] = distributionOf(values)
	}
}

func dateForecasts(cfg Config, plan *drawPlan, player int, stats []lineStat, acc *dateAccumulator) []DateForecast {
	draws := float64(cfg.Draws)
	result := make([]DateForecast, 0, len(plan.sides[player]))
	for k, sd := range plan.sides[player] {
		game := plan.games[sd.game]
		means := make(map[projection.Stat]float64, len(stats))
		for _, stat := range stats {
			means[lineStats[stat]] = float64(acc.sums[player][k][stat]) / draws
		}
		result = append(result, DateForecast{
			Date:     game.Date,
			GameID:   game.ID,
			PlayProb: float64(acc.played[player][k]) / draws,
			Means:    means,
		})
	}
	return result
}
