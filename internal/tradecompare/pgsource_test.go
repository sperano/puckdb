package tradecompare

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
)

// fakeForecasts counts the priors it generates.
type fakeForecasts struct {
	err   error
	calls map[int]int
}

func (f *fakeForecasts) LoadPrior(_ context.Context, _ projection.Config, season int) (projection.Snapshot, error) {
	f.calls[season]++
	return projection.Snapshot{TargetSeason: season}, f.err
}

func (f *fakeForecasts) LoadSeason(context.Context, int) (forecast.SeasonData, error) {
	return forecast.SeasonData{}, nil
}

func TestPGSourceGeneratesEachSeasonsPriorOnce(t *testing.T) {
	forecasts := &fakeForecasts{calls: map[int]int{}}
	source := &PGSource{Forecasts: forecasts}

	for _, season := range []int{20262027, 20262027, 20252026} {
		prior, err := source.Prior(context.Background(), season)
		require.NoError(t, err)
		assert.Equal(t, season, prior.TargetSeason)
	}

	assert.Equal(t, map[int]int{20262027: 1, 20252026: 1}, forecasts.calls)
}

func TestPGSourcePriorErrors(t *testing.T) {
	broken := errors.New("connection refused")
	tests := []struct {
		name          string
		err           error
		noProjection  bool
		wrapsOriginal error
	}{
		{"an unknown season has no projection", fmt.Errorf("load season 20262027: %w", pgx.ErrNoRows), true, pgx.ErrNoRows},
		{"a database failure is no missing projection", broken, false, broken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			forecasts := &fakeForecasts{err: tt.err, calls: map[int]int{}}
			source := &PGSource{Forecasts: forecasts}

			_, err := source.Prior(context.Background(), 20262027)
			_, again := source.Prior(context.Background(), 20262027)

			assert.Equal(t, tt.noProjection, errors.Is(err, ErrNoProjection))
			assert.ErrorIs(t, again, tt.wrapsOriginal)
			assert.Equal(t, 2, forecasts.calls[20262027], "a failure is not cached")
		})
	}
}
