package cmd

import (
	"testing"

	"github.com/sperano/puckdb/internal/temporal"
	"github.com/sperano/puckdb/internal/worker/shared"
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

// The main, admin and asset workers are all built from workerOptions.
// Not parallel: workerOptions reads the global viper.
func TestWorkerOptions_ClassifyFailuresAndKeepHeartbeatDetails(t *testing.T) {
	got := workerOptions().Interceptors

	assert.Contains(t, got, &shared.FailureClassifierInterceptor{}, "permanent activity failures must not be retried")
	assert.Contains(t, got, &shared.HeartbeatDetailsInterceptor{})
}
