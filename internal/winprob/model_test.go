package winprob

import (
	"testing"

	"github.com/sperano/puckdb/internal/replay"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testRows(season int32) SeasonDataset {
	rows := make([]State, 0, 24)
	for game := int64(1); game <= 12; game++ {
		home := game%2 == 0
		for _, remaining := range []int32{3000, 1200} {
			diff := int32(-1)
			if home {
				diff = 1
			}
			rows = append(rows, State{GameID: game, Remaining: remaining, Score: score(diff),
				StrengthKnown: true, StrengthDiff: diff, HomeWin: home})
		}
	}
	return SeasonDataset{Season: season, Rows: rows, Games: 12, Hash: "hash", MaxDate: "2024-04-01"}
}

func score(diff int32) replay.Score { return replay.Score{Home: max(diff, 0), Away: max(-diff, 0)} }

func TestFitUsesEarlierFitAndCalibrationSeasons(t *testing.T) {
	model, err := Fit([]SeasonDataset{testRows(20222023)}, testRows(20232024), DefaultRidge)
	require.NoError(t, err)
	assert.Equal(t, []int32{20222023}, model.TrainingSeasons)
	assert.Equal(t, int32(20232024), model.CalibrationSeason)
	assert.NotEmpty(t, model.Hash)
	home, err := model.Predict(State{Remaining: 600, Score: score(2)})
	require.NoError(t, err)
	away, err := model.Predict(State{Remaining: 600, Score: score(-2)})
	require.NoError(t, err)
	assert.Greater(t, home, away)
}

func TestFitRejectsTemporalLeakageAndSingleClass(t *testing.T) {
	_, err := Fit([]SeasonDataset{testRows(20242025)}, testRows(20232024), DefaultRidge)
	assert.ErrorIs(t, err, ErrTemporalLeakage)
	oneClass := testRows(20222023)
	for i := range oneClass.Rows {
		oneClass.Rows[i].HomeWin = true
	}
	_, err = Fit([]SeasonDataset{oneClass}, testRows(20232024), DefaultRidge)
	assert.ErrorIs(t, err, ErrSingleClass)
}

func TestFitRejectsInvalidAndMissingInputs(t *testing.T) {
	_, err := Fit(nil, testRows(20232024), DefaultRidge)
	assert.ErrorIs(t, err, ErrNoTrainingRows)
	_, err = Fit([]SeasonDataset{testRows(20222023)}, SeasonDataset{Season: 20232024}, DefaultRidge)
	assert.ErrorIs(t, err, ErrNoCalibration)
	_, err = Fit([]SeasonDataset{testRows(20222023)}, testRows(20232024), 0)
	assert.ErrorIs(t, err, ErrInvalidModel)
	_, _, err = Evaluate(storyModel(), nil)
	assert.ErrorIs(t, err, ErrNoTrainingRows)
}

func TestEvaluateScoresCalibratedModelAndBaselineExactly(t *testing.T) {
	const (
		expectedModelBrier        = 0.34
		expectedModelLogLoss      = 0.916290731874155
		expectedModelECE          = 0.3
		expectedBaselineBrier     = 0.2919208008487255
		expectedBaselineLogLoss   = 0.7849182533015573
		expectedBaselineECE       = 0.20474569799809106
		metricComparisonTolerance = 1e-12
	)
	rows := []State{{Score: score(1), HomeWin: true}, {Score: score(1)}}
	metric, baseline, err := Evaluate(storyModel(), rows)
	require.NoError(t, err)
	assert.Equal(t, 2, metric.N)
	assert.Equal(t, 1, metric.HomeWins)
	assert.InDelta(t, expectedModelBrier, metric.Brier, metricComparisonTolerance)
	assert.InDelta(t, expectedModelLogLoss, metric.LogLoss, metricComparisonTolerance)
	assert.InDelta(t, expectedModelECE, metric.ECE, metricComparisonTolerance)
	assert.Equal(t, 2, baseline.N)
	assert.Equal(t, 1, baseline.HomeWins)
	assert.InDelta(t, expectedBaselineBrier, baseline.Brier, metricComparisonTolerance)
	assert.InDelta(t, expectedBaselineLogLoss, baseline.LogLoss, metricComparisonTolerance)
	assert.InDelta(t, expectedBaselineECE, baseline.ECE, metricComparisonTolerance)
}

func TestFitLogisticRejectsNonConvergence(t *testing.T) {
	const noIterations = 0
	_, err := fitLogisticIterations(testRows(20232024).Rows, DefaultRidge, noIterations)
	assert.ErrorIs(t, err, ErrInvalidModel)
}

func TestIsotonicPoolsTiedScoresBeforeMerging(t *testing.T) {
	raw := []float64{0.2, 0.2, 0.8}
	rows := []State{{HomeWin: true}, {}, {HomeWin: true}}
	assert.Equal(t, []CalibrationStep{{Upper: 0.2, Value: 0.5}, {Upper: 1, Value: 1}}, isotonic(raw, rows))

	permuted := []State{{}, {HomeWin: true}, {HomeWin: true}}
	assert.Equal(t, isotonic(raw, rows), isotonic(raw, permuted))

	merged := []State{{HomeWin: true}, {HomeWin: true}, {}}
	assert.Equal(t, []CalibrationStep{{Upper: 1, Value: 2.0 / 3.0}}, isotonic(raw, merged))
}
