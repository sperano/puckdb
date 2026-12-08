package tradecompare

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/trade"
)

func TestScheduleOfKeepsThePlayableWindowGamesOnce(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, time.December, d, 0, 0, 0, 0, time.UTC) }
	in := forecast.Input{From: day(7), Through: day(9), Played: []forecast.Game{{ID: 5}}}
	games := []planner.Game{
		{ID: 1, HomeTeamID: 1, AwayTeamID: 2, Day: day(7), Playable: true},
		{ID: 1, HomeTeamID: 1, AwayTeamID: 2, Day: day(7), Playable: true}, // listed twice
		{ID: 2, HomeTeamID: 3, AwayTeamID: 4, Day: day(8)},                 // postponed
		{ID: 5, HomeTeamID: 1, AwayTeamID: 3, Day: day(8), Playable: true}, // already played
		{ID: 6, HomeTeamID: 0, AwayTeamID: 3, Day: day(8), Playable: true},
		{ID: 7, HomeTeamID: 3, AwayTeamID: 3, Day: day(8), Playable: true},
		{ID: 8, HomeTeamID: 2, AwayTeamID: 4, Day: day(10), Playable: true}, // after the window
		{ID: 9, HomeTeamID: 2, AwayTeamID: 4, Day: day(9), Playable: true},
	}

	assert.Equal(t, []forecast.Game{
		{ID: 1, Date: day(7), HomeTeamID: 1, AwayTeamID: 2},
		{ID: 9, Date: day(9), HomeTeamID: 2, AwayTeamID: 4},
	}, scheduleOf(games, in))
}

// fxEvalInput loads the fixture's two-for-one trade and its forecast.
func fxEvalInput(t *testing.T) (trade.Loaded, trade.Scenario, evalInput) {
	t.Helper()
	source := newSource(t)
	s := Service{Source: source, Draws: fxDraws}
	req := twoForOne()
	loaded, err := source.LoadTrade(context.Background(), tradeRequest(req, fxToday, longestHorizon(req.HorizonDays)))
	require.NoError(t, err)
	base, err := buildScenario(loaded, req.HorizonDays, fxToday)
	require.NoError(t, err)
	report := Report{Season: fxSeason}
	e, err := s.evaluationInput(context.Background(), loaded, &report, fxToday)
	require.NoError(t, err)
	return loaded, base, e
}

func TestEvaluateAllSimulatesTheDrawsOnce(t *testing.T) {
	loaded, base, e := fxEvalInput(t)

	evaluation, variants, err := evaluateAll(loaded.Constraints, base, horizonVariants(loaded, DefaultHorizonDays, fxToday), e)

	require.NoError(t, err)
	assert.Len(t, variants, 3)
	assert.Equal(t, 1, e.draws.simulations, "every variant reads the one simulation's draws")
	_, direct, err := forecast.SimulateGames(e.draws.cfg, e.draws.input, slices.Sorted(maps.Keys(e.draws.covered)))
	require.NoError(t, err)
	assert.Equal(t, direct, e.draws.draws, "the shared draws are those of a simulation keeping the recorded players")
	assert.Equal(t, DefaultHorizonDays, evaluation.Horizon.Days)
}

func TestSharedDrawsSimulateAgainForAPlayerNotRecorded(t *testing.T) {
	_, _, e := fxEvalInput(t)
	recorded := []int64{101 + fxNHLOffset}

	_, err := e.draws.source(recorded)
	require.ErrorIs(t, err, errDrawsPending)
	require.NoError(t, e.draws.simulate())
	covered, err := e.draws.source(recorded)
	require.NoError(t, err)
	other, err := e.draws.source([]int64{201 + fxNHLOffset})
	require.NoError(t, err)

	assert.Equal(t, 2, e.draws.simulations)
	assert.Contains(t, covered.Players, int64(101+fxNHLOffset))
	assert.Contains(t, other.Players, int64(201+fxNHLOffset))
	assert.NotContains(t, other.Players, int64(101+fxNHLOffset), "the extra simulation keeps the requested players only")
}

func TestEvaluateAllSimulatesNothingOnceCancelled(t *testing.T) {
	loaded, base, e := fxEvalInput(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.draws.ctx = ctx

	_, _, err := evaluateAll(loaded.Constraints, base, horizonVariants(loaded, DefaultHorizonDays, fxToday), e)
	require.ErrorIs(t, err, context.Canceled)
	const notRecorded = int64(999_999)
	require.False(t, e.draws.covered[notRecorded])
	_, err = e.draws.source([]int64{notRecorded})
	require.ErrorIs(t, err, context.Canceled, "no later simulation for a player not recorded")

	assert.Zero(t, e.draws.simulations)
}
