package matchupodds

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPairedChangeIsTheMeanDifferenceAndItsStandardError(t *testing.T) {
	before := []float64{0, 0, 1, 1}
	after := []float64{1, 0, 1, 1}

	c := pairedChange(len(before), func(d int) float64 { return before[d] }, func(d int) float64 { return after[d] })

	// Differences 1, 0, 0, 0: mean 0.25, sample SD sqrt(0.25), SE = 0.5/2.
	assert.Equal(t, 0.25, c.Delta)
	assert.InDelta(t, 0.25, c.StdErr, 1e-12)
}

func TestPairedChangeOfIdenticalDrawsIsExactlyZero(t *testing.T) {
	values := []float64{0, 1, 0.5, 1}
	same := func(d int) float64 { return values[d] }

	assert.Equal(t, Change{}, pairedChange(len(values), same, same))
	assert.Equal(t, Change{}, pairedChange(0, same, same), "no draw")
}

func TestStandardErrorNeedsTwoValues(t *testing.T) {
	assert.Zero(t, standardError([]float64{3}, 3))
	assert.InDelta(t, math.Sqrt(2)/math.Sqrt(2), standardError([]float64{1, 3}, 2), 1e-12, "SD sqrt(2) over sqrt(2)")
	assert.InDelta(t, 0.5/2, meanStdErr(4, func(d int) float64 { return []float64{0, 0, 0, 1}[d] }), 1e-12)
}

func TestChangeLabelsNoiseAndMateriality(t *testing.T) {
	cases := []struct {
		name             string
		change           Change
		beyond, material bool
		verdict          Verdict
		label            string
	}{
		{"no change", Change{}, false, false, VerdictNoClearChange, ""},
		{"within two standard errors", Change{Delta: 0.05, StdErr: 0.03}, false, false, VerdictNoClearChange, ", noise"},
		{"exactly two standard errors", Change{Delta: 0.06, StdErr: 0.03}, false, false, VerdictNoClearChange, ", noise"},
		{"beyond noise but under a point", Change{Delta: -0.005, StdErr: 0.001}, true, false, VerdictNoClearChange, ", negligible"},
		{"every draw moved the same way", Change{Delta: 0.2}, true, true, VerdictBetter, ""},
		{"material gain", Change{Delta: 0.05, StdErr: 0.01}, true, true, VerdictBetter, ""},
		{"material loss", Change{Delta: -0.05, StdErr: 0.01}, true, true, VerdictWorse, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.beyond, tc.change.BeyondNoise())
			assert.Equal(t, tc.material, tc.change.Material())
			assert.Equal(t, tc.verdict, verdictOf(tc.change))
			assert.Equal(t, tc.label, changeLabel(tc.change))
		})
	}
}

func TestCompareDrawsPairsEveryQuantityDrawByDraw(t *testing.T) {
	rules := testRules(t)
	goals := rules.Categories[0]
	base := newDrawResults(1, 2)
	base.add(Loss, 0, 1, []Result{Loss})
	base.add(Tie, 0, 0, []Result{Tie})
	scenario := newDrawResults(1, 2)
	scenario.add(Win, 1, 0, []Result{Win})
	scenario.add(Tie, 0, 0, []Result{Tie})

	change := compareDraws([]Category{goals}, base, scenario)

	assert.Equal(t, Change{Delta: 0.5, StdErr: 0.5}, change.Win)
	assert.Equal(t, Change{}, change.Tie)
	assert.Equal(t, Change{Delta: -0.5, StdErr: 0.5}, change.Loss)
	assert.Equal(t, Change{Delta: 0.5, StdErr: 0.5}, change.Points, "loss to win is one point in one of two draws")
	assert.Equal(t, Change{Delta: 0.5, StdErr: 0.5}, change.ExpectedWon)
	assert.Equal(t, Change{Delta: -0.5, StdErr: 0.5}, change.ExpectedLost)
	assert.Equal(t, 0.5, change.ChangedDraws)
	assert.Equal(t, []CategoryChange{{Category: goals, Win: Change{Delta: 0.5, StdErr: 0.5},
		Loss: Change{Delta: -0.5, StdErr: 0.5}, Points: Change{Delta: 0.5, StdErr: 0.5}}}, change.Categories)
}

func TestSimulateRecordsTheResultsItCounts(t *testing.T) {
	in := renderFixtureInput(t)

	odds, draws, err := simulate(in, true)

	assert.NoError(t, err)
	wins := 0
	for _, r := range draws.overall {
		if r == Win {
			wins++
		}
	}
	assert.Len(t, draws.overall, in.Draws)
	assert.Equal(t, odds.Win, float64(wins)/float64(in.Draws))
	assert.Len(t, draws.won, in.Draws)
	assert.Len(t, draws.lost, in.Draws)
	assert.InDelta(t, odds.ExpectedWon, mean(draws.won), floatTolerance, "won counts are Teams[0]'s categories won")
	assert.InDelta(t, odds.ExpectedLost, mean(draws.lost), floatTolerance, "lost counts are Teams[0]'s categories lost")
	for c := range in.Rules.Categories {
		require.Len(t, draws.categories[c], in.Draws)
		assert.InDelta(t, odds.Categories[c].Win, share(draws.categories[c], Win), floatTolerance, "category %d wins", c)
		assert.InDelta(t, odds.Categories[c].Loss, share(draws.categories[c], Loss), floatTolerance, "category %d losses", c)
	}
	_, none, err := simulate(in, false)
	assert.NoError(t, err)
	assert.Nil(t, none)
}

// floatTolerance absorbs summation-order differences between the
// accumulator's probabilities and the recorded draws.
const floatTolerance = 1e-12

func mean(values []int) float64 {
	sum := 0
	for _, v := range values {
		sum += v
	}
	return float64(sum) / float64(len(values))
}

func share(results []Result, want Result) float64 {
	n := 0
	for _, r := range results {
		if r == want {
			n++
		}
	}
	return float64(n) / float64(len(results))
}
