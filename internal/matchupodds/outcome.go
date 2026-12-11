package matchupodds

import (
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/draft"
)

// Result of one category for Teams[0].
type Result int

// Category results.
const (
	Loss Result = iota - 1
	Tie
	Win
)

// Compare decides one category between two teams' final totals. A team
// below the league's goalie minimum cannot win a goalie category (Yahoo:
// "If you don't meet the set goalie minimum requirement you won't win any
// stat categories" for goalies): the other team takes it, and neither does
// when both are below, a tie. Otherwise values are compared at the
// category's displayed precision in its direction; a ratio a team has no
// denominator for loses to a defined one, and two undefined ratios tie.
func Compare(rules Rules, c Category, totals [2]Totals) Result {
	if c.Goalie() && rules.MinGoalieGames.Stated {
		var below [2]bool
		for t := range totals {
			below[t] = totals[t][GoalieAppearances] < int64(rules.MinGoalieGames.Value)
		}
		switch {
		case below[0] && below[1]:
			return Tie
		case below[0]:
			return Loss
		case below[1]:
			return Win
		}
	}
	a, aOK := c.Value(totals[0])
	b, bOK := c.Value(totals[1])
	switch {
	case !aOK && !bOK:
		return Tie
	case !aOK:
		return Loss
	case !bOK:
		return Win
	}
	a, b = c.Displayed(a), c.Displayed(b)
	if c.Direction == draft.LowerIsBetter {
		a, b = -a, -b
	}
	switch {
	case a > b:
		return Win
	case a < b:
		return Loss
	}
	return Tie
}

// Overall decides the matchup from its category results: the team that
// wins more categories wins, equal counts tie.
func Overall(results []Result) Result {
	won, lost := 0, 0
	for _, r := range results {
		switch r {
		case Win:
			won++
		case Loss:
			lost++
		}
	}
	switch {
	case won > lost:
		return Win
	case won < lost:
		return Loss
	}
	return Tie
}

// accumulator counts the draws' outcomes.
type accumulator struct {
	results  [][3]int // per category: loss, tie, win counts
	values   [][2][]float64
	goalies  [2][]float64
	below    [2]int
	overall  [3]int
	won      []int
	lost     []int
	scratch  []Result
	minimum  int64
	enforced bool
	// record, when set, keeps every draw's results.
	record *drawResults
}

func newAccumulator(rules Rules, draws int) *accumulator {
	n := len(rules.Categories)
	acc := &accumulator{
		results: make([][3]int, n), values: make([][2][]float64, n),
		won: make([]int, n+1), lost: make([]int, n+1), scratch: make([]Result, n),
		minimum: int64(rules.MinGoalieGames.Value), enforced: rules.MinGoalieGames.Stated,
	}
	for c := range acc.values {
		for t := range acc.values[c] {
			acc.values[c][t] = make([]float64, 0, draws)
		}
	}
	for t := range acc.goalies {
		acc.goalies[t] = make([]float64, 0, draws)
	}
	return acc
}

func (a *accumulator) add(rules Rules, totals [2]Totals) {
	won, lost := 0, 0
	for c, category := range rules.Categories {
		r := Compare(rules, category, totals)
		a.scratch[c] = r
		a.results[c][r+1]++
		switch r {
		case Win:
			won++
		case Loss:
			lost++
		}
		for t := range totals {
			if v, ok := category.Value(totals[t]); ok {
				a.values[c][t] = append(a.values[c][t], v)
			}
		}
	}
	overall := Overall(a.scratch)
	a.overall[overall+1]++
	if a.record != nil {
		a.record.add(overall, won, lost, a.scratch)
	}
	a.won[won]++
	a.lost[lost]++
	for t := range totals {
		games := totals[t][GoalieAppearances]
		a.goalies[t] = append(a.goalies[t], float64(games))
		if a.enforced && games < a.minimum {
			a.below[t]++
		}
	}
}

func (a *accumulator) finish(in Input, odds *Odds) {
	draws := float64(in.Draws)
	share := func(n int) float64 { return float64(n) / draws }
	for c, category := range in.Rules.Categories {
		counts := a.results[c]
		co := CategoryOdds{
			Category: category,
			Loss:     share(counts[Loss+1]), Tie: share(counts[Tie+1]), Win: share(counts[Win+1]),
			MinimumUnknown: category.Goalie() && !in.Rules.MinGoalieGames.Stated,
		}
		co.Swingable = max(co.Win, co.Tie, co.Loss) <= SwingableMaxLikelihood
		for t := range co.Sides {
			side := &co.Sides[t]
			side.Current, side.CurrentDefined = category.Value(in.Teams[t].Current)
			side.Final = distributionOf(a.values[c][t])
			side.Undefined = in.Draws - len(a.values[c][t])
		}
		odds.Categories = append(odds.Categories, co)
	}
	odds.Loss, odds.Tie, odds.Win = share(a.overall[Loss+1]), share(a.overall[Tie+1]), share(a.overall[Win+1])
	odds.CategoriesWon = make([]float64, len(a.won))
	odds.CategoriesLost = make([]float64, len(a.lost))
	for k := range a.won {
		odds.CategoriesWon[k] = share(a.won[k])
		odds.CategoriesLost[k] = share(a.lost[k])
		odds.ExpectedWon += float64(k) * odds.CategoriesWon[k]
		odds.ExpectedLost += float64(k) * odds.CategoriesLost[k]
	}
	for t := range odds.Goalies {
		odds.Goalies[t] = GoalieGames{
			Current:      in.Teams[t].Current[GoalieAppearances],
			Final:        distributionOf(a.goalies[t]),
			BelowMinimum: share(a.below[t]),
		}
	}
}

// Quantiles of a Distribution.
const (
	quantile10 = 0.1
	quantile50 = 0.5
	quantile90 = 0.9
)

// distributionOf summarizes values: mean and the nearest-rank 10th, 50th
// and 90th percentiles; zero when there is none.
func distributionOf(values []float64) Distribution {
	if len(values) == 0 {
		return Distribution{}
	}
	sorted := slices.Sorted(slices.Values(values))
	sum := 0.0
	for _, v := range sorted {
		sum += v
	}
	return Distribution{
		Mean: sum / float64(len(sorted)),
		P10:  nearestRank(sorted, quantile10), P50: nearestRank(sorted, quantile50), P90: nearestRank(sorted, quantile90),
	}
}

func nearestRank(sorted []float64, q float64) float64 {
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}
