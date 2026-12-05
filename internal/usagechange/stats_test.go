package usagechange

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func samplesOf(pairs ...[2]float64) []sample {
	out := make([]sample, len(pairs))
	for i, p := range pairs {
		out[i] = sample{obs: obs(p[0], p[1])}
	}
	return out
}

func TestRatioEstimate_WeightsGamesByDenominator(t *testing.T) {
	// Shots over TOI seconds: R = 6/3000 = 0.002; residuals x - R·d:
	// game 1: 1 - 0.002·1000 = -1, game 2: 5 - 0.002·2000 = 1.
	e := ratioEstimate(samplesOf([2]float64{1, 1000}, [2]float64{5, 2000}))
	assert.InDelta(t, 0.002, e.ratio, delta)
	// Σr² = 2, n = 2, d̄ = 1500: 2 / (1·2·1500²).
	assert.InDelta(t, 2/(2*1500.0*1500), e.variance, delta)
	assert.Equal(t, 2, e.covered)
}

func TestRatioEstimate_PerGameIsTheVarianceOfTheMean(t *testing.T) {
	e := ratioEstimate(samplesOf([2]float64{10, 1}, [2]float64{14, 1}, [2]float64{12, 1}))
	assert.InDelta(t, 12, e.ratio, delta)
	assert.InDelta(t, (4.0+4)/2/3, e.variance, delta)
}

func TestBinaryEstimate_StaysPositiveWhenEveryGameIsTheSame(t *testing.T) {
	e := binaryEstimate(samplesOf([2]float64{1, 1}, [2]float64{1, 1}, [2]float64{1, 1}))
	assert.InDelta(t, 1, e.ratio, delta)
	assert.InDelta(t, 0.8*0.2/5, e.variance, delta)
}

func TestDifference_FloorsTheStandardErrorAtTheResolution(t *testing.T) {
	def := skaterMetrics[0]
	d, se, z := difference(def, estimate{ratio: 900}, estimate{ratio: 1020})
	assert.InDelta(t, 2, d, delta)
	assert.InDelta(t, resolutionMinutes, se, delta)
	assert.InDelta(t, 2/resolutionMinutes, z, delta)
}
