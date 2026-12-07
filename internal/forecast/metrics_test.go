package forecast

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// bruteCRPS is E|X-y| - E|X-X'|/2 over every ordered pair of samples.
func bruteCRPS(samples []float64, outcome float64) float64 {
	n := float64(len(samples))
	abs, pairs := 0.0, 0.0
	for _, x := range samples {
		abs += math.Abs(x - outcome)
		for _, z := range samples {
			pairs += math.Abs(x - z)
		}
	}
	return abs/n - pairs/(n*n)/2
}

func TestCRPSMatchesBruteForce(t *testing.T) {
	tests := []struct {
		name    string
		sorted  []float64
		outcome float64
	}{
		{"single sample", []float64{3}, 5},
		{"outcome below", []float64{1, 2, 3, 4}, 0},
		{"outcome inside", []float64{1, 2, 3, 4}, 2.5},
		{"outcome above", []float64{1, 2, 3, 4}, 9},
		{"ties", []float64{0, 0, 1, 1, 1, 4}, 1},
		{"constant", []float64{2, 2, 2}, 2},
		{"uneven", []float64{-3, 0.5, 0.7, 8, 11}, 4.25},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.InDelta(t, bruteCRPS(tt.sorted, tt.outcome), crps(tt.sorted, tt.outcome), 1e-12)
		})
	}
}

func TestCRPSHandValue(t *testing.T) {
	// E|X-0| = 2.5; the 12 ordered pairs differ by 20 in all, so E|X-X'| = 20/16.
	require.InDelta(t, 2.5-0.625, crps([]float64{1, 2, 3, 4}, 0), 1e-12)
	require.InDelta(t, 0.0, crps([]float64{2, 2, 2}, 2), 1e-12)
}

func TestScoreAddPITBins(t *testing.T) {
	ten := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	tests := []struct {
		name      string
		samples   []float64
		outcome   float64
		u         float64
		bin       int
		in50, in8 int
	}{
		{"below every sample", []float64{1, 2, 3, 4}, 0, 0.7, 0, 0, 0},
		{"above every sample", []float64{1, 2, 3, 4}, 10, 0.7, 9, 0, 0},
		{"ties spread by u, middle", []float64{1, 2, 2, 3}, 2, 0.5, 5, 1, 1},
		{"ties, u zero: lower 50% edge", []float64{1, 2, 2, 3}, 2, 0, 2, 1, 1},
		{"ties, u one: upper 50% edge", []float64{1, 2, 2, 3}, 2, 1, 7, 1, 1},
		{"lower 80% edge", ten, 1.5, 0.3, 1, 0, 1},
		{"upper 80% edge", ten, 9.5, 0.3, 9, 0, 1},
		{"inside 80% only", ten, 2.5, 0.3, 2, 0, 1},
		{"just outside the 80% interval", ten, 0.5, 0.3, 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s score
			s.add(tt.samples, tt.outcome, tt.u)
			var want [PITBins]int
			want[tt.bin] = 1
			require.Equal(t, 1, s.n)
			require.Equal(t, want, s.pit)
			require.Equal(t, tt.in50, s.inside50, "inside 50")
			require.Equal(t, tt.in8, s.inside80, "inside 80")
		})
	}
}

func TestScoreAddIgnoresEmptySamples(t *testing.T) {
	var s score
	s.add(nil, 3, 0.5)
	require.Equal(t, score{}, s)
}

func TestScoreAddSortsSamplesAndAccumulates(t *testing.T) {
	var s score
	samples := []float64{4, 1, 3, 2}
	s.add(samples, 0, 0.5)
	require.Equal(t, []float64{1, 2, 3, 4}, samples)
	require.InDelta(t, 2.5, s.absError, 1e-12)
	require.InDelta(t, 1.875, s.crps, 1e-12)
	require.InDelta(t, 2.5, s.sumMean, 1e-12)
	require.InDelta(t, 0.0, s.sumOutcome, 1e-12)
}

func TestScoreMetric(t *testing.T) {
	var s score
	s.add([]float64{1, 2, 3, 4}, 0, 0.5)   // abs 2.5, crps 1.875, PIT 0
	s.add([]float64{1, 2, 3, 4}, 2.5, 0.5) // abs 0, crps 0.375, PIT 0.5
	m := s.metric("m", "player", "goals")

	require.Equal(t, "m", m.Model)
	require.Equal(t, "player", m.Scope)
	require.Equal(t, "goals", m.Stat)
	require.Equal(t, 2, m.N)
	require.InDelta(t, 1.25, m.MAE, 1e-12)
	require.InDelta(t, 1.125, m.CRPS, 1e-12)
	require.InDelta(t, 0.5, m.Coverage50, 1e-12)
	require.InDelta(t, 0.5, m.Coverage80, 1e-12)
	require.InDelta(t, 2.5, m.MeanFcst, 1e-12)
	require.InDelta(t, 1.25, m.MeanOutcome, 1e-12)
	var pit [PITBins]int
	pit[0], pit[5] = 1, 1
	require.Equal(t, pit, m.PIT)
	// Two bins hold half the observations: |0.5 - 0.1| is the largest gap.
	require.InDelta(t, 0.4, m.PITDeviation(), 1e-12)
}

func TestScoreMetricWithoutObservations(t *testing.T) {
	m := score{}.metric("m", "club", "goals")
	require.Equal(t, Metric{Model: "m", Scope: "club", Stat: "goals"}, m)
	require.Equal(t, 0.0, m.PITDeviation())
}

func TestPITDeviationUniform(t *testing.T) {
	m := Metric{N: PITBins}
	for i := range m.PIT {
		m.PIT[i] = 1
	}
	require.InDelta(t, 0.0, m.PITDeviation(), 1e-12)
}

func TestPITDeviationIsTheLargestBinGapOverOrUnderFilled(t *testing.T) {
	m := Metric{N: 10}
	m.PIT[0], m.PIT[1] = 5, 5
	// Two bins hold 0.5 (gap 0.4, the largest); the others hold 0 (gap 0.1).
	require.InDelta(t, 0.4, m.PITDeviation(), 1e-12)
	m = Metric{N: 10}
	m.PIT[3] = 10
	require.InDelta(t, 0.9, m.PITDeviation(), 1e-12)
}
