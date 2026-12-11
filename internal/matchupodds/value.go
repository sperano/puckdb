package matchupodds

import (
	"math"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
)

// Start values order a congested day's lineup. Every forecast player is
// worth at least forecastFloor, so anyone with a game and a free seat
// starts; a player the forecast lacks is worth unforecastValue, below every
// forecast player but still started into a free seat (and reported as an
// unforecast start).
const (
	forecastFloor   = 1.0
	unforecastValue = forecastFloor / 2
)

// ValueTable is each forecast player's start value by NHL ID.
type ValueTable map[int64]float64

// Of is a player's start value; a player the forecast lacks is worth
// unforecastValue, below every forecast player.
func (v ValueTable) Of(nhlID int64) float64 {
	if value, ok := v[nhlID]; ok {
		return value
	}
	return unforecastValue
}

// StartValues values a start of each forecast player: his expected
// per-club-game contribution to each category (window mean over his club's
// games), each category weighted by 1/SD of that contribution over the
// forecast players of its kind and signed by its direction, ratio
// categories as saves above (goals against below) the pooled forecast rate.
// A player without club games, or of a kind whose categories have no
// spread, contributes nothing (a sum of zero). The sums are shifted so the
// lowest is forecastFloor: the matroid greedy lineup depends only on the
// order of the values.
func StartValues(categories []Category, players []forecast.PlayerForecast) ValueTable {
	refs := poolReferences(players)
	raw := make(map[int64]float64, len(players))
	for _, p := range players {
		raw[p.PlayerID] = 0
	}
	for _, c := range categories {
		contributions := map[int64]float64{}
		var values []float64
		for _, p := range players {
			if p.Kind != c.Kind || p.ClubGames == 0 {
				continue
			}
			x := contribution(c, p, refs) / float64(p.ClubGames)
			contributions[p.PlayerID] = x
			values = append(values, x)
		}
		sd := standardDeviation(values)
		if sd == 0 {
			continue
		}
		for id, x := range contributions {
			raw[id] += x / sd
		}
	}
	lowest := math.Inf(1)
	for _, v := range raw {
		lowest = min(lowest, v)
	}
	table := make(ValueTable, len(players))
	for id, v := range raw {
		table[id] = v - lowest + forecastFloor
	}
	return table
}

// references are the pooled save percentage and goals against per second
// of the forecast goalies' window means.
type references struct {
	savePct        float64
	goalsPerSecond float64
}

func poolReferences(players []forecast.PlayerForecast) references {
	var saves, shots, against, seconds float64
	for _, p := range players {
		if p.Kind != projection.PlayerKindGoalie {
			continue
		}
		saves += p.Stats[projection.StatSaves].Mean
		shots += p.Stats[projection.StatShotsAgainst].Mean
		against += p.Stats[projection.StatGoalsAgainst].Mean
		seconds += p.Stats[projection.StatTOISeconds].Mean
	}
	var r references
	if shots > 0 {
		r.savePct = saves / shots
	}
	if seconds > 0 {
		r.goalsPerSecond = against / seconds
	}
	return r
}

// contribution is a player's expected window contribution to a category,
// positive when it helps.
func contribution(c Category, p forecast.PlayerForecast, refs references) float64 {
	mean := func(stat projection.Stat) float64 { return p.Stats[stat].Mean }
	switch c.Ratio {
	case RatioSavePercentage:
		return mean(projection.StatSaves) - refs.savePct*mean(projection.StatShotsAgainst)
	case RatioGoalsAgainstAverage:
		return refs.goalsPerSecond*mean(projection.StatTOISeconds) - mean(projection.StatGoalsAgainst)
	}
	if c.Direction == draft.LowerIsBetter {
		return -mean(c.Stat)
	}
	return mean(c.Stat)
}

func standardDeviation(values []float64) float64 {
	if len(values) < 2 {
		return 0
	}
	mean := 0.0
	for _, v := range values {
		mean += v
	}
	mean /= float64(len(values))
	variance := 0.0
	for _, v := range values {
		variance += (v - mean) * (v - mean)
	}
	return math.Sqrt(variance / float64(len(values)))
}
