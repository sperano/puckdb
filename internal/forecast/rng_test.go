package forecast

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

const rngDraws = 200_000

// moments returns the sample mean and variance of n draws of f.
func moments(n int, f func() float64) (mean, variance float64) {
	values := make([]float64, n)
	for i := range values {
		values[i] = f()
		mean += values[i]
	}
	mean /= float64(n)
	for _, v := range values {
		variance += (v - mean) * (v - mean)
	}
	return mean, variance / float64(n)
}

func TestPoissonMoments(t *testing.T) {
	tests := []struct {
		name string
		mean float64
		tol  float64
	}{
		{"inversion small mean", 0.5, 0.02},
		{"inversion near limit", 9.5, 0.08},
		{"ptrs at limit", 10, 0.08},
		{"ptrs large mean", 100, 0.3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSampler(7, 1)
			mean, variance := moments(rngDraws, func() float64 { return float64(s.poisson(tt.mean)) })
			require.InDelta(t, tt.mean, mean, tt.tol)
			require.InDelta(t, tt.mean, variance, tt.tol*8)
		})
	}
}

func TestPoissonDegenerateMeans(t *testing.T) {
	s := newSampler(1, 1)
	for _, mean := range []float64{0, -3, math.NaN()} {
		require.Equal(t, 0, s.poisson(mean), "mean %v", mean)
	}
}

func TestGammaMean(t *testing.T) {
	tests := []struct {
		name  string
		shape float64
		tol   float64
	}{
		{"shape below one", 0.4, 0.01},
		{"shape above one", 3.5, 0.03},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSampler(11, 2)
			mean, variance := moments(rngDraws, func() float64 { return s.gamma(tt.shape) })
			require.InDelta(t, tt.shape, mean, tt.tol)
			require.InDelta(t, tt.shape, variance, tt.tol*6)
		})
	}
}

func TestGammaNonPositiveShapeIsZero(t *testing.T) {
	s := newSampler(1, 1)
	require.Equal(t, 0.0, s.gamma(0))
	require.Equal(t, 0.0, s.gamma(-2))
}

func TestGammaRateMean(t *testing.T) {
	s := newSampler(3, 3)
	mean, _ := moments(rngDraws, func() float64 { return s.gammaRate(6, 4) })
	require.InDelta(t, 1.5, mean, 0.01)
}

func TestMeanOneGamma(t *testing.T) {
	s := newSampler(5, 5)
	require.Equal(t, 1.0, s.meanOneGamma(0))
	mean, variance := moments(rngDraws, func() float64 { return s.meanOneGamma(25) })
	require.InDelta(t, 1.0, mean, 0.005)
	require.InDelta(t, 1.0/25, variance, 0.003)
}

func TestBetaMean(t *testing.T) {
	s := newSampler(9, 9)
	mean, _ := moments(rngDraws, func() float64 { return s.beta(2, 6) })
	require.InDelta(t, 0.25, mean, 0.003)
}

func TestBetaDegenerateParameters(t *testing.T) {
	s := newSampler(1, 1)
	require.Equal(t, 0.5, s.beta(0, 0))
	require.Equal(t, 0.5, s.beta(-1, 0))
	require.Equal(t, 1.0, s.beta(3, 0), "all weight on a")
	require.Equal(t, 0.0, s.beta(0, 3), "all weight on b")
}

func TestBinomial(t *testing.T) {
	s := newSampler(13, 1)
	require.Equal(t, 0, s.binomial(0, 0.5))
	require.Equal(t, 0, s.binomial(-4, 0.5))
	require.Equal(t, 0, s.binomial(20, 0))
	require.Equal(t, 20, s.binomial(20, 1))
	sum := 0
	for range rngDraws {
		k := s.binomial(10, 0.3)
		require.GreaterOrEqual(t, k, 0)
		require.LessOrEqual(t, k, 10)
		sum += k
	}
	require.InDelta(t, 3.0, float64(sum)/rngDraws, 0.02)
}

func TestBernoulliAndUniform(t *testing.T) {
	s := newSampler(2, 2)
	require.False(t, s.bernoulli(0))
	require.True(t, s.bernoulli(1))
	mean, _ := moments(rngDraws, s.uniform)
	require.InDelta(t, 0.5, mean, 0.005)
}

func TestSamplerStreams(t *testing.T) {
	seq := func(seed, stream uint64) []float64 {
		s := newSampler(seed, stream)
		out := make([]float64, 5)
		for i := range out {
			out[i] = s.uniform()
		}
		return out
	}
	require.Equal(t, seq(4, 1), seq(4, 1))
	require.NotEqual(t, seq(4, 1), seq(4, 2))
	require.NotEqual(t, seq(4, 1), seq(5, 1))
}
