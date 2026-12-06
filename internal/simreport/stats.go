package simreport

import (
	"math"
	"sort"
)

// tCritical975 is Student's t 0.975 quantile by degrees of freedom 1..30:
// a two-sided 95% interval of a mean from a small sample.
var tCritical975 = [...]float64{
	12.706, 4.303, 3.182, 2.776, 2.571, 2.447, 2.365, 2.306, 2.262, 2.228,
	2.201, 2.179, 2.160, 2.145, 2.131, 2.120, 2.110, 2.101, 2.093, 2.086,
	2.080, 2.074, 2.069, 2.064, 2.060, 2.056, 2.052, 2.048, 2.045, 2.042,
}

// tCriticalSteps continues tCritical975 past 30 degrees of freedom: the
// quantile at the step's df is used up to the next step (conservative,
// the quantile decreasing with df).
var tCriticalSteps = []struct {
	df int
	t  float64
}{
	{df: 40, t: 2.021},
	{df: 60, t: 2.000},
	{df: 120, t: 1.980},
}

// tCritical returns the t 0.975 quantile for df >= 1, rounded toward the
// wider interval between tabulated values (df >= 120 uses df 120's, which
// is within 0.02 of the normal quantile).
func tCritical(df int) float64 {
	if df <= len(tCritical975) {
		return tCritical975[df-1]
	}
	t := tCritical975[len(tCritical975)-1]
	for _, s := range tCriticalSteps {
		if df < s.df {
			return t
		}
		t = s.t
	}
	return t
}

// Estimate is a sample mean with its spread: SD and the 95% interval are
// nil below two observations, where neither is defined.
type Estimate struct {
	N      int      `json:"n"`
	Mean   float64  `json:"mean"`
	SD     *float64 `json:"sd,omitempty"`
	CILow  *float64 `json:"ci_low,omitempty"`
	CIHigh *float64 `json:"ci_high,omitempty"`
}

// estimate summarizes xs: mean, sample standard deviation and the
// t-based 95% interval of the mean. An empty sample is N 0, mean 0.
func estimate(xs []float64) Estimate {
	e := Estimate{N: len(xs)}
	if e.N == 0 {
		return e
	}
	var sum float64
	for _, x := range xs {
		sum += x
	}
	e.Mean = sum / float64(e.N)
	if e.N < 2 {
		return e
	}
	var ss float64
	for _, x := range xs {
		d := x - e.Mean
		ss += d * d
	}
	sd := math.Sqrt(ss / float64(e.N-1))
	half := tCritical(e.N-1) * sd / math.Sqrt(float64(e.N))
	low, high := e.Mean-half, e.Mean+half
	e.SD, e.CILow, e.CIHigh = &sd, &low, &high
	return e
}

// ranks gives each value its rank, 1 = highest, tied values sharing the
// mean of the ranks they span (two tied for first both rank 1.5).
func ranks(values []float64) []float64 {
	idx := make([]int, len(values))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return values[idx[a]] > values[idx[b]] })
	out := make([]float64, len(values))
	for start := 0; start < len(idx); {
		end := start + 1
		for end < len(idx) && values[idx[end]] == values[idx[start]] {
			end++
		}
		// Ranks start+1 .. end, averaged.
		mean := float64(start+1+end) / 2
		for _, i := range idx[start:end] {
			out[i] = mean
		}
		start = end
	}
	return out
}

// winShares gives each value its share of first place: 1 for a sole
// leader, 1/k to each of k tied leaders, 0 to the others.
func winShares(values []float64) []float64 {
	out := make([]float64, len(values))
	if len(values) == 0 {
		return out
	}
	best := math.Inf(-1)
	for _, v := range values {
		best = math.Max(best, v)
	}
	var leaders int
	for _, v := range values {
		if v == best {
			leaders++
		}
	}
	for i, v := range values {
		if v == best {
			out[i] = 1 / float64(leaders)
		}
	}
	return out
}
