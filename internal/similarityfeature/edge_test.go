package similarityfeature

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSafeSkaterEdgeImportTimeBoundaries(t *testing.T) {
	rows := []SkaterEdge{
		{PlayerID: 1, RegularSeasonComplete: true, TopSpeedPercentile: pointer(50)},
		{PlayerID: 2, ImportedAt: testAsOf, RegularSeasonComplete: true, TopSpeedPercentile: pointer(60)},
	}
	got := safeSkaterEdge(testAsOf, rows)
	assert.NotContains(t, got, int64(1))
	require.Contains(t, got, int64(2))
	assert.Equal(t, float64(60), *got[2].TopSpeedPercentile)
}

func TestValidPercentileBounds(t *testing.T) {
	nan := math.NaN()
	tests := []struct {
		name  string
		value *float64
		valid bool
	}{
		{name: "nil", value: nil},
		{name: "NaN", value: &nan},
		{name: "below", value: pointer(-1)},
		{name: "zero", value: pointer(0), valid: true},
		{name: "hundred", value: pointer(100), valid: true},
		{name: "above", value: pointer(101)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := validPercentile(test.value)
			if test.valid {
				assert.Equal(t, test.value, got)
			} else {
				assert.Nil(t, got)
			}
		})
	}
}

func TestEdgeSafeRejectsIncompleteAndFutureRows(t *testing.T) {
	assert.False(t, edgeSafe(testAsOf, testAsOf.Add(-time.Hour), false))
	assert.False(t, edgeSafe(testAsOf, testAsOf.Add(time.Hour), true))
	assert.True(t, edgeSafe(testAsOf, testAsOf, true))
}
