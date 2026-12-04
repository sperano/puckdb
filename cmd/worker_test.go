package cmd

import (
	"testing"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/temporal"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkerQueueName(t *testing.T) {
	t.Parallel()
	name, err := workerQueueName(workerQueueTypeTasks)
	require.NoError(t, err)
	assert.Equal(t, temporal.QueueTasks, name)

	name, err = workerQueueName(workerQueueTypeAdmin)
	require.NoError(t, err)
	assert.Equal(t, temporal.QueueAdmin, name)

	name, err = workerQueueName(workerQueueTypeSim)
	require.NoError(t, err)
	assert.Equal(t, shared.TaskQueueSim, name)

	_, err = workerQueueName("assets")
	require.EqualError(t, err, `invalid queue type "assets": must be "tasks", "admin" or "sim"`)
}

// The error channel must hold one error per goroutine runWorker starts, or a
// goroutine that fails after the command returned blocks forever.
func TestWorkerErrChCap(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 3, workerErrChCap(workerQueueTypeTasks), "metrics + main worker + asset worker")
	assert.Equal(t, 2, workerErrChCap(workerQueueTypeAdmin), "metrics + main worker")
	assert.Equal(t, 2, workerErrChCap(workerQueueTypeSim), "metrics + sim worker")
}

func TestWorkerNeedsDataPath(t *testing.T) {
	assert.True(t, workerNeedsDataPath(workerQueueTypeTasks))
	assert.True(t, workerNeedsDataPath(workerQueueTypeAdmin))
	assert.False(t, workerNeedsDataPath(workerQueueTypeSim))
}

// The main, admin and asset workers are all built from workerOptions.
// Not parallel: workerOptions reads the global viper.
func TestWorkerOptions_ClassifyFailuresAndKeepHeartbeatDetails(t *testing.T) {
	opts, err := workerOptions()
	require.NoError(t, err)
	got := opts.Interceptors

	assert.Contains(t, got, &shared.FailureClassifierInterceptor{}, "permanent activity failures must not be retried")
	assert.Contains(t, got, &shared.HeartbeatDetailsInterceptor{})
}

// setWorkerLimit sets one worker limit flag in the global viper for the test.
func setWorkerLimit(t *testing.T, flag string, value int) {
	t.Helper()
	previous := viper.Get(flag)
	viper.Set(flag, value)
	t.Cleanup(func() { viper.Set(flag, previous) })
}

// The Temporal SDK panics in worker.New on a workflow task poller or
// execution count of 1; the worker must refuse it with an error naming the
// setting instead. Not parallel: workerOptions reads the global viper.
func TestWorkerOptions_RejectsSingleWorkflowTaskSlot(t *testing.T) {
	for _, tc := range []struct {
		flag    string
		wantErr string
	}{
		{config.FlagWorkerMaxWorkflowExecution,
			"--worker-max-workflow-execution (PUCKDB_WORKER_MAX_WORKFLOW_EXECUTION) is 1: Temporal requires at least 2 (0 keeps the SDK default)"},
		{config.FlagWorkerMaxWorkflowPollers,
			"--worker-max-workflow-pollers (PUCKDB_WORKER_MAX_WORKFLOW_POLLERS) is 1: Temporal requires at least 2 (0 keeps the SDK default)"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			setWorkerLimit(t, tc.flag, 1)
			_, err := workerOptions()
			require.EqualError(t, err, tc.wantErr)
		})
	}
}

// 0 (the SDK default) and 2 (Temporal's minimum) pass through unchanged, and
// the activity limits are not checked: 1 is valid there.
func TestWorkerOptions_AcceptsSupportedLimits(t *testing.T) {
	setWorkerLimit(t, config.FlagWorkerMaxWorkflowPollers, 2)
	setWorkerLimit(t, config.FlagWorkerMaxWorkflowExecution, 0)
	setWorkerLimit(t, config.FlagWorkerMaxActivityPollers, 1)
	setWorkerLimit(t, config.FlagWorkerMaxActivityExecution, 1)

	opts, err := workerOptions()
	require.NoError(t, err)
	assert.Equal(t, 2, opts.MaxConcurrentWorkflowTaskPollers)
	assert.Equal(t, 0, opts.MaxConcurrentWorkflowTaskExecutionSize)
	assert.Equal(t, 1, opts.MaxConcurrentActivityTaskPollers)
	assert.Equal(t, 1, opts.MaxConcurrentActivityExecutionSize)
}
