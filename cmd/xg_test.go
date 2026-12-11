package cmd

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/xgmodel"
)

// These tests set global viper state and therefore do not run in parallel.

func setXGFlags(t *testing.T, overrides map[string]any) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	values := map[string]any{
		config.FlagXGFirstTrainingSeason: 2019,
		config.FlagXGFirstHoldoutSeason:  2022,
		config.FlagXGLastHoldoutSeason:   2024,
		config.FlagXGGameType:            "regular_season",
		config.FlagXGBootstrapSamples:    100,
		config.FlagXGSeed:                7,
		config.FlagXGRidge:               0.02,
		config.FlagXGCalibrationBins:     8,
		config.FlagXGSparseThreshold:     25,
	}
	for key, value := range overrides {
		values[key] = value
	}
	for key, value := range values {
		viper.Set(key, value)
	}
}

func TestXGEvalRequestFromFlags(t *testing.T) {
	setXGFlags(t, nil)
	request, err := xgEvalRequestFromFlags()
	require.NoError(t, err)
	require.Equal(t, xgEvalRequest{firstTrainingYear: 2019, firstHoldoutYear: 2022, lastHoldoutYear: 2024,
		gameType: "regular_season", config: xgmodel.Config{Ridge: 0.02, CalibrationBins: 8,
			BootstrapSamples: 100, Seed: 7, SparseThreshold: 25}}, request)
}

func TestXGEvalRequestDefaultsLastHoldoutToFirst(t *testing.T) {
	setXGFlags(t, map[string]any{config.FlagXGLastHoldoutSeason: 0})
	request, err := xgEvalRequestFromFlags()
	require.NoError(t, err)
	require.Equal(t, request.firstHoldoutYear, request.lastHoldoutYear)
}

func TestXGEvalRequestRejectsInvalidFlags(t *testing.T) {
	tests := []struct {
		name, flag string
		value      any
		want       string
	}{
		{"missing training", config.FlagXGFirstTrainingSeason, 0, "--xg-first-training-season must be a season start year"},
		{"holdout before training", config.FlagXGFirstHoldoutSeason, 2019, "--xg-first-holdout-season must be later than --xg-first-training-season"},
		{"last before first", config.FlagXGLastHoldoutSeason, 2021, "--xg-last-holdout-season must not precede --xg-first-holdout-season"},
		{"game type", config.FlagXGGameType, "all", `--xg-game-type must be regular_season or playoffs, got "all"`},
		{"seed", config.FlagXGSeed, -1, "--xg-seed must not be negative, got -1"},
		{"ridge", config.FlagXGRidge, 0.0, "invalid xg model configuration: ridge must be positive and finite"},
		{"bootstrap", config.FlagXGBootstrapSamples, -1, "invalid xg model configuration: bootstrap samples must be in [0, 10000]"},
		{"bins", config.FlagXGCalibrationBins, 1, "invalid xg model configuration: calibration bins must be in [2, 50]"},
		{"sparse", config.FlagXGSparseThreshold, 0, "invalid xg model configuration: sparse threshold must be positive"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setXGFlags(t, map[string]any{test.flag: test.value})
			_, err := xgEvalRequestFromFlags()
			require.EqualError(t, err, test.want)
		})
	}
}

func TestXGFlagDefaultsMatchModelDefaults(t *testing.T) {
	require.Equal(t, xgmodel.DefaultBootstrapSamples, config.DefaultXGBootstrapSamples)
	require.Equal(t, xgmodel.DefaultSeed, config.DefaultXGSeed)
	require.Equal(t, xgmodel.DefaultRidge, config.DefaultXGRidge)
	require.Equal(t, xgmodel.DefaultCalibrationBins, config.DefaultXGCalibrationBins)
	require.Equal(t, xgmodel.DefaultSparseThreshold, config.DefaultXGSparseThreshold)
}

func TestRootExposesXGEval(t *testing.T) {
	command, _, err := Root().Find([]string{"xg", "eval"})
	require.NoError(t, err)
	require.Equal(t, "puckdb xg eval", command.CommandPath())
}

func TestRootExposesXGPublish(t *testing.T) {
	command, _, err := Root().Find([]string{"xg", "publish"})
	require.NoError(t, err)
	require.Equal(t, "puckdb xg publish", command.CommandPath())
}
