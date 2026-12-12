package workflow

import (
	"context"
	"testing"

	"github.com/sperano/puckdb/internal/core"
	worknhl "github.com/sperano/puckdb/internal/worker/nhl"
	"github.com/sperano/puckdb/internal/worker/playerfeatures"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
)

// refreshTestSeasonID is the full ID of testSeasonW(2023, ...) and of
// playerLogsFixtureSeason.
const refreshTestSeasonID = 20232024

// expectRefresh expects one RefreshPlayerFeatures and one RefreshUsageAlerts
// of refreshTestSeasonID, returning featureErr and alertErr (nil: a built
// snapshot).
func expectRefresh(env *testsuite.TestWorkflowEnvironment, featureErr, alertErr error) {
	var fa *playerfeatures.Activities
	in := playerfeatures.RefreshInput{Season: refreshTestSeasonID}
	env.OnActivity(fa.RefreshPlayerFeatures, mock.Anything, in).
		Return(playerfeatures.RefreshResult{Outcome: "built", Cutoff: "2023-10-12"}, featureErr).Once()
	env.OnActivity(fa.RefreshUsageAlerts, mock.Anything, in).
		Return(playerfeatures.AlertRefreshResult{Outcome: "built", Cutoff: "2023-10-12"}, alertErr).Once()
}

// expectStreakRefresh expects one RefreshCuriosityStreaks of
// refreshTestSeasonID, returning err.
func expectStreakRefresh(env *testsuite.TestWorkflowEnvironment, err error) {
	var fa *playerfeatures.Activities
	env.OnActivity(fa.RefreshCuriosityStreaks, mock.Anything, playerfeatures.RefreshInput{Season: refreshTestSeasonID}).
		Return(playerfeatures.StreakRefreshResult{Streaks: 1}, err).Once()
}

// countRefreshes counts the RefreshPlayerFeatures, RefreshUsageAlerts and
// RefreshCuriosityStreaks calls.
func countRefreshes(env *testsuite.TestWorkflowEnvironment) *int {
	var calls int
	var fa *playerfeatures.Activities
	env.OnActivity(fa.RefreshPlayerFeatures, mock.Anything, mock.Anything).Return(
		func(context.Context, playerfeatures.RefreshInput) (playerfeatures.RefreshResult, error) {
			calls++
			return playerfeatures.RefreshResult{}, nil
		}).Maybe()
	env.OnActivity(fa.RefreshUsageAlerts, mock.Anything, mock.Anything).Return(
		func(context.Context, playerfeatures.RefreshInput) (playerfeatures.AlertRefreshResult, error) {
			calls++
			return playerfeatures.AlertRefreshResult{}, nil
		}).Maybe()
	env.OnActivity(fa.RefreshCuriosityStreaks, mock.Anything, mock.Anything).Return(
		func(context.Context, playerfeatures.RefreshInput) (playerfeatures.StreakRefreshResult, error) {
			calls++
			return playerfeatures.StreakRefreshResult{}, nil
		}).Maybe()
	return &calls
}

func importSeasonDays(t *testing.T, dayErr error) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	env := newImportSeasonDaysEnv(t)
	var ia *worknhl.ImportActivities
	env.OnActivity(ia.ImportDayIfChanged, mock.Anything, mock.Anything).
		Return(worknhl.ImportDayIfChangedResult{Origins: core.OriginCounts{}}, dayErr)
	return env
}

func TestImportNHLSeasonWorkflow_RefreshesPlayerFeaturesAfterTheImport(t *testing.T) {
	env := importSeasonDays(t, nil)
	expectRefresh(env, nil, nil)
	expectStreakRefresh(env, nil)

	env.ExecuteWorkflow(ImportNHLSeasonWorkflow, testSeasonW(2023, daysTestStart, daysTestEnd), ImportNHLSeasonOptions{})

	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestImportNHLSeasonWorkflow_FailedRefreshDoesNotFailTheImport(t *testing.T) {
	env := importSeasonDays(t, nil)
	expectRefresh(env, temporal.NewNonRetryableApplicationError("refresh failed", "test", nil), nil)
	expectStreakRefresh(env, nil)

	env.ExecuteWorkflow(ImportNHLSeasonWorkflow, testSeasonW(2023, daysTestStart, daysTestEnd), ImportNHLSeasonOptions{})

	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t) // the usage alerts refresh still ran
}

func TestImportNHLSeasonWorkflow_FailedAlertRefreshDoesNotFailTheImport(t *testing.T) {
	env := importSeasonDays(t, nil)
	expectRefresh(env, nil, temporal.NewNonRetryableApplicationError("alerts failed", "test", nil))
	expectStreakRefresh(env, nil)

	env.ExecuteWorkflow(ImportNHLSeasonWorkflow, testSeasonW(2023, daysTestStart, daysTestEnd), ImportNHLSeasonOptions{})

	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t) // the streak refresh still ran
}

func TestImportNHLSeasonWorkflow_FailedStreakRefreshDoesNotFailTheImport(t *testing.T) {
	env := importSeasonDays(t, nil)
	expectRefresh(env, nil, nil)
	expectStreakRefresh(env, temporal.NewNonRetryableApplicationError("streaks failed", "test", nil))

	env.ExecuteWorkflow(ImportNHLSeasonWorkflow, testSeasonW(2023, daysTestStart, daysTestEnd), ImportNHLSeasonOptions{})

	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestImportNHLSeasonWorkflow_FailedImportRefreshesNothing(t *testing.T) {
	env := importSeasonDays(t, temporal.NewNonRetryableApplicationError("day failed", "test", nil))
	refreshes := countRefreshes(env)

	env.ExecuteWorkflow(ImportNHLSeasonWorkflow, testSeasonW(2023, daysTestStart, daysTestEnd), ImportNHLSeasonOptions{})

	require.ErrorContains(t, env.GetWorkflowError(), "day failed")
	assert.Zero(t, *refreshes)
}

func TestImportSeasonPlayerLogsV2_RefreshesPlayerFeaturesAfterRegularLogs(t *testing.T) {
	env := newImportSeasonPlayerLogsV2Env(t)
	recordImportedPlayers(env)
	expectRefresh(env, nil, nil)
	expectStreakRefresh(env, nil)

	env.ExecuteWorkflow(ImportSeasonPlayerLogsV2Workflow,
		ImportSeasonPlayerLogsInput{Season: playerLogsFixtureSeason(), PlayerIDs: []int64{1, 2}})

	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestImportSeasonPlayerLogsV2_FailedStreakRefreshDoesNotFailTheImport(t *testing.T) {
	env := newImportSeasonPlayerLogsV2Env(t)
	recordImportedPlayers(env)
	expectRefresh(env, nil, nil)
	expectStreakRefresh(env, temporal.NewNonRetryableApplicationError("streaks failed", "test", nil))

	env.ExecuteWorkflow(ImportSeasonPlayerLogsV2Workflow,
		ImportSeasonPlayerLogsInput{Season: playerLogsFixtureSeason(), PlayerIDs: []int64{1, 2}})

	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestImportSeasonPlayerLogsV2_PlayoffLogsAloneRefreshNothing(t *testing.T) {
	env := newImportSeasonPlayerLogsV2Env(t)
	recordImportedPlayers(env)
	refreshes := countRefreshes(env)

	env.ExecuteWorkflow(ImportSeasonPlayerLogsV2Workflow,
		ImportSeasonPlayerLogsInput{Season: playerLogsFixtureSeason(), PlayoffPlayerIDs: []int64{1}})

	require.NoError(t, env.GetWorkflowError())
	assert.Zero(t, *refreshes)
}

func TestImportSeasonPlayerLogsV2_FailedImportRefreshesNothing(t *testing.T) {
	env := newImportSeasonPlayerLogsV2Env(t)
	var ia *worknhl.ImportActivities
	env.OnActivity(ia.ImportPlayerGameLogsBatch, mock.Anything, mock.Anything).
		Return((*worknhl.ImportPlayerGameLogsBatchResult)(nil), temporal.NewNonRetryableApplicationError("batch failed", "test", nil))
	refreshes := countRefreshes(env)

	env.ExecuteWorkflow(ImportSeasonPlayerLogsV2Workflow,
		ImportSeasonPlayerLogsInput{Season: playerLogsFixtureSeason(), PlayerIDs: []int64{1}})

	assert.ErrorContains(t, env.GetWorkflowError(), "batch failed")
	assert.Zero(t, *refreshes)
}
