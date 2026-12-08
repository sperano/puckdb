package cmd

import (
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/matchupodds"
)

// These tests set the global viper and so never run in parallel.

const matchupTestSeason = 2026

var matchupTestNow = time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)

func setMatchupFlags(t *testing.T, overrides map[string]any) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	values := map[string]any{
		config.FlagOddsSeason: config.DefaultOddsSeason, config.FlagOddsLeague: 5621, config.FlagOddsTeam: 3,
		config.FlagOddsNow: config.DefaultOddsNow, config.FlagOddsOpponent: config.DefaultOddsOpponent,
		config.FlagOddsWeekStart: config.DefaultOddsWeekStart, config.FlagOddsWeekEnd: config.DefaultOddsWeekEnd,
		config.FlagOddsDraws: config.DefaultOddsDraws, config.FlagOddsSeed: config.DefaultOddsSeed,
	}
	for k, v := range overrides {
		values[k] = v
	}
	for k, v := range values {
		viper.Set(k, v)
	}
}

func matchupRequest() (matchupodds.Request, error) {
	return matchupOddsRequestFromFlags(matchupTestNow, func() int { return matchupTestSeason })
}

func TestMatchupOddsRequestFromFlagsDefaults(t *testing.T) {
	setMatchupFlags(t, nil)
	got, err := matchupRequest()
	require.NoError(t, err)
	assert.Equal(t, matchupodds.Request{
		Season: matchupTestSeason, LeagueID: 5621, TeamID: 3, Now: matchupTestNow,
		Draws: config.DefaultOddsDraws, Seed: config.DefaultOddsSeed,
	}, got)
}

func TestMatchupOddsRequestFromFlagsReadsEveryFlag(t *testing.T) {
	setMatchupFlags(t, map[string]any{
		config.FlagOddsSeason: 2025, config.FlagOddsNow: "2026-01-05T12:00:00-08:00",
		config.FlagOddsOpponent: 7, config.FlagOddsWeekStart: "2026-01-05", config.FlagOddsWeekEnd: "2026-01-11",
		config.FlagOddsDraws: 300, config.FlagOddsSeed: 9,
	})
	got, err := matchupRequest()
	require.NoError(t, err)
	assert.Equal(t, 2025, got.Season)
	assert.Equal(t, time.Date(2026, 1, 5, 20, 0, 0, 0, time.UTC), got.Now.UTC())
	assert.Equal(t, &matchupodds.Week{OpponentTeamID: 7,
		Start: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 11, 0, 0, 0, 0, time.UTC)}, got.Week)
	assert.Equal(t, 300, got.Draws)
	assert.Equal(t, uint64(9), got.Seed)
}

func TestMatchupOddsRequestFromFlagsRejects(t *testing.T) {
	for name, tt := range map[string]struct {
		overrides map[string]any
		message   string
	}{
		"no league":          {map[string]any{config.FlagOddsLeague: 0}, "--odds-league and --odds-team are required"},
		"no team":            {map[string]any{config.FlagOddsTeam: 0}, "--odds-league and --odds-team are required"},
		"negative season":    {map[string]any{config.FlagOddsSeason: -5}, "--odds-season must not be negative, got -5"},
		"negative seed":      {map[string]any{config.FlagOddsSeed: -1}, "--odds-seed must not be negative, got -1"},
		"malformed clock":    {map[string]any{config.FlagOddsNow: "2026-12-04"}, `--odds-now must be RFC 3339, got "2026-12-04"`},
		"opponent alone":     {map[string]any{config.FlagOddsOpponent: 7}, "--odds-opponent, --odds-week-start and --odds-week-end go together"},
		"week without start": {map[string]any{config.FlagOddsOpponent: 7, config.FlagOddsWeekEnd: "2026-01-11"}, "--odds-opponent, --odds-week-start and --odds-week-end go together"},
		"malformed start": {map[string]any{config.FlagOddsOpponent: 7, config.FlagOddsWeekStart: "2026-02-30", config.FlagOddsWeekEnd: "2026-03-01"},
			`--odds-week-start must be YYYY-MM-DD, got "2026-02-30"`},
		"malformed end": {map[string]any{config.FlagOddsOpponent: 7, config.FlagOddsWeekStart: "2026-01-05", config.FlagOddsWeekEnd: "Jan 11"},
			`--odds-week-end must be YYYY-MM-DD, got "Jan 11"`},
	} {
		t.Run(name, func(t *testing.T) {
			setMatchupFlags(t, tt.overrides)
			_, err := matchupRequest()
			require.EqualError(t, err, tt.message)
		})
	}
}
