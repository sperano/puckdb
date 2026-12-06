package simulation

import (
	"fmt"
	"strconv"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/workflow"
)

// SimExperimentBatchWorkflowName and the experiment activity names are
// serialized into Temporal history: keep their values stable.
const SimExperimentBatchWorkflowName = "SimExperimentBatchWorkflow"

const (
	activityNameLoadExperimentPlan      = "LoadExperimentPlan"
	activityNameStartExperimentAttempt  = "StartExperimentAttempt"
	activityNameFinishExperimentAttempt = "FinishExperimentAttempt"
	activityNameFinishExperimentBatch   = "FinishExperimentBatch"
)

// experimentWorkflowIDPrefix starts every batch's workflow ID; the
// sim_experiment_batches.workflow_id generated column builds the same.
const experimentWorkflowIDPrefix = "sim-batch-"

// budgetEpsilon absorbs float rounding when a reservation lands exactly
// on the batch budget (NUMERIC columns hold six fractional digits).
const budgetEpsilon = 1e-9

// WorkflowIDForExperimentBatch returns "sim-batch-<id>".
func WorkflowIDForExperimentBatch(batchID int32) string {
	return experimentWorkflowIDPrefix + strconv.FormatInt(int64(batchID), 10)
}

// SimExperimentBatchWorkflow runs a batch's runnable runs, each as a
// SimPoolWorkflow child (wiki puckdb/simulation-experiments.md): at most
// MaxConcurrentRuns at once, and only while the budget can reserve a full
// per-run cap for every run in flight (experimentBudget). Runs left when
// it cannot, with nothing in flight, are marked skipped_budget. A failed
// run is recorded and the batch goes on; a cancel cancels the running
// pools, waits for them and leaves the unstarted runs pending, so a
// resume (a new execution of the same workflow ID) picks up where it
// stopped.
func SimExperimentBatchWorkflow(ctx workflow.Context, in ExperimentBatchInput) (retErr error) {
	defer func() {
		if retErr != nil {
			finishAbortedBatch(ctx, in.BatchID, retErr)
		}
	}()

	var plan ExperimentPlan
	dbCtx := workflow.WithActivityOptions(ctx, defaultActivityOptions())
	if err := workflow.ExecuteActivity(dbCtx, activityNameLoadExperimentPlan, in).Get(ctx, &plan); err != nil {
		return fmt.Errorf("load experiment plan: %w", err)
	}
	skipped, err := runExperimentRuns(ctx, in.BatchID, plan)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var status ExperimentBatchStatus
	if err := workflow.ExecuteActivity(dbCtx, activityNameFinishExperimentBatch, FinishExperimentBatchInput{
		BatchID: in.BatchID, Outcome: ExperimentOutcomeDone, SkippedRunIDs: skipped,
	}).Get(ctx, &status); err != nil {
		return fmt.Errorf("finish experiment batch: %w", err)
	}
	workflow.GetLogger(ctx).Info("Experiment batch done", "batch_id", in.BatchID, "status", string(status))
	return nil
}

// finishAbortedBatch writes the cancelled or failed status from a
// disconnected context (the workflow's own may be cancelled).
func finishAbortedBatch(ctx workflow.Context, batchID int32, cause error) {
	outcome := ExperimentOutcomeFailed
	if shouldMarkCancelled(cause) {
		outcome = ExperimentOutcomeCancelled
	}
	cleanupCtx, cancel := workflow.NewDisconnectedContext(ctx)
	defer cancel()
	cleanupCtx = workflow.WithActivityOptions(cleanupCtx, defaultActivityOptions())
	if err := workflow.ExecuteActivity(cleanupCtx, activityNameFinishExperimentBatch, FinishExperimentBatchInput{
		BatchID: batchID, Outcome: outcome, Error: cause.Error(),
	}).Get(cleanupCtx, nil); err != nil {
		workflow.GetLogger(ctx).Warn("Failed to record experiment batch end", "batch_id", batchID, "error", err)
	}
}

// experimentBudget is the batch's admission rule.
type experimentBudget struct {
	ExperimentBudget
	spent float64
}

// canStart reports whether one more run may start with inflight running:
// a concurrency slot is free and the spend so far plus a full per-run
// cap for every run in flight and the new one stays within the budget.
// A pool can overshoot its cap by one model call (the cap is checked
// before each call), so the batch can too, by at most one call per run.
func (b experimentBudget) canStart(inflight int) bool {
	reserved := b.spent + float64(inflight+1)*b.MaxCostUSDPerRun
	return inflight < b.MaxConcurrentRuns && reserved <= b.MaxCostUSD+budgetEpsilon
}

// attemptOutcome is a finished child pool.
type attemptOutcome struct {
	run ExperimentRunRef
	err error
}

// runExperimentRuns starts the plan's runs under the budget and waits for
// every started one. It returns the runs the budget left unstarted
// (none once the workflow is cancelled: those stay as they are).
func runExperimentRuns(ctx workflow.Context, batchID int32, plan ExperimentPlan) ([]int32, error) {
	budget := experimentBudget{ExperimentBudget: plan.Budget, spent: plan.SpentUSD}
	sel := workflow.NewSelector(ctx)
	var done []attemptOutcome
	next, inflight := 0, 0
	for {
		for ctx.Err() == nil && next < len(plan.Runs) && budget.canStart(inflight) {
			run := plan.Runs[next]
			next++
			child, err := startAttempt(ctx, batchID, run)
			if err != nil {
				return nil, err
			}
			if child == nil {
				continue
			}
			sel.AddFuture(child, func(f workflow.Future) {
				done = append(done, attemptOutcome{run: run, err: f.Get(ctx, nil)})
			})
			inflight++
		}
		if inflight == 0 {
			break
		}
		sel.Select(ctx)
		for _, o := range done {
			res, err := finishAttempt(ctx, FinishExperimentAttemptInput{RunID: o.run.RunID, Attempt: o.run.Attempt, ChildError: errorText(o.err)})
			if err != nil {
				return nil, err
			}
			budget.spent += res.CostUSD
			inflight--
		}
		done = done[:0]
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	skipped := make([]int32, 0, len(plan.Runs)-next)
	for _, run := range plan.Runs[next:] {
		skipped = append(skipped, run.RunID)
	}
	return skipped, nil
}

// startAttempt creates the run's pool and starts its workflow as a child.
// The pool is created from a disconnected context, so a cancel arriving
// meanwhile cannot leave a created pool without its attempt recorded; the
// child is then not started and the attempt is finished as not started
// (nil future).
func startAttempt(ctx workflow.Context, batchID int32, run ExperimentRunRef) (workflow.ChildWorkflowFuture, error) {
	startCtx, cancel := workflow.NewDisconnectedContext(ctx)
	defer cancel()
	startCtx = workflow.WithActivityOptions(startCtx, defaultActivityOptions())
	var poolID int32
	if err := workflow.ExecuteActivity(startCtx, activityNameStartExperimentAttempt, StartExperimentAttemptInput{
		BatchID: batchID, RunID: run.RunID, Attempt: run.Attempt,
	}).Get(startCtx, &poolID); err != nil {
		return nil, fmt.Errorf("start attempt %d of run %d: %w", run.Attempt, run.RunID, err)
	}
	if ctx.Err() != nil {
		_, err := finishAttempt(ctx, FinishExperimentAttemptInput{RunID: run.RunID, Attempt: run.Attempt, NotStarted: true})
		return nil, err
	}
	childCtx := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{
		WorkflowID:            WorkflowIDForPool(poolID),
		WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		ParentClosePolicy:     enumspb.PARENT_CLOSE_POLICY_REQUEST_CANCEL,
		WaitForCancellation:   true,
	})
	return workflow.ExecuteChildWorkflow(childCtx, SimPoolWorkflowName, SimPoolWorkflowInput{PoolID: poolID}), nil
}

// finishAttempt records an attempt's end from a disconnected context: it
// runs after a cancel too, while the cancelled pools are reported.
func finishAttempt(ctx workflow.Context, in FinishExperimentAttemptInput) (FinishExperimentAttemptResult, error) {
	finishCtx, cancel := workflow.NewDisconnectedContext(ctx)
	defer cancel()
	finishCtx = workflow.WithActivityOptions(finishCtx, defaultActivityOptions())
	var res FinishExperimentAttemptResult
	if err := workflow.ExecuteActivity(finishCtx, activityNameFinishExperimentAttempt, in).Get(finishCtx, &res); err != nil {
		return res, fmt.Errorf("finish attempt %d of run %d: %w", in.Attempt, in.RunID, err)
	}
	return res, nil
}

// errorText is err's message, empty for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
