package xgmodel

import (
	"math"
	"testing"

	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/stretchr/testify/require"
)

const maxTestCoefficient = 10.0

func TestEvaluateIsDeterministicAndRetainsVersions(t *testing.T) {
	config := DefaultConfig()
	config.BootstrapSamples = 20
	train := []SeasonDataset{testDataset(20212022, 80), testDataset(20222023, 80)}
	holdout := testDataset(20232024, 60)

	first, err := Evaluate(train, holdout, config)
	require.NoError(t, err)
	second, err := Evaluate(train, holdout, config)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, Version, first.ModelVersion)
	require.Equal(t, xgfeature.Version, first.FeatureVersion)
	require.Len(t, first.Models, 3)
	require.Len(t, first.Metrics, 3)
	for _, model := range first.Models {
		require.NotEmpty(t, model.Hash)
		require.Equal(t, []int32{20212022, 20222023}, model.TrainingSeasons)
		require.Equal(t, []string{"source-20212022", "source-20222023"}, model.SourceHashes)
	}
	for _, metric := range first.Metrics {
		require.Equal(t, 60, metric.N)
		require.False(t, math.IsNaN(metric.AUC))
		require.Equal(t, 20, metric.BootstrapOK+metric.BootstrapFailed)
	}
}

func TestEvaluateRejectsTemporalLeakageAndVersionMismatch(t *testing.T) {
	holdout := testDataset(20232024, 30)
	_, err := Evaluate([]SeasonDataset{testDataset(20232024, 30)}, holdout, DefaultConfig())
	require.ErrorIs(t, err, ErrTemporalLeakage)

	bad := testDataset(20222023, 30)
	bad.Dataset.Version = "future-features"
	_, err = Evaluate([]SeasonDataset{bad}, holdout, DefaultConfig())
	require.ErrorIs(t, err, ErrFeatureVersion)
}

func TestEvaluateRejectsSingleClassAndScoresSparseTypes(t *testing.T) {
	training := testDataset(20222023, 30)
	for i := range training.Dataset.Rows {
		training.Dataset.Rows[i].IsGoal = false
	}
	_, err := Evaluate([]SeasonDataset{training}, testDataset(20232024, 30), DefaultConfig())
	require.ErrorIs(t, err, ErrSingleClass)

	training = testDataset(20222023, 40)
	holdout := testDataset(20232024, 20)
	holdout.Dataset.Rows[0].ShotType = "unseen"
	holdout.Dataset.Rows[1].ShotType = ""
	config := DefaultConfig()
	config.BootstrapSamples = 0
	result, err := Evaluate([]SeasonDataset{training}, holdout, config)
	require.NoError(t, err)
	require.Equal(t, 20, result.HoldoutCoverage.Eligible)
	require.Equal(t, 2, result.HoldoutCoverage.OtherShotType)
	require.Equal(t, 2, result.HoldoutCoverage.MissingShotType)
}

func TestModelPredictChecksFeatureVersionAndEligibility(t *testing.T) {
	config := DefaultConfig()
	config.BootstrapSamples = 0
	result, err := Evaluate([]SeasonDataset{testDataset(20222023, 40)}, testDataset(20232024, 20), config)
	require.NoError(t, err)
	model := result.Models[2]
	row := testRow(20232024, 2, false)
	_, err = model.Predict("old", row)
	require.ErrorIs(t, err, ErrFeatureVersion)
	row.Eligible = false
	_, err = model.Predict(xgfeature.Version, row)
	require.ErrorIs(t, err, ErrIneligibleRow)
}

func TestEvaluateRegularizesSparseSeparatedCategories(t *testing.T) {
	training := testDataset(20222023, 200)
	for index := range training.Dataset.Rows {
		if training.Dataset.Rows[index].IsGoal {
			training.Dataset.Rows[index].ShotType = ""
		} else {
			training.Dataset.Rows[index].ShotType = "wrist"
		}
	}
	config := DefaultConfig()
	config.BootstrapSamples = 0
	result, err := Evaluate([]SeasonDataset{training}, testDataset(20232024, 80), config)
	require.NoError(t, err)
	for _, coefficient := range result.Models[2].Coefficients {
		require.Less(t, math.Abs(coefficient), maxTestCoefficient)
	}
	require.Less(t, result.Metrics[2].LogLoss, 1.0)
}
