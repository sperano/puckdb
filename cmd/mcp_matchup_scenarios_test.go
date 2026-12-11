package cmd

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/tradecompare"
)

// countingForecasts counts the preseason projections generated.
type countingForecasts struct {
	priors  int
	seasons int
}

func (c *countingForecasts) LoadPrior(_ context.Context, _ projection.Config, season int) (projection.Snapshot, error) {
	c.priors++
	return projection.Snapshot{TargetSeason: season}, nil
}

func (c *countingForecasts) LoadSeason(_ context.Context, season int) (forecast.SeasonData, error) {
	c.seasons++
	return forecast.SeasonData{}, nil
}

func TestMatchupScenariosShareTheTradeComparersPriors(t *testing.T) {
	store := &countingForecasts{}
	source := &tradecompare.PGSource{Forecasts: store}
	scenarios := newMatchupScenarios(nil, source)

	for range 2 {
		prior, err := scenarios.Service.Forecasts.LoadPrior(context.Background(), projection.DefaultConfig(), 20262027)
		require.NoError(t, err)
		assert.Equal(t, 20262027, prior.TargetSeason)
	}
	_, err := source.Prior(context.Background(), 20262027)
	require.NoError(t, err)
	_, err = scenarios.Service.Forecasts.LoadSeason(context.Background(), 20262027)
	require.NoError(t, err)

	assert.Equal(t, 1, store.priors, "one projection per season and process, whoever asks")
	assert.Equal(t, 1, store.seasons)
	assert.Equal(t, source.Schedules, scenarios.Service.Schedules)
}
