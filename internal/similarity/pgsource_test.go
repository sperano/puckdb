package similarity

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/stretchr/testify/require"
)

func TestFeatureSetBoundsConcurrentLoads(t *testing.T) {
	source := NewPGSource(nil)
	require.NoError(t, source.featureLoads.Acquire(context.Background(), maxConcurrentFeatureLoads))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := source.FeatureSet(ctx, nil, time.Time{})
	require.ErrorIs(t, err, context.Canceled)

	source.featureLoads.Release(maxConcurrentFeatureLoads)
	require.True(t, source.featureLoads.TryAcquire(maxConcurrentFeatureLoads))
	source.featureLoads.Release(maxConcurrentFeatureLoads)
}

func TestLoadSeasonReportsUnknownSeason(t *testing.T) {
	pool := pgtest.Open(t, "seasons")
	source := NewPGSource(pool)

	_, err := source.loadSeason(context.Background(), 19991999, time.Date(2000, 4, 1, 0, 0, 0, 0, time.UTC))
	require.EqualError(t, err, "similarity season 19991999 is not in the seasons table")
}
