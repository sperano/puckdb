package xgmodel

import (
	"math"
	"slices"
	"testing"

	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/stretchr/testify/require"
)

const (
	maxTestCoefficient = 20.0
	strongTestRidge    = 1.0
)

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

func TestConfigRejectsZeroRidge(t *testing.T) {
	config := DefaultConfig()
	config.Ridge = 0
	require.ErrorIs(t, config.Validate(), ErrInvalidConfig)
}

func TestEvaluateRejectsEmptyTrainingSeason(t *testing.T) {
	tests := map[string]SeasonDataset{
		"empty":          testDataset(20222023, 0),
		"all ineligible": ineligibleTestDataset(20222023, 2),
	}
	for name, season := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Evaluate([]SeasonDataset{
				testDataset(20212022, 40),
				season,
			}, testDataset(20232024, 30), DefaultConfig())
			require.ErrorIs(t, err, ErrNoTrainingRows)
			require.EqualError(t, err, "xg model has no eligible training rows: season 20222023 has no eligible rows")
		})
	}
}

func ineligibleTestDataset(season int32, rows int) SeasonDataset {
	dataset := testDataset(season, rows)
	for index := range dataset.Dataset.Rows {
		dataset.Dataset.Rows[index].Eligible = false
	}
	return dataset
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
	require.Equal(t, 2, sparseCellCount(t, result.Sparse, "other"))
	require.Equal(t, 2, sparseCellCount(t, result.Sparse, "missing"))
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
			training.Dataset.Rows[index].ShotType = "slap"
		} else {
			training.Dataset.Rows[index].ShotType = "wrist"
		}
	}
	config := DefaultConfig()
	config.BootstrapSamples = 0
	result, err := Evaluate([]SeasonDataset{training}, testDataset(20232024, 80), config)
	require.NoError(t, err)
	coefficient := coefficientFor(t, result.Models[2], "shot_type_slap")
	require.False(t, math.IsNaN(coefficient))
	require.False(t, math.IsInf(coefficient, 0))
	require.Less(t, math.Abs(coefficient), maxTestCoefficient)

	stronger := config
	stronger.Ridge = strongTestRidge
	strongerResult, err := Evaluate([]SeasonDataset{training}, testDataset(20232024, 80), stronger)
	require.NoError(t, err)
	strongerCoefficient := coefficientFor(t, strongerResult.Models[2], "shot_type_slap")
	require.Less(t, math.Abs(strongerCoefficient), math.Abs(coefficient))
}

func coefficientFor(t *testing.T, model Model, name string) float64 {
	t.Helper()
	index := slices.Index(model.FeatureNames, name)
	require.NotEqual(t, -1, index)
	return model.Coefficients[index]
}

func TestFitEventRecordsOrderedTrainingIdentity(t *testing.T) {
	model, err := FitEvent([]SeasonDataset{testDataset(20202021, 80), testDataset(20192020, 80)}, DefaultRidge)
	require.NoError(t, err)
	require.Equal(t, "event_model", model.Kind)
	require.Equal(t, []int32{20192020, 20202021}, model.TrainingSeasons)
	require.Equal(t, []string{"source-20192020", "source-20202021"}, model.SourceHashes)
	require.NotEmpty(t, model.Hash)
}

func sparseCellCount(t *testing.T, cells []SparseCell, shotType string) int {
	t.Helper()
	for _, cell := range cells {
		if cell.ShotType == shotType && cell.Strength == string(xgfeature.StrengthEven) {
			return cell.N
		}
	}
	require.Failf(t, "missing sparse cell", "shot type %q", shotType)
	return 0
}
