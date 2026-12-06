package simulation

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExperimentRunStatusRunnable(t *testing.T) {
	const maxAttempts = 2
	cases := []struct {
		status   ExperimentRunStatus
		attempts int
		want     bool
	}{
		{ExperimentRunPending, 0, true},
		{ExperimentRunFailed, 1, true},
		{ExperimentRunCancelled, 1, true},
		{ExperimentRunSkippedBudget, 0, true},
		{ExperimentRunFailed, maxAttempts, false},
		{ExperimentRunCancelled, maxAttempts, false},
		{ExperimentRunComplete, 1, false},
		{ExperimentRunPaused, 1, false},
		{ExperimentRunRunning, 1, false},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, tc.status.Runnable(tc.attempts, maxAttempts), "%s after %d attempts", tc.status, tc.attempts)
	}
}

func TestClassifyAttempt(t *testing.T) {
	cases := []struct {
		name       string
		poolStatus PoolStatus
		childErr   string
		status     ExperimentRunStatus
		errText    string
	}{
		{"complete", PoolStatusComplete, "", ExperimentRunComplete, ""},
		{"paused by its cap", PoolStatusPaused, "", ExperimentRunPaused, attemptErrPaused},
		{"cancelled", PoolStatusCancelled, "canceled", ExperimentRunCancelled, "canceled"},
		{"failed workflow", PoolStatusDraft, "activity error", ExperimentRunFailed, "activity error"},
		{"no terminal status", PoolStatusDraft, "", ExperimentRunFailed, attemptErrNoTerminal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, errText := classifyAttempt(tc.poolStatus, tc.childErr)
			assert.Equal(t, tc.status, status)
			assert.Equal(t, tc.errText, errText)
		})
	}

	_, long := classifyAttempt(PoolStatusDraft, strings.Repeat("e", MaxExperimentErrorBytes+1))
	assert.Len(t, long, MaxExperimentErrorBytes)
}

func TestExperimentBatchStatus(t *testing.T) {
	cases := []struct {
		name    string
		outcome ExperimentOutcome
		runs    map[ExperimentRunStatus]int
		want    ExperimentBatchStatus
	}{
		{"all complete", ExperimentOutcomeDone, map[ExperimentRunStatus]int{ExperimentRunComplete: 4}, ExperimentBatchComplete},
		{"a failed run", ExperimentOutcomeDone, map[ExperimentRunStatus]int{ExperimentRunComplete: 3, ExperimentRunFailed: 1}, ExperimentBatchIncomplete},
		{"a paused run", ExperimentOutcomeDone, map[ExperimentRunStatus]int{ExperimentRunComplete: 3, ExperimentRunPaused: 1}, ExperimentBatchIncomplete},
		{"skipped for the budget", ExperimentOutcomeDone, map[ExperimentRunStatus]int{ExperimentRunFailed: 1, ExperimentRunSkippedBudget: 2}, ExperimentBatchBudgetExhausted},
		{"cancelled", ExperimentOutcomeCancelled, map[ExperimentRunStatus]int{ExperimentRunComplete: 4}, ExperimentBatchCancelled},
		{"failed", ExperimentOutcomeFailed, map[ExperimentRunStatus]int{ExperimentRunComplete: 4}, ExperimentBatchFailed},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, experimentBatchStatus(tc.outcome, tc.runs), tc.name)
	}
}

func TestExperimentBudgetCanStart(t *testing.T) {
	b := experimentBudget{ExperimentBudget: ExperimentBudget{MaxCostUSD: 3, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 2}}
	assert.True(t, b.canStart(0))
	assert.True(t, b.canStart(1))
	assert.False(t, b.canStart(2), "concurrency cap")

	b.spent = 2
	assert.True(t, b.canStart(0), "2 spent + 1 reserved = 3, exactly the budget")
	assert.False(t, b.canStart(1), "2 spent + 2 reserved exceeds the budget")

	b.spent = 2.000001
	assert.False(t, b.canStart(0))
}
