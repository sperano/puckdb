package simreport

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTCritical(t *testing.T) {
	for _, tc := range []struct {
		df   int
		want float64
	}{
		{1, 12.706}, {2, 4.303}, {30, 2.042}, {31, 2.042}, {39, 2.042},
		{40, 2.021}, {59, 2.021}, {60, 2.000}, {119, 2.000}, {120, 1.980}, {1000, 1.980},
	} {
		assert.Equal(t, tc.want, tCritical(tc.df), "df %d", tc.df)
	}
}

func TestEstimate(t *testing.T) {
	assertEstimate(t, estimate(nil), 0, 0, nil)
	assertEstimate(t, estimate([]float64{4}), 1, 4, nil)
	// 2, 4, 6: mean 4, sd 2, interval 4 ± 4.303·2/√3.
	e := estimate([]float64{2, 4, 6})
	assertEstimate(t, e, 3, 4, ptr(2))
	assert.InDelta(t, 4-4.303*2/math.Sqrt(3), *e.CILow, floatTolerance)
}

func TestRanksAverageTies(t *testing.T) {
	assert.Equal(t, []float64{2, 1, 3}, ranks([]float64{5, 9, 1}))
	assert.Equal(t, []float64{1.5, 1.5, 3}, ranks([]float64{7, 7, 2}))
	assert.Equal(t, []float64{2, 2, 2}, ranks([]float64{3, 3, 3}))
	assert.Equal(t, []float64{}, ranks([]float64{}))
}

func TestWinSharesSplitTies(t *testing.T) {
	assert.Equal(t, []float64{0, 1, 0}, winShares([]float64{5, 9, 1}))
	assert.Equal(t, []float64{0.5, 0.5, 0}, winShares([]float64{7, 7, 2}))
	assert.Equal(t, []float64{}, winShares(nil))
}
