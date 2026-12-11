package rotoodds

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCalibrateScoresAPerfectForecast(t *testing.T) {
	outcomes := []Outcome{
		{TeamID: 1, Forecast: []float64{1, 0, 0}, Current: Place{Better: 2}, Actual: Place{}},
		{TeamID: 2, Forecast: []float64{0, 1, 0}, Current: Place{}, Actual: Place{Better: 1}},
	}

	cal := Calibrate(outcomes)

	assert.Equal(t, 2, cal.Forecasts)
	assert.Equal(t, Score{}, cal.Model)
	assert.Equal(t, 1.0, cal.CoverageNarrow)
	assert.Equal(t, 1.0, cal.CoverageWide)
	// Team 1 held third at the cutoff: cumulative (0, 0) against (1, 1), RPS 1;
	// team 2 held first: (1, 1) against (0, 1), RPS 1/2.
	assert.InDelta(t, 0.75, cal.Current.RPS, probDelta)
	assert.InDelta(t, 1.5, cal.Current.ExpectedRankMAE, probDelta)
	assert.InDelta(t, 1.0, cal.Current.FirstBrier, probDelta)
	// Uniform: cumulative (1/3, 2/3) against (1, 1) and (0, 1).
	assert.InDelta(t, ((4.0/9+1.0/9)/2+(1.0/9+1.0/9)/2)/2, cal.Uniform.RPS, probDelta)
}

func TestCalibrateSplitsTiedActualPlaces(t *testing.T) {
	cal := Calibrate([]Outcome{{Forecast: []float64{0.5, 0.5}, Actual: Place{Tied: 1}}})

	assert.Zero(t, cal.Model.RPS, "a tie for first holds half of each place, as forecast")
	assert.Zero(t, cal.Model.FirstBrier)
	assert.Equal(t, 1.0, cal.CoverageWide)
}

func TestCalibrateReliabilityBinsTheRankEvents(t *testing.T) {
	cal := Calibrate([]Outcome{
		{Forecast: []float64{0.1, 0.3, 0.6}, Actual: Place{Better: 2}}, // events P(<=1) = .1 (no), P(<=2) = .4 (no)
		{Forecast: []float64{0.9, 0.1, 0}, Actual: Place{}},            // .9 (yes), 1.0 (yes)
	})

	assert.Equal(t, []ReliabilityBin{
		{Low: 0, High: 0.2, Count: 1, Forecast: 0.1, Observed: 0},
		{Low: 0.2, High: 0.4, Count: 0},
		{Low: 0.4, High: 0.6, Count: 1, Forecast: 0.4, Observed: 0},
		{Low: 0.6, High: 0.8, Count: 0},
		{Low: 0.8, High: 1.0, Count: 2, Forecast: 0.95, Observed: 1},
	}, roundBins(cal.Reliability))
}

func TestIntervalAndCoverage(t *testing.T) {
	forecast := []float64{0.05, 0.2, 0.5, 0.2, 0.05}

	lo, hi := interval(forecast, IntervalWide)
	assert.Equal(t, [2]int{2, 4}, [2]int{lo, hi}, "10th to 90th percentile")
	lo, hi = interval(forecast, IntervalNarrow)
	assert.Equal(t, [2]int{2, 3}, [2]int{lo, hi}, "cumulative .05/.25/.75: the 25th percentile is reached at rank 2, the 75th at rank 3")
	assert.Equal(t, 0.0, covered(forecast, placeDistribution(Place{}, 5), IntervalWide), "a first place is outside")
	assert.Equal(t, 0.5, covered(forecast, placeDistribution(Place{Better: 3, Tied: 1}, 5), IntervalWide), "tied 4th-5th: half inside")
}

func TestCalibrateOfNothing(t *testing.T) {
	assert.Equal(t, Calibration{}, Calibrate(nil))
}

func roundBins(bins []ReliabilityBin) []ReliabilityBin {
	round := func(v float64) float64 { return float64(int64(v*1e9+0.5)) / 1e9 }
	out := make([]ReliabilityBin, len(bins))
	for i, b := range bins {
		out[i] = ReliabilityBin{Low: round(b.Low), High: round(b.High), Count: b.Count, Forecast: round(b.Forecast), Observed: round(b.Observed)}
	}
	return out
}

func TestReliabilityBinsPutABoundaryInTheUpperBin(t *testing.T) {
	b := newBins()
	for _, forecast := range []float64{0.2, 0.4, 0.6, 0.8, 1.0} {
		b.add(forecast, 1)
	}

	got := b.finish()

	// 0.6/0.2 is 2.9999999999999996 in float64: 0.6 still opens the 0.6-0.8 bin.
	assert.Equal(t, []int{0, 1, 1, 1, 2}, []int{got[0].Count, got[1].Count, got[2].Count, got[3].Count, got[4].Count})
}
