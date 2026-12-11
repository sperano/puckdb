package matchupodds

import "math"

// Interpreting a scenario's change against the baseline.
const (
	// NoiseZ is how many Monte Carlo standard errors a paired change must
	// exceed to be told apart from simulation noise (about 95% two-sided).
	NoiseZ = 2.0
	// MinMaterialChange is the smallest change of a probability (or of the
	// expected matchup points) a verdict counts: below it a change is too
	// small to act on whatever the draws say, since the model's own error
	// (not in the standard error) is larger.
	MinMaterialChange = 0.01
)

// Points of a matchup or category result: the share of it a team takes.
const (
	winPoints  = 1.0
	tiePoints  = 0.5
	lossPoints = 0.0
)

// drawResults are each draw's results for Teams[0], kept so two
// simulations of the same draws can be paired.
type drawResults struct {
	overall    []Result
	won, lost  []int
	categories [][]Result // [category][draw]
}

func newDrawResults(categories, draws int) *drawResults {
	r := &drawResults{
		overall: make([]Result, 0, draws), won: make([]int, 0, draws), lost: make([]int, 0, draws),
		categories: make([][]Result, categories),
	}
	for c := range r.categories {
		r.categories[c] = make([]Result, 0, draws)
	}
	return r
}

func (r *drawResults) add(overall Result, won, lost int, categories []Result) {
	r.overall = append(r.overall, overall)
	r.won, r.lost = append(r.won, won), append(r.lost, lost)
	for c, result := range categories {
		r.categories[c] = append(r.categories[c], result)
	}
}

// points is the share of a result a team takes: a win 1, a tie half.
func points(r Result) float64 {
	switch r {
	case Win:
		return winPoints
	case Tie:
		return tiePoints
	}
	return lossPoints
}

func is(want Result) func(Result) float64 {
	return func(r Result) float64 {
		if r == want {
			return 1
		}
		return 0
	}
}

// Change is a scenario's paired change of one quantity: its mean over the
// draws minus the baseline's on the same draws, and the Monte Carlo
// standard error of that mean difference. The standard error covers only
// the simulation's sampling noise, not the forecast model's error.
type Change struct {
	Delta  float64
	StdErr float64
}

// BeyondNoise reports whether the change exceeds NoiseZ standard errors:
// more draws would not be expected to erase it.
func (c Change) BeyondNoise() bool {
	return c.Delta != 0 && math.Abs(c.Delta) > NoiseZ*c.StdErr
}

// Material reports whether the change is beyond noise and at least
// MinMaterialChange.
func (c Change) Material() bool {
	return c.BeyondNoise() && math.Abs(c.Delta) >= MinMaterialChange
}

// pairedChange is the mean and standard error of after(d) - before(d) over
// n draws.
func pairedChange(n int, before, after func(d int) float64) Change {
	if n == 0 {
		return Change{}
	}
	diffs := make([]float64, n)
	mean := 0.0
	for d := range n {
		diffs[d] = after(d) - before(d)
		mean += diffs[d]
	}
	mean /= float64(n)
	return Change{Delta: mean, StdErr: standardError(diffs, mean)}
}

// standardError is the sample standard deviation of values over the square
// root of their count; zero for fewer than two values.
func standardError(values []float64, mean float64) float64 {
	n := len(values)
	if n < 2 {
		return 0
	}
	sum := 0.0
	for _, v := range values {
		sum += (v - mean) * (v - mean)
	}
	return math.Sqrt(sum/float64(n-1)) / math.Sqrt(float64(n))
}

// meanStdErr is the Monte Carlo standard error of the mean of f over n
// draws: the baseline's own uncertainty.
func meanStdErr(n int, f func(d int) float64) float64 {
	values := make([]float64, n)
	mean := 0.0
	for d := range n {
		values[d] = f(d)
		mean += values[d]
	}
	if n > 0 {
		mean /= float64(n)
	}
	return standardError(values, mean)
}

// OddsChange is a scenario's paired change against the baseline.
type OddsChange struct {
	Win, Tie, Loss Change
	// Points is the change of the matchup points expected: P(win) plus
	// half P(tie).
	Points                    Change
	ExpectedWon, ExpectedLost Change
	// ChangedDraws is the share of draws whose matchup result differs.
	ChangedDraws float64
	Categories   []CategoryChange
}

// CategoryChange is one category's paired change.
type CategoryChange struct {
	Category  Category
	Win, Loss Change
	// Points is the change of P(win) plus half P(tie).
	Points Change
}

// compareDraws pairs a scenario's draws with the baseline's.
func compareDraws(categories []Category, base, scenario *drawResults) OddsChange {
	n := len(base.overall)
	overall := func(r *drawResults, f func(Result) float64) func(int) float64 {
		return func(d int) float64 { return f(r.overall[d]) }
	}
	pair := func(f func(Result) float64) Change {
		return pairedChange(n, overall(base, f), overall(scenario, f))
	}
	count := func(of func(*drawResults) []int) Change {
		return pairedChange(n, func(d int) float64 { return float64(of(base)[d]) }, func(d int) float64 { return float64(of(scenario)[d]) })
	}
	change := OddsChange{
		Win: pair(is(Win)), Tie: pair(is(Tie)), Loss: pair(is(Loss)), Points: pair(points),
		ExpectedWon:  count(func(r *drawResults) []int { return r.won }),
		ExpectedLost: count(func(r *drawResults) []int { return r.lost }),
	}
	changed := 0
	for d := range n {
		if base.overall[d] != scenario.overall[d] {
			changed++
		}
	}
	if n > 0 {
		change.ChangedDraws = float64(changed) / float64(n)
	}
	for c, category := range categories {
		of := func(r *drawResults, f func(Result) float64) func(int) float64 {
			return func(d int) float64 { return f(r.categories[c][d]) }
		}
		catPair := func(f func(Result) float64) Change { return pairedChange(n, of(base, f), of(scenario, f)) }
		change.Categories = append(change.Categories, CategoryChange{
			Category: category, Win: catPair(is(Win)), Loss: catPair(is(Loss)), Points: catPair(points),
		})
	}
	return change
}

// Verdict sums up a scenario against the baseline by its matchup points.
type Verdict string

// Verdicts: a material change beyond simulation noise either way, or none.
const (
	VerdictBetter        Verdict = "better"
	VerdictWorse         Verdict = "worse"
	VerdictNoClearChange Verdict = "no_clear_change"
)

func verdictOf(points Change) Verdict {
	switch {
	case !points.Material():
		return VerdictNoClearChange
	case points.Delta > 0:
		return VerdictBetter
	}
	return VerdictWorse
}
