package cmd

import (
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/forecast"
)

// These tests set the global viper and so never run in parallel.

func forecastDay(month time.Month, day int) time.Time {
	return time.Date(2024, month, day, 0, 0, 0, 0, time.UTC)
}

// setForecastFlags sets valid values of every `forecast eval` flag, then
// applies overrides, and restores the global viper at cleanup.
func setForecastFlags(t *testing.T, overrides map[string]any) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	values := map[string]any{
		config.FlagForecastSeason:          2024,
		config.FlagForecastStepDays:        7,
		config.FlagForecastWindowDays:      7,
		config.FlagForecastActiveDays:      14,
		config.FlagForecastSeed:            1,
		config.FlagForecastDraws:           500,
		config.FlagForecastTeamGameShape:   60.0,
		config.FlagForecastPlayerGameShape: 25.0,
		config.FlagForecastFirstCutoff:     "",
		config.FlagForecastLastCutoff:      "",
	}
	for k, v := range overrides {
		values[k] = v
	}
	for k, v := range values {
		viper.Set(k, v)
	}
}

func TestForecastEvalRequestFromFlagsBuildsTheRequest(t *testing.T) {
	setForecastFlags(t, map[string]any{
		config.FlagForecastSeason:          2023,
		config.FlagForecastStepDays:        3,
		config.FlagForecastWindowDays:      10,
		config.FlagForecastActiveDays:      21,
		config.FlagForecastSeed:            42,
		config.FlagForecastDraws:           250,
		config.FlagForecastTeamGameShape:   5.5,
		config.FlagForecastPlayerGameShape: 0.0,
		config.FlagForecastFirstCutoff:     "2023-11-01",
		config.FlagForecastLastCutoff:      "2024-02-15",
	})
	got, err := forecastEvalRequestFromFlags()
	require.NoError(t, err)

	want := forecast.DefaultConfig()
	want.Seed, want.Draws, want.TeamGameShape, want.PlayerGameShape = 42, 250, 5.5, 0
	require.Equal(t, forecastEvalRequest{
		season:      2023,
		firstCutoff: time.Date(2023, time.November, 1, 0, 0, 0, 0, time.UTC),
		lastCutoff:  time.Date(2024, time.February, 15, 0, 0, 0, 0, time.UTC),
		stepDays:    3,
		windowDays:  10,
		activeDays:  21,
		config:      want,
	}, got)
}

func TestForecastEvalRequestFromFlagsLeavesUnsetCutoffsZero(t *testing.T) {
	setForecastFlags(t, nil)
	got, err := forecastEvalRequestFromFlags()
	require.NoError(t, err)
	require.True(t, got.firstCutoff.IsZero())
	require.True(t, got.lastCutoff.IsZero())
	require.Equal(t, uint64(1), got.config.Seed)
}

func TestForecastEvalRequestFromFlagsRefusesInvalidFlags(t *testing.T) {
	tests := []struct {
		name      string
		overrides map[string]any
		want      string
	}{
		{"missing season", map[string]any{config.FlagForecastSeason: 0}, "--forecast-season is required"},
		{"negative season", map[string]any{config.FlagForecastSeason: -2024}, "--forecast-season is required"},
		{"zero step", map[string]any{config.FlagForecastStepDays: 0}, "--forecast-step-days must be positive, got 0"},
		{"negative step", map[string]any{config.FlagForecastStepDays: -7}, "--forecast-step-days must be positive, got -7"},
		{"zero window", map[string]any{config.FlagForecastWindowDays: 0}, "--forecast-window-days must be positive, got 0"},
		{"negative window", map[string]any{config.FlagForecastWindowDays: -1}, "--forecast-window-days must be positive, got -1"},
		{"zero active days", map[string]any{config.FlagForecastActiveDays: 0}, "--forecast-active-days must be positive, got 0"},
		{"negative active days", map[string]any{config.FlagForecastActiveDays: -14}, "--forecast-active-days must be positive, got -14"},
		{"negative seed", map[string]any{config.FlagForecastSeed: -1}, "--forecast-seed must not be negative, got -1"},
		{"zero draws", map[string]any{config.FlagForecastDraws: 0}, "draws must be in [1, 20000], got 0"},
		{"too many draws", map[string]any{config.FlagForecastDraws: forecast.MaxDraws + 1}, "draws must be in [1, 20000], got 20001"},
		{"negative team shape", map[string]any{config.FlagForecastTeamGameShape: -1.0}, "team game shape must be non-negative and finite, got -1"},
		{"bad first cutoff", map[string]any{config.FlagForecastFirstCutoff: "11/01/2024"}, `--forecast-first-cutoff must be YYYY-MM-DD, got "11/01/2024"`},
		{"bad last cutoff", map[string]any{config.FlagForecastLastCutoff: "2024-02-30"}, `--forecast-last-cutoff must be YYYY-MM-DD, got "2024-02-30"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setForecastFlags(t, tc.overrides)
			_, err := forecastEvalRequestFromFlags()
			require.EqualError(t, err, tc.want)
		})
	}
}

func TestForecastEvalRequestCutoffsDefaultToTheSeasonBounds(t *testing.T) {
	start, end := forecastDay(time.October, 4), forecastDay(time.November, 30)
	request := forecastEvalRequest{stepDays: 7, windowDays: 7}
	got := request.cutoffs(start, end)
	// First: start + DefaultForecastFirstCutoffDays (28) = Nov 1; last: the
	// last day a seven-day window ends by Nov 30 = Nov 24.
	require.Equal(t, []time.Time{
		forecastDay(time.November, 1), forecastDay(time.November, 8),
		forecastDay(time.November, 15), forecastDay(time.November, 22),
	}, got)
}

func TestForecastEvalRequestCutoffsDefaultLastDependsOnWindow(t *testing.T) {
	start, end := forecastDay(time.October, 4), forecastDay(time.November, 8)
	request := forecastEvalRequest{stepDays: 1, windowDays: 1}
	got := request.cutoffs(start, end)
	require.Equal(t, forecastDay(time.November, 1), got[0])
	require.Equal(t, end, got[len(got)-1], "a one-day window may start on the season's last day")

	request.windowDays = 3
	got = request.cutoffs(start, end)
	require.Equal(t, forecastDay(time.November, 6), got[len(got)-1], "a three-day window starting Nov 6 ends Nov 8")
}

func TestForecastEvalRequestCutoffsUseExplicitDates(t *testing.T) {
	request := forecastEvalRequest{
		firstCutoff: forecastDay(time.December, 1), lastCutoff: forecastDay(time.December, 15),
		stepDays: 7, windowDays: 7,
	}
	got := request.cutoffs(forecastDay(time.October, 4), forecastDay(time.April, 17))
	require.Equal(t, []time.Time{
		forecastDay(time.December, 1), forecastDay(time.December, 8), forecastDay(time.December, 15),
	}, got)

	request.firstCutoff = forecastDay(time.December, 16)
	require.Empty(t, request.cutoffs(forecastDay(time.October, 4), forecastDay(time.April, 17)),
		"a first cutoff after the last has none")
}

func TestForecastEvalRequestCutoffsMixExplicitAndDefault(t *testing.T) {
	start, end := forecastDay(time.October, 4), forecastDay(time.November, 30)
	request := forecastEvalRequest{firstCutoff: forecastDay(time.November, 20), stepDays: 7, windowDays: 7}
	require.Equal(t, []time.Time{forecastDay(time.November, 20)}, request.cutoffs(start, end))
}

func TestSeasonID(t *testing.T) {
	require.Equal(t, 20242025, seasonID(2024))
	require.Equal(t, 19992000, seasonID(1999))
}

func TestForecastFlagDefaultsMatchThePackageDefaults(t *testing.T) {
	require.Equal(t, forecast.DefaultDraws, config.DefaultForecastDraws)
	require.Equal(t, forecast.DefaultSeed, config.DefaultForecastSeed)
	require.Equal(t, float64(forecast.DefaultTeamGameShape), config.DefaultForecastTeamGameShape)
	require.Equal(t, float64(forecast.DefaultPlayerGameShape), config.DefaultForecastPlayerGameShape)
	require.Equal(t, forecast.DefaultActiveDays, config.DefaultForecastActiveDays)
}
