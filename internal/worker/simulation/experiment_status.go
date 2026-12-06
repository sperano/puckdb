package simulation

// ExperimentBatchStatus is sim_experiment_batches.status.
type ExperimentBatchStatus string

const (
	// ExperimentBatchPending: created, no execution has loaded it yet
	// (or its workflow failed to start).
	ExperimentBatchPending ExperimentBatchStatus = "pending"
	// ExperimentBatchRunning: an execution is running its runs.
	ExperimentBatchRunning ExperimentBatchStatus = "running"
	// ExperimentBatchComplete: every run completed.
	ExperimentBatchComplete ExperimentBatchStatus = "complete"
	// ExperimentBatchIncomplete: the execution ended with failed,
	// cancelled or paused runs and none skipped for the budget.
	ExperimentBatchIncomplete ExperimentBatchStatus = "incomplete"
	// ExperimentBatchBudgetExhausted: the batch budget left runs
	// unstarted.
	ExperimentBatchBudgetExhausted ExperimentBatchStatus = "budget_exhausted"
	// ExperimentBatchCancelled: cancelSimExperimentBatch ended it.
	ExperimentBatchCancelled ExperimentBatchStatus = "cancelled"
	// ExperimentBatchFailed: the batch workflow itself failed.
	ExperimentBatchFailed ExperimentBatchStatus = "failed"
)

// ExperimentRunStatus is sim_experiment_runs.status; an attempt's status
// (sim_experiment_attempts.status) is one of running, complete, paused,
// failed and cancelled.
type ExperimentRunStatus string

const (
	ExperimentRunPending   ExperimentRunStatus = "pending"
	ExperimentRunRunning   ExperimentRunStatus = "running"
	ExperimentRunComplete  ExperimentRunStatus = "complete"
	ExperimentRunPaused    ExperimentRunStatus = "paused"
	ExperimentRunFailed    ExperimentRunStatus = "failed"
	ExperimentRunCancelled ExperimentRunStatus = "cancelled"
	// ExperimentRunSkippedBudget: the batch budget could not reserve the
	// run's per-run cap; a resume tries it again.
	ExperimentRunSkippedBudget ExperimentRunStatus = "skipped_budget"
)

// Runnable reports whether an execution of the batch should start the
// run: never started, or ended failed, cancelled or skipped, with
// attempts left. A completed run is a result, and so is a paused one (its
// pool reached the per-run cap; a new attempt would spend it again).
func (s ExperimentRunStatus) Runnable(attempts, maxAttempts int) bool {
	switch s {
	case ExperimentRunPending, ExperimentRunFailed, ExperimentRunCancelled, ExperimentRunSkippedBudget:
		return attempts < maxAttempts
	default:
		return false
	}
}

// ExperimentOutcome is how a batch execution ended, for
// FinishExperimentBatch.
type ExperimentOutcome string

const (
	// ExperimentOutcomeDone: every runnable run was started or skipped
	// and every started one ended.
	ExperimentOutcomeDone ExperimentOutcome = "done"
	// ExperimentOutcomeCancelled: the batch workflow was cancelled.
	ExperimentOutcomeCancelled ExperimentOutcome = "cancelled"
	// ExperimentOutcomeFailed: the batch workflow returned an error.
	ExperimentOutcomeFailed ExperimentOutcome = "failed"
)

// Attempt error texts recorded when the pool's own status explains the
// outcome or the pool never ran.
const (
	attemptErrPaused      = "pool reached its per-run cost cap"
	attemptErrNoTerminal  = "pool workflow ended without a terminal pool status"
	attemptErrNotStarted  = "batch cancelled before the pool workflow started"
	attemptErrInterrupted = "batch execution ended while the pool was running"
)

// classifyAttempt maps a finished pool to its attempt's status and error:
// the pool status the pool workflow wrote decides, the child workflow's
// error explains a pool that ended without one.
func classifyAttempt(poolStatus PoolStatus, childErr string) (ExperimentRunStatus, string) {
	switch poolStatus {
	case PoolStatusComplete:
		return ExperimentRunComplete, ""
	case PoolStatusPaused:
		return ExperimentRunPaused, attemptErrPaused
	case PoolStatusCancelled:
		return ExperimentRunCancelled, truncateError(childErr)
	default:
		if childErr == "" {
			childErr = attemptErrNoTerminal
		}
		return ExperimentRunFailed, truncateError(childErr)
	}
}

// experimentBatchStatus is the status a batch execution ends with, from
// its outcome and its runs' statuses at the end.
func experimentBatchStatus(outcome ExperimentOutcome, runs map[ExperimentRunStatus]int) ExperimentBatchStatus {
	switch outcome {
	case ExperimentOutcomeCancelled:
		return ExperimentBatchCancelled
	case ExperimentOutcomeFailed:
		return ExperimentBatchFailed
	}
	if runs[ExperimentRunSkippedBudget] > 0 {
		return ExperimentBatchBudgetExhausted
	}
	for status, n := range runs {
		if status != ExperimentRunComplete && n > 0 {
			return ExperimentBatchIncomplete
		}
	}
	return ExperimentBatchComplete
}
