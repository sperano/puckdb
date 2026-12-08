package tradeeval

import (
	"fmt"
	"math"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
)

// scoring is one category with the forecast statistic behind it.
type scoring struct {
	Category
	kind   projection.PlayerKind
	stat   projection.Stat
	weight float64
}

// categoriesOf pairs the league's categories with their forecast statistic
// and weight, refusing a missing or unusable weight.
func categoriesOf(stats []draft.ScoringStat, weights map[int]float64) ([]scoring, error) {
	out := make([]scoring, 0, len(stats))
	for _, stat := range stats {
		kind, projected, ok := projection.YahooCategoryStat(stat.StatID)
		if !ok {
			return nil, fmt.Errorf("%w: category %s (stat %d) has no forecast statistic", ErrInvalidInput, stat.Abbr, stat.StatID)
		}
		w, ok := weights[stat.StatID]
		if !ok || math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
			return nil, fmt.Errorf("%w: category %s (stat %d) has no finite non-negative weight", ErrInvalidInput, stat.Abbr, stat.StatID)
		}
		out = append(out, scoring{
			Category: Category{StatID: stat.StatID, Abbr: stat.Abbr, Direction: stat.Direction, Ratio: isRatio(projected)},
			kind:     kind, stat: projected, weight: w,
		})
	}
	return out, nil
}

func isRatio(stat projection.Stat) bool {
	return stat == projection.StatSavePercentage || stat == projection.StatGoalsAgainstAvg
}

// references are the forecast pool's save percentage and goals-against
// average, against which a goalie's ratio contribution is measured.
type references struct {
	savePct, gaa float64
}

// referencesOf sums every forecast goalie's expected window line.
func referencesOf(r forecast.Result) references {
	var saves, shots, goals, seconds float64
	for _, p := range r.Players {
		if p.Kind != projection.PlayerKindGoalie {
			continue
		}
		saves += p.Stats[projection.StatSaves].Mean
		shots += p.Stats[projection.StatShotsAgainst].Mean
		goals += p.Stats[projection.StatGoalsAgainst].Mean
		seconds += p.Stats[projection.StatTOISeconds].Mean
	}
	var refs references
	if shots > 0 {
		refs.savePct = saves / shots
	}
	if seconds > 0 {
		refs.gaa = goals * forecast.RegulationSeconds / seconds
	}
	return refs
}

// contribution is a line's additive worth in one category, signed so that
// more is better: the statistic (negated when lower is better), or for a
// ratio the saves above, or the goals below, the reference rate. value
// reads the line's statistics.
func (s scoring) contribution(refs references, value func(projection.Stat) float64) float64 {
	var raw float64
	switch s.stat {
	case projection.StatSavePercentage:
		raw = value(projection.StatSaves) - refs.savePct*value(projection.StatShotsAgainst)
	case projection.StatGoalsAgainstAvg:
		raw = value(projection.StatGoalsAgainst) - refs.gaa*value(projection.StatTOISeconds)/forecast.RegulationSeconds
	default:
		raw = value(s.stat)
	}
	if s.Direction == draft.LowerIsBetter {
		return -raw
	}
	return raw
}

// lineValue is the weighted worth of a player's line of kind in every
// category of that kind.
func lineValue(categories []scoring, refs references, kind projection.PlayerKind, value func(projection.Stat) float64) float64 {
	total := 0.0
	for _, s := range categories {
		if s.kind == kind {
			total += s.weight * s.contribution(refs, value)
		}
	}
	return total
}

// totals is one lineup's sums in one draw, skaters and goalies apart.
type totals struct {
	skaters, goalies forecast.Line
}

func (t totals) line(kind projection.PlayerKind) forecast.Line {
	if kind == projection.PlayerKindGoalie {
		return t.goalies
	}
	return t.skaters
}

// category returns the totals' value in category s, and false for a ratio
// without a denominator.
func (t totals) category(s scoring) (float64, bool) {
	line := t.line(s.kind)
	switch s.stat {
	case projection.StatSavePercentage:
		return line.SavePercentage()
	case projection.StatGoalsAgainstAvg:
		return line.GoalsAgainstAverage()
	}
	v, _ := line.Value(s.stat)
	return float64(v), true
}

// value is the totals' weighted worth over every category.
func (t totals) value(categories []scoring, refs references) float64 {
	total := 0.0
	for _, s := range categories {
		line := t.line(s.kind)
		total += s.weight * s.contribution(refs, func(stat projection.Stat) float64 {
			v, _ := line.Value(stat)
			return float64(v)
		})
	}
	return total
}

// signed orients a change of the category so that positive is better.
func (s scoring) signed(change float64) float64 {
	if s.Direction == draft.LowerIsBetter {
		return -change
	}
	return change
}
