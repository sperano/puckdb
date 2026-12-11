package xgmodel

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	expectedPointLogLoss = 0.5108256237659907
	expectedPointECE     = 0.15
)

func TestPointMetricsAndAUCWithTies(t *testing.T) {
	rows := []prediction{
		{observation: observation{y: 0}, value: 0.1},
		{observation: observation{y: 1}, value: 0.8},
		{observation: observation{y: 0}, value: 0.8},
		{observation: observation{y: 1}, value: 0.9},
	}
	metric := pointMetric("test", rows)
	require.InDelta(t, 0.175, metric.Brier, 1e-12)
	require.InDelta(t, expectedPointLogLoss, metric.LogLoss, 1e-12)
	require.InDelta(t, 0.875, metric.AUC, 1e-12)
	require.Equal(t, 2, metric.Goals)
	config := DefaultConfig()
	config.BootstrapSamples = 0
	config.CalibrationBins = 2
	evaluated, _ := evaluatePredictions("test", rows, config)
	require.InDelta(t, expectedPointECE, evaluated.ECE, 1e-12)
}

func TestBootstrapIsReproducibleAndClustersGames(t *testing.T) {
	rows := []prediction{
		{observation: observation{gameID: 1, y: 1}, value: 0.8},
		{observation: observation{gameID: 1, y: 0}, value: 0.2},
		{observation: observation{gameID: 2, y: 1}, value: 0.7},
		{observation: observation{gameID: 2, y: 0}, value: 0.3},
	}
	brier1, loss1, auc1, ok1, failed1 := bootstrap(rows, 25, 7)
	brier2, loss2, auc2, ok2, failed2 := bootstrap(rows, 25, 7)
	require.Equal(t, brier1, brier2)
	require.Equal(t, loss1, loss2)
	require.Equal(t, auc1, auc2)
	require.Equal(t, ok1, ok2)
	require.Equal(t, failed1, failed2)
	require.Equal(t, 25, ok1)
}

func TestWeightedPointMetricUsesClusterMultiplicities(t *testing.T) {
	rows := []prediction{
		{observation: observation{gameID: 1, y: 0}, value: 0.1},
		{observation: observation{gameID: 1, y: 1}, value: 0.8},
		{observation: observation{gameID: 2, y: 0}, value: 0.8},
		{observation: observation{gameID: 2, y: 1}, value: 0.9},
	}
	weighted := weightedPointMetric(rows, []int{0, 0, 1, 1}, []int{2, 0})
	plain := pointMetric("", []prediction{rows[0], rows[1], rows[0], rows[1]})
	require.Equal(t, plain.N, weighted.N)
	require.Equal(t, plain.Goals, weighted.Goals)
	require.InDelta(t, plain.Brier, weighted.Brier, 1e-12)
	require.InDelta(t, plain.LogLoss, weighted.LogLoss, 1e-12)
	require.InDelta(t, plain.AUC, weighted.AUC, 1e-12)
}
