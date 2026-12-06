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

// experimentRunner starts a plan's runs as child pools and tracks the
// ones in flight.
type experimentRunner struct {
	batchID int32
	budget  experimentBudget
	sel     workflow.Selector
	// children is the parent of every child pool's context, cancelled to
	// stop the pools in flight when an activity fails.
	children       workflow.Context
	cancelChildren workflow.CancelFunc
	done           []attemptOutcome
	inflight       int
}

// runExperimentRuns starts the plan's runs under the budget and waits for
// every started one. It returns the runs the budget left unstarted
// (none once the workflow is cancelled: those stay as they are). When an
// attempt activity fails, it cancels the pools in flight, waits for them
// and records their attempts before returning the error.
func runExperimentRuns(ctx workflow.Context, batchID int32, plan ExperimentPlan) ([]int32, error) {
	children, cancel := workflow.WithCancel(ctx)
	defer cancel()
	r := &experimentRunner{
		batchID: batchID, budget: experimentBudget{ExperimentBudget: plan.Budget, spent: plan.SpentUSD},
		sel: workflow.NewSelector(ctx), children: children, cancelChildren: cancel,
	}
	next := 0
	for {
		for ctx.Err() == nil && next < len(plan.Runs) && r.budget.canStart(r.inflight) {
			run := plan.Runs[next]
			next++
			if err := r.start(ctx, run); err != nil {
				return nil, r.abort(ctx, err)
			}
		}
		if r.inflight == 0 {
			break
		}
		if err := r.awaitOne(ctx); err != nil {
			return nil, r.abort(ctx, err)
		}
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

// start starts one run's attempt; a run not started (cancelled meanwhile)
// adds nothing in flight.
func (r *experimentRunner) start(ctx workflow.Context, run ExperimentRunRef) error {
	child, err := startAttempt(ctx, r.children, r.batchID, run)
	if err != nil || child == nil {
		return err
	}
	r.sel.AddFuture(child, func(f workflow.Future) {
		r.done = append(r.done, attemptOutcome{run: run, err: f.Get(ctx, nil)})
	})
	r.inflight++
	return nil
}

// awaitOne waits for a child pool to end and records every ended attempt.
// On a failed record, the attempts not yet recorded stay in r.done.
func (r *experimentRunner) awaitOne(ctx workflow.Context) error {
	r.sel.Select(ctx)
	for len(r.done) > 0 {
		o := r.done[0]
		r.done = r.done[1:]
		r.inflight--
		res, err := finishAttempt(ctx, FinishExperimentAttemptInput{RunID: o.run.RunID, Attempt: o.run.Attempt, ChildError: errorText(o.err)})
		if err != nil {
			return err
		}
		r.budget.spent += res.CostUSD
	}
	return nil
}

// abort cancels the pools in flight, waits for each and records its
// attempt (a record that fails too is logged and left for a resume to
// settle), then returns cause.
func (r *experimentRunner) abort(ctx workflow.Context, cause error) error {
	r.cancelChildren()
	for r.inflight > 0 || len(r.done) > 0 {
		if len(r.done) == 0 {
			r.sel.Select(ctx)
		}
		if err := r.recordEnded(ctx); err != nil {
			workflow.GetLogger(ctx).Warn("Failed to record an experiment attempt while aborting the batch",
				"batch_id", r.batchID, "error", err)
		}
	}
	return cause
}

// recordEnded records the ended attempts in r.done without waiting.
func (r *experimentRunner) recordEnded(ctx workflow.Context) error {
	var firstErr error
	for len(r.done) > 0 {
		o := r.done[0]
		r.done = r.done[1:]
		r.inflight--
		if _, err := finishAttempt(ctx, FinishExperimentAttemptInput{RunID: o.run.RunID, Attempt: o.run.Attempt, ChildError: errorText(o.err)}); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// startAttempt creates the run's pool and starts its workflow as a child.
// The pool is created from a disconnected context, so a cancel arriving
// meanwhile cannot leave a created pool without its attempt recorded; the
// child is then not started and the attempt is finished as not started
// (nil future). The child runs under children, a context of ctx the
// caller may cancel on its own.
func startAttempt(ctx, children workflow.Context, batchID int32, run ExperimentRunRef) (workflow.ChildWorkflowFuture, error) {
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
	childCtx := workflow.WithChildOptions(children, workflow.ChildWorkflowOptions{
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
