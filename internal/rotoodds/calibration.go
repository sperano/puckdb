package rotoodds

import (
	"math"
	"time"
)

// Calibration settings: the central rank intervals whose coverage is
// scored, and the width of the reliability bins of the "finish at rank k or
// better" events.
const (
	IntervalNarrow   = 0.5
	IntervalWide     = 0.8
	ReliabilityWidth = 0.2
)

// Outcome is one team's rank forecast at a cutoff and what happened: its
// place at the cutoff and at the season's end.
type Outcome struct {
	Cutoff   time.Time
	TeamID   int
	Forecast []float64
	Current  Place
	Actual   Place
}

// ReliabilityBin compares the mean forecast probability of the events
// falling in [Low, High) with their observed frequency.
type ReliabilityBin struct {
	Low, High float64
	Count     int
	Forecast  float64
	Observed  float64
}

// Score is one forecast method's accuracy over the outcomes: the mean
// ranked probability score (0 = certain and right; over the cumulative
// probabilities of finishing r-th or better), the mean absolute error of
// the expected rank and the Brier score of finishing first.
type Score struct {
	RPS             float64
	ExpectedRankMAE float64
	FirstBrier      float64
}

// Calibration scores rank forecasts against the season's final places,
// beside two baselines: the current standings held to the end (each team
// keeps its place at the cutoff) and a uniform rank. Ties split places
// evenly, in forecasts and outcomes alike. Coverage is the share of final
// places inside the forecast's central 50% and 80% rank intervals.
type Calibration struct {
	Forecasts      int
	Model          Score
	Current        Score
	Uniform        Score
	CoverageNarrow float64
	CoverageWide   float64
	Reliability    []ReliabilityBin
}

// placeDistribution spreads a place over the n ranks.
func placeDistribution(p Place, n int) []float64 {
	out := make([]float64, n)
	for r := 1; r <= n; r++ {
		out[r-1] = p.share(r)
	}
	return out
}

func uniform(n int) []float64 {
	out := make([]float64, n)
	for r := range out {
		out[r] = 1 / float64(n)
	}
	return out
}

// Calibrate scores the outcomes; zero for none.
func Calibrate(outcomes []Outcome) Calibration {
	cal := Calibration{Forecasts: len(outcomes)}
	if len(outcomes) == 0 {
		return cal
	}
	bins := newBins()
	for _, o := range outcomes {
		n := len(o.Forecast)
		actual := placeDistribution(o.Actual, n)
		cal.Model.add(o.Forecast, actual)
		cal.Current.add(placeDistribution(o.Current, n), actual)
		cal.Uniform.add(uniform(n), actual)
		cal.CoverageNarrow += covered(o.Forecast, actual, IntervalNarrow)
		cal.CoverageWide += covered(o.Forecast, actual, IntervalWide)
		forecastCDF, actualCDF := cumulative(o.Forecast), cumulative(actual)
		for k := range n - 1 {
			bins.add(forecastCDF[k], actualCDF[k])
		}
	}
	count := float64(len(outcomes))
	for _, s := range []*Score{&cal.Model, &cal.Current, &cal.Uniform} {
		s.RPS /= count
		s.ExpectedRankMAE /= count
		s.FirstBrier /= count
	}
	cal.CoverageNarrow /= count
	cal.CoverageWide /= count
	cal.Reliability = bins.finish()
	return cal
}

// add accumulates one forecast's scores against the actual distribution.
func (s *Score) add(forecast, actual []float64) {
	n := len(forecast)
	f, a := cumulative(forecast), cumulative(actual)
	if n > 1 {
		rps := 0.0
		for k := range n - 1 {
			rps += (f[k] - a[k]) * (f[k] - a[k])
		}
		s.RPS += rps / float64(n-1)
	}
	s.ExpectedRankMAE += math.Abs(mean(forecast) - mean(actual))
	s.FirstBrier += (forecast[0] - actual[0]) * (forecast[0] - actual[0])
}

func cumulative(p []float64) []float64 {
	out := make([]float64, len(p))
	sum := 0.0
	for r, v := range p {
		sum += v
		out[r] = sum
	}
	return out
}

// mean is the expected rank of a distribution over ranks 1..n.
func mean(p []float64) float64 {
	m := 0.0
	for r, v := range p {
		m += float64(r+1) * v
	}
	return m
}

// cdfTolerance absorbs rounding in cumulative sums compared with a level.
const cdfTolerance = 1e-9

// interval is the forecast's central rank interval of the level: from the
// first rank whose cumulative probability reaches (1-level)/2 to the first
// reaching 1-(1-level)/2 (1-based, inclusive).
func interval(forecast []float64, level float64) (lo, hi int) {
	tail := (1 - level) / 2
	cdf := cumulative(forecast)
	lo, hi = len(cdf), len(cdf)
	for r := len(cdf) - 1; r >= 0; r-- {
		if cdf[r] >= tail-cdfTolerance {
			lo = r + 1
		}
		if cdf[r] >= 1-tail-cdfTolerance {
			hi = r + 1
		}
	}
	return lo, hi
}

// covered is the share of the actual place's mass inside the interval.
func covered(forecast, actual []float64, level float64) float64 {
	lo, hi := interval(forecast, level)
	share := 0.0
	for r := lo; r <= hi; r++ {
		share += actual[r-1]
	}
	return share
}

type bins struct {
	count    []int
	forecast []float64
	observed []float64
}

func binCount() int { return int(math.Round(1 / ReliabilityWidth)) }

func newBins() *bins {
	n := binCount()
	return &bins{count: make([]int, n), forecast: make([]float64, n), observed: make([]float64, n)}
}

func (b *bins) add(forecast, observed float64) {
	i := min(int(math.Floor(forecast/ReliabilityWidth+cdfTolerance)), len(b.count)-1)
	b.count[i]++
	b.forecast[i] += forecast
	b.observed[i] += observed
}

func (b *bins) finish() []ReliabilityBin {
	out := make([]ReliabilityBin, len(b.count))
	for i := range out {
		out[i] = ReliabilityBin{Low: float64(i) * ReliabilityWidth, High: float64(i+1) * ReliabilityWidth, Count: b.count[i]}
		if b.count[i] > 0 {
			out[i].Forecast = b.forecast[i] / float64(b.count[i])
			out[i].Observed = b.observed[i] / float64(b.count[i])
		}
	}
	return out
}
