package usagechange

import (
	"math"
	"time"

	"github.com/sperano/puckdb/internal/usagefeature"
)

// sample is one game of a window for one metric.
type sample struct {
	gameID int64
	teamID int64
	date   time.Time
	obs    usagefeature.Observation
}

// estimate is a window's ratio of sums and the variance of that ratio
// (raw units, before scaling).
type estimate struct {
	num, den float64
	covered  int
	ratio    float64
	variance float64
}

// coveredSamples returns the samples whose input exists.
func coveredSamples(samples []sample) []sample {
	var out []sample
	for _, s := range samples {
		if s.obs.Covered {
			out = append(out, s)
		}
	}
	return out
}

func sums(samples []sample) (num, den float64) {
	for _, s := range samples {
		num += s.obs.Numerator
		den += s.obs.Denominator
	}
	return num, den
}

// ratioEstimate is the ratio of sums R = Σx / Σd over n games, with the
// ratio estimator's variance Σ(x - R·d)² / ((n-1)·n·d̄²): for a per-game
// metric (d = 1) the variance of a mean, for a rate or a share the same
// spread weighted by each game's denominator. den must be positive and
// n at least 2.
func ratioEstimate(samples []sample) estimate {
	num, den := sums(samples)
	n := float64(len(samples))
	e := estimate{num: num, den: den, covered: len(samples), ratio: num / den}
	var ss float64
	for _, s := range samples {
		r := s.obs.Numerator - e.ratio*s.obs.Denominator
		ss += r * r
	}
	meanDen := den / n
	e.variance = ss / ((n - 1) * n * meanDen * meanDen)
	return e
}

// binaryEstimate is the share of games with a 1, with the Agresti-Caffo
// variance (one success and one failure added), which stays positive when
// every game is the same.
func binaryEstimate(samples []sample) estimate {
	num, den := sums(samples)
	e := estimate{num: num, den: den, covered: len(samples), ratio: num / den}
	adjusted := (num + 1) / (den + 2)
	e.variance = adjusted * (1 - adjusted) / (den + 2)
	return e
}

// difference is Delta = recent - baseline in metric units with its
// standard error, floored at the metric's resolution, and z.
func difference(def metricDef, base, recent estimate) (delta, stdErr, z float64) {
	delta = (recent.ratio - base.ratio) * def.scale
	stdErr = math.Max(math.Sqrt(base.variance+recent.variance)*def.scale, def.resolution)
	return delta, stdErr, delta / stdErr
}
