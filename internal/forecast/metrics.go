package forecast

import (
	"math"
	"slices"
)

// PITBins is the number of equal-width bins of a PIT histogram.
const PITBins = 10

// Central interval bounds of the coverage metrics, as PIT values: an
// outcome is inside the central 50% (80%) interval when its PIT lies in
// [0.25, 0.75] ([0.10, 0.90]).
const (
	central50Low  = 0.25
	central50High = 0.75
	central80Low  = 0.10
	central80High = 0.90
)

// score accumulates one model's scoring of one statistic.
type score struct {
	n          int
	absError   float64
	crps       float64
	inside50   int
	inside80   int
	pit        [PITBins]int
	sumMean    float64
	sumOutcome float64
}

// add scores outcome against samples (sorted in place). u is the uniform
// variate of the randomized PIT, which spreads a discrete outcome's
// probability mass across its step so a calibrated forecast's PIT is
// uniform.
func (s *score) add(samples []float64, outcome, u float64) {
	if len(samples) == 0 {
		return
	}
	slices.Sort(samples)
	mean, below, equal := 0.0, 0, 0
	for _, x := range samples {
		mean += x
		switch {
		case x < outcome:
			below++
		case x == outcome:
			equal++
		}
	}
	n := float64(len(samples))
	mean /= n
	pit := (float64(below) + u*float64(equal)) / n
	s.n++
	s.absError += math.Abs(mean - outcome)
	s.crps += crps(samples, outcome)
	s.sumMean += mean
	s.sumOutcome += outcome
	if pit >= central50Low && pit <= central50High {
		s.inside50++
	}
	if pit >= central80Low && pit <= central80High {
		s.inside80++
	}
	s.pit[min(int(pit*PITBins), PITBins-1)]++
}

// crps is the continuous ranked probability score of sorted samples at
// outcome: E|X-y| - E|X-X'|/2, with E|X-X'| from the order statistics.
func crps(sorted []float64, outcome float64) float64 {
	n := float64(len(sorted))
	absolute, spread := 0.0, 0.0
	for i, x := range sorted {
		absolute += math.Abs(x - outcome)
		spread += (2*float64(i+1) - n - 1) * x
	}
	return absolute/n - spread/(n*n)
}

// Metric is one model's held-out scoring of one statistic over N
// observations (players, or clubs for a club total): mean absolute error of
// the forecast mean, mean CRPS, the share of outcomes inside the central
// 50% and 80% intervals (by randomized PIT; a calibrated forecast scores
// 0.5 and 0.8), the PIT histogram, and the mean forecast and outcome
// (their gap is the bias).
type Metric struct {
	Model       string
	Scope       string
	Stat        string
	N           int
	MAE         float64
	CRPS        float64
	Coverage50  float64
	Coverage80  float64
	PIT         [PITBins]int
	MeanFcst    float64
	MeanOutcome float64
}

func (s score) metric(model, scope, stat string) Metric {
	m := Metric{Model: model, Scope: scope, Stat: stat, N: s.n, PIT: s.pit}
	if s.n == 0 {
		return m
	}
	n := float64(s.n)
	m.MAE, m.CRPS = s.absError/n, s.crps/n
	m.Coverage50, m.Coverage80 = float64(s.inside50)/n, float64(s.inside80)/n
	m.MeanFcst, m.MeanOutcome = s.sumMean/n, s.sumOutcome/n
	return m
}

// PITDeviation is the largest absolute gap between a PIT bin's share and
// the uniform share 1/PITBins: zero for a perfectly calibrated forecast.
func (m Metric) PITDeviation() float64 {
	if m.N == 0 {
		return 0
	}
	worst := 0.0
	for _, count := range m.PIT {
		worst = max(worst, math.Abs(float64(count)/float64(m.N)-1.0/PITBins))
	}
	return worst
}
