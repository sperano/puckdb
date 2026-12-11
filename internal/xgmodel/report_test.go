package xgmodel

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderMarkdownNamesVersionsCoverageAndDataLimits(t *testing.T) {
	config := DefaultConfig()
	config.BootstrapSamples = 5
	evaluation, err := Evaluate([]SeasonDataset{testDataset(20222023, 40)}, testDataset(20232024, 20), config)
	require.NoError(t, err)
	var output bytes.Buffer
	err = RenderMarkdown(&output, Report{Config: config, GameType: "regular_season", Evaluations: []Evaluation{evaluation}})
	require.NoError(t, err)
	report := output.String()
	for _, text := range []string{Version, "xgfeature-v1", "Training coverage", "ROC AUC", "game-cluster", "Sparse holdout situations"} {
		require.Contains(t, report, text)
	}
	require.Contains(t, report, "no screen or defender-position features")
	require.False(t, strings.Contains(report, "screens caused"))
}

func TestRenderMarkdownMarksUncomputedBootstrapIntervals(t *testing.T) {
	config := DefaultConfig()
	config.BootstrapSamples = 0
	evaluation, err := Evaluate([]SeasonDataset{testDataset(20222023, 40)}, testDataset(20232024, 20), config)
	require.NoError(t, err)
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, Report{
		Config: config, GameType: "regular_season", Evaluations: []Evaluation{evaluation},
	}))
	require.Contains(t, output.String(), "(n/a)")
	require.NotContains(t, output.String(), "(0.00000–0.00000)")
}

func TestRenderMarkdownIncludesBootstrapIntervals(t *testing.T) {
	metric := Metric{
		Model: modelFull, N: 10, Goals: 2,
		Brier: 0.12345, BrierCI: Interval{Low: 0.1, High: 0.15}, BootstrapOK: 5,
	}
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, Report{
		Config: DefaultConfig(), GameType: "regular_season",
		Evaluations: []Evaluation{{HoldoutSeason: 20232024, Metrics: []Metric{metric}}},
	}))
	require.Contains(t, output.String(), "0.12345 (0.10000–0.15000)")
}
