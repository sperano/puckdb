package cmd

import (
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/rotoodds"
)

// These tests set the global viper and so never run in parallel.

const (
	rotoTestSeason = 2026
	rotoTestLeague = 29249
)

var rotoTestNow = time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)

func setRotoFlags(t *testing.T, overrides map[string]any) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	values := map[string]any{
		config.FlagRotoSeason: config.DefaultRotoSeason, config.FlagRotoLeague: rotoTestLeague,
		config.FlagRotoMaxGames: config.DefaultRotoMaxGames, config.FlagRotoDraws: config.DefaultRotoDraws,
		config.FlagRotoSeed: config.DefaultRotoSeed, config.FlagRotoNow: config.DefaultRotoNow,
		config.FlagRotoCutoffs: config.DefaultRotoCutoffs,
	}
	for k, v := range overrides {
		values[k] = v
	}
	for k, v := range values {
		viper.Set(k, v)
	}
}

func currentRotoSeason() int { return rotoTestSeason }

func TestRotoRequestFromFlagsDefaults(t *testing.T) {
	setRotoFlags(t, nil)

	got, err := rotoRequestFromFlags(rotoTestNow, currentRotoSeason)

	require.NoError(t, err)
	assert.Equal(t, rotoodds.Request{Season: rotoTestSeason, LeagueID: rotoTestLeague, Now: rotoTestNow,
		Draws: config.DefaultRotoDraws, Seed: config.DefaultRotoSeed}, got, "no games limit given: the league's")
}

func TestRotoRequestFromFlagsReadsEveryFlag(t *testing.T) {
	setRotoFlags(t, map[string]any{
		config.FlagRotoSeason: 2025, config.FlagRotoNow: "2026-01-05T12:00:00-08:00", config.FlagRotoMaxGames: 0,
		config.FlagRotoDraws: 300, config.FlagRotoSeed: 9,
	})

	got, err := rotoRequestFromFlags(rotoTestNow, currentRotoSeason)

	require.NoError(t, err)
	none := 0
	assert.Equal(t, rotoodds.Request{Season: 2025, LeagueID: rotoTestLeague, Now: time.Date(2026, 1, 5, 20, 0, 0, 0, time.UTC),
		MaxGamesPerSlot: &none, Draws: 300, Seed: 9}, rotoUTC(got))
}

func rotoUTC(r rotoodds.Request) rotoodds.Request {
	r.Now = r.Now.UTC()
	return r
}

func TestRotoRequestFromFlagsRejects(t *testing.T) {
	for name, tt := range map[string]struct {
		overrides map[string]any
		message   string
	}{
		"no league":       {map[string]any{config.FlagRotoLeague: 0}, "--roto-league is required"},
		"negative season": {map[string]any{config.FlagRotoSeason: -5}, "--roto-season must not be negative, got -5"},
		"negative seed":   {map[string]any{config.FlagRotoSeed: -1}, "--roto-seed must not be negative, got -1"},
		"games limit":     {map[string]any{config.FlagRotoMaxGames: -2}, "--roto-max-games must be -1 (the league's) or not negative, got -2"},
		"malformed clock": {map[string]any{config.FlagRotoNow: "2026-12-04"}, `--roto-now must be RFC 3339, got "2026-12-04"`},
	} {
		t.Run(name, func(t *testing.T) {
			setRotoFlags(t, tt.overrides)
			_, err := rotoRequestFromFlags(rotoTestNow, currentRotoSeason)
			require.EqualError(t, err, tt.message)
		})
	}
}

func TestRotoBacktestRequestFromFlags(t *testing.T) {
	setRotoFlags(t, map[string]any{config.FlagRotoSeason: 2025, config.FlagRotoCutoffs: "2025-11-15, 2026-01-15", config.FlagRotoMaxGames: 82})

	got, err := rotoBacktestRequestFromFlags(rotoTestNow, currentRotoSeason)

	require.NoError(t, err)
	limit := 82
	assert.Equal(t, rotoodds.BacktestRequest{Season: 2025, LeagueID: rotoTestLeague, Now: rotoTestNow, MaxGamesPerSlot: &limit,
		Draws: config.DefaultRotoDraws, Seed: config.DefaultRotoSeed,
		Clocks: []time.Time{time.Date(2025, 11, 15, 16, 0, 0, 0, time.UTC), time.Date(2026, 1, 15, 16, 0, 0, 0, time.UTC)}}, got)
}

func TestRotoBacktestRequestFromFlagsRejects(t *testing.T) {
	for name, tt := range map[string]struct {
		overrides map[string]any
		message   string
	}{
		"no cutoff":        {nil, "--roto-cutoffs is required"},
		"malformed cutoff": {map[string]any{config.FlagRotoCutoffs: "2025-11-15,soon"}, `--roto-cutoffs must list YYYY-MM-DD days, got "soon"`},
		"no league":        {map[string]any{config.FlagRotoLeague: 0, config.FlagRotoCutoffs: "2025-11-15"}, "--roto-league is required"},
	} {
		t.Run(name, func(t *testing.T) {
			setRotoFlags(t, tt.overrides)
			_, err := rotoBacktestRequestFromFlags(rotoTestNow, currentRotoSeason)
			require.EqualError(t, err, tt.message)
		})
	}
}
