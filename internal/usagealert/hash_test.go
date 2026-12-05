package usagealert

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/usagechange"
	"github.com/sperano/puckdb/internal/usagefeature"
)

// goldenContentHash is testInput's content hash. A change to the hashed
// shape (hashContent, the stored JSON shapes in codec.go) or to what
// Compute produces fails here: bump CalculationVersion with it.
const goldenContentHash = "usage-alerts-v1:8f4c141f8597e58857e15e3552c7d0e054edc4353c95be9af9651b0ee0c50182"

func TestContentHash_Golden(t *testing.T) {
	assert.Equal(t, goldenContentHash, computeTestSet(t, testInput()).ContentHash)
}

func TestContentHash_StatusOnlyChangeIsNewContent(t *testing.T) {
	first := computeTestSet(t, testInput())
	noLogs := testInput()
	for i := range noLogs.Games {
		noLogs.Games[i].Logs = usagefeature.LogsMissing
	}

	second := computeTestSet(t, noLogs)

	assert.Equal(t, first.Alerts, second.Alerts, "no alert reads the game logs")
	require.NotEqual(t, first.Players, second.Players, "the power-play points statuses changed")
	assert.Equal(t, usagechange.StatusMissing, second.Players[0].Metrics[usagechange.MetricPowerPlayPointsPerGame])
	assert.NotEqual(t, first.ContentHash, second.ContentHash)
}

func TestContentHash_CoverageOnlyChangeIsNewContent(t *testing.T) {
	first := computeTestSet(t, testInput())
	moved := testInput()
	moved.Games[4].Logs = usagefeature.LogsUnverifiable // one more unverifiable game, same statuses

	second := computeTestSet(t, moved)

	assert.Equal(t, first.Alerts, second.Alerts)
	assert.Equal(t, first.Players, second.Players)
	assert.NotEqual(t, first.Coverage, second.Coverage)
	assert.NotEqual(t, first.ContentHash, second.ContentHash)
}
