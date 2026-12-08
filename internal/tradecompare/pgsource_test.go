package tradecompare

import (
	"context"
	"errors"
	"fmt"
	"sync"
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

// gatedForecasts blocks the load of season gated until release closes.
type gatedForecasts struct {
	gated   int
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	calls   map[int]int
}

func (f *gatedForecasts) LoadPrior(_ context.Context, _ projection.Config, season int) (projection.Snapshot, error) {
	f.mu.Lock()
	f.calls[season]++
	f.mu.Unlock()
	if season == f.gated {
		close(f.started)
		<-f.release
	}
	return projection.Snapshot{TargetSeason: season}, nil
}

func (f *gatedForecasts) LoadSeason(context.Context, int) (forecast.SeasonData, error) {
	return forecast.SeasonData{}, nil
}

func TestPGSourcePriorLoadsOutsideTheLock(t *testing.T) {
	const gated, other = 20262027, 20252026
	forecasts := &gatedForecasts{gated: gated, started: make(chan struct{}), release: make(chan struct{}), calls: map[int]int{}}
	source := &PGSource{Forecasts: forecasts}
	type result struct {
		prior projection.Snapshot
		err   error
	}
	leader := make(chan result, 1)
	go func() {
		prior, err := source.Prior(context.Background(), gated)
		leader <- result{prior, err}
	}()
	<-forecasts.started

	otherPrior, err := source.Prior(context.Background(), other)
	require.NoError(t, err, "another season loads while the gated one is loading")
	assert.Equal(t, other, otherPrior.TargetSeason)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = source.Prior(cancelled, gated)
	require.ErrorIs(t, err, context.Canceled, "a waiter returns once its context ends")

	waiter := make(chan result, 1)
	go func() {
		prior, err := source.Prior(context.Background(), gated)
		waiter <- result{prior, err}
	}()
	close(forecasts.release)

	for _, ch := range []chan result{leader, waiter} {
		got := <-ch
		require.NoError(t, got.err)
		assert.Equal(t, gated, got.prior.TargetSeason)
	}
	assert.Equal(t, map[int]int{gated: 1, other: 1}, forecasts.calls, "the waiter shares the leader's load")
}

// failFirstForecasts fails the first load, once release closes, with err;
// every later load succeeds.
type failFirstForecasts struct {
	err     error
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	calls   int
}

func (f *failFirstForecasts) LoadPrior(_ context.Context, _ projection.Config, season int) (projection.Snapshot, error) {
	f.mu.Lock()
	f.calls++
	first := f.calls == 1
	f.mu.Unlock()
	if first {
		close(f.started)
		<-f.release
		return projection.Snapshot{}, f.err
	}
	return projection.Snapshot{TargetSeason: season}, nil
}

func (f *failFirstForecasts) LoadSeason(context.Context, int) (forecast.SeasonData, error) {
	return forecast.SeasonData{}, nil
}

// doneSignalContext closes waiting the first time Done is called: the
// waiter of a load has reached its select.
type doneSignalContext struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (c *doneSignalContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestPGSourceWaiterLoadsAgainAfterTheLeadersLoadFails(t *testing.T) {
	const season = 20262027
	forecasts := &failFirstForecasts{err: context.Canceled, started: make(chan struct{}), release: make(chan struct{})}
	source := &PGSource{Forecasts: forecasts}
	leader := make(chan error, 1)
	go func() {
		_, err := source.Prior(context.Background(), season)
		leader <- err
	}()
	<-forecasts.started
	waiterCtx := &doneSignalContext{Context: context.Background(), waiting: make(chan struct{})}
	type result struct {
		prior projection.Snapshot
		err   error
	}
	waiter := make(chan result, 1)
	go func() {
		prior, err := source.Prior(waiterCtx, season)
		waiter <- result{prior, err}
	}()
	<-waiterCtx.waiting
	close(forecasts.release)

	require.ErrorIs(t, <-leader, context.Canceled, "the leader returns its own load's error")
	got := <-waiter
	require.NoError(t, got.err, "the waiter never returns the leader's failure")
	assert.Equal(t, season, got.prior.TargetSeason)
	assert.Equal(t, 2, forecasts.calls, "the waiter loads again itself")

	prior, err := source.Prior(context.Background(), season)
	require.NoError(t, err)
	assert.Equal(t, season, prior.TargetSeason)
	assert.Equal(t, 2, forecasts.calls, "the successful load is cached")
}
