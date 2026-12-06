package simulation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

// ExperimentQueries is the query group of the experiment batch
// activities: the batch, run and attempt rows, plus the pool and agent
// inserts and the pool status of the pools they start.
type ExperimentQueries interface {
	LockSimExperimentBatch(ctx context.Context, id int32) (sqlcdb.SimExperimentBatch, error)
	GetSimExperimentBatch(ctx context.Context, id int32) (sqlcdb.SimExperimentBatch, error)
	MarkSimExperimentBatchRunning(ctx context.Context, id int32) error
	FinishSimExperimentBatch(ctx context.Context, arg sqlcdb.FinishSimExperimentBatchParams) error
	SimExperimentBatchSpend(ctx context.Context, batchID int32) (pgtype.Numeric, error)
	ListSimExperimentRuns(ctx context.Context, batchID int32) ([]sqlcdb.SimExperimentRun, error)
	LockSimExperimentRun(ctx context.Context, id int32) (sqlcdb.SimExperimentRun, error)
	SetSimExperimentRunStatus(ctx context.Context, arg sqlcdb.SetSimExperimentRunStatusParams) error
	StartSimExperimentRun(ctx context.Context, arg sqlcdb.StartSimExperimentRunParams) error
	MarkSimExperimentRunsSkipped(ctx context.Context, arg sqlcdb.MarkSimExperimentRunsSkippedParams) error
	CountSimExperimentRunsByStatus(ctx context.Context, batchID int32) ([]sqlcdb.CountSimExperimentRunsByStatusRow, error)
	InsertSimExperimentAttempt(ctx context.Context, arg sqlcdb.InsertSimExperimentAttemptParams) error
	GetSimExperimentAttempt(ctx context.Context, arg sqlcdb.GetSimExperimentAttemptParams) (sqlcdb.GetSimExperimentAttemptRow, error)
	FinishSimExperimentAttempt(ctx context.Context, arg sqlcdb.FinishSimExperimentAttemptParams) (int64, error)
	InsertSimPool(ctx context.Context, arg sqlcdb.InsertSimPoolParams) (sqlcdb.SimPool, error)
	InsertSimExperimentAgent(ctx context.Context, arg sqlcdb.InsertSimExperimentAgentParams) (int32, error)
	UpdateSimPoolStatus(ctx context.Context, arg sqlcdb.UpdateSimPoolStatusParams) error
}

var _ ExperimentQueries = (*sqlcdb.Queries)(nil)

// ExperimentActivities runs the activities of SimExperimentBatchWorkflow.
// Every method commits in one transaction of Tx.
type ExperimentActivities struct {
	Tx Transactor[ExperimentQueries]
	// BuildVersion is the worker's build (config.BuildNumber), recorded
	// on every attempt it starts.
	BuildVersion string
}

// NewPgxExperimentTransactor is the production Transactor of the
// experiment activities.
func NewPgxExperimentTransactor(pool *pgxpool.Pool) Transactor[ExperimentQueries] {
	return pgxExperimentTx{pool: pool}
}

type pgxExperimentTx struct{ pool *pgxpool.Pool }

func (t pgxExperimentTx) InTx(ctx context.Context, fn func(ExperimentQueries) error) error {
	return inPgxTx(ctx, t.pool, func(q *sqlcdb.Queries) error { return fn(q) })
}

// ExperimentBatchInput is the batch workflow's input and
// LoadExperimentPlan's.
type ExperimentBatchInput struct {
	BatchID int32 `json:"batch_id"`
}

// ExperimentRunRef is one run an execution should start.
type ExperimentRunRef struct {
	RunID    int32 `json:"run_id"`
	RunIndex int32 `json:"run_index"`
	// Attempt is the attempt number its next pool gets.
	Attempt int32 `json:"attempt"`
}

// ExperimentPlan is what one batch execution runs.
type ExperimentPlan struct {
	Budget ExperimentBudget `json:"budget"`
	// SpentUSD is what the batch's pools have spent so far, every
	// earlier attempt included.
	SpentUSD float64            `json:"spent_usd"`
	Runs     []ExperimentRunRef `json:"runs"`
}

// LoadExperimentPlan starts a batch execution: under the batch row lock it
// settles runs a previous execution left running (reconcileStaleRun),
// marks the batch running and lists the runnable runs in index order.
func (a *ExperimentActivities) LoadExperimentPlan(ctx context.Context, in ExperimentBatchInput) (ExperimentPlan, error) {
	var plan ExperimentPlan
	err := a.Tx.InTx(ctx, func(q ExperimentQueries) error {
		batch, err := q.LockSimExperimentBatch(ctx, in.BatchID)
		if err != nil {
			return fmt.Errorf("simulation: lock experiment batch %d: %w", in.BatchID, err)
		}
		if plan.Budget, err = budgetFromRow(batch); err != nil {
			return err
		}
		runs, err := q.ListSimExperimentRuns(ctx, in.BatchID)
		if err != nil {
			return fmt.Errorf("simulation: list experiment runs: %w", err)
		}
		for i, run := range runs {
			if ExperimentRunStatus(run.Status) == ExperimentRunRunning {
				if runs[i], err = reconcileStaleRun(ctx, q, run); err != nil {
					return err
				}
			}
		}
		if err := q.MarkSimExperimentBatchRunning(ctx, in.BatchID); err != nil {
			return fmt.Errorf("simulation: mark experiment batch running: %w", err)
		}
		if plan.SpentUSD, err = batchSpend(ctx, q, in.BatchID); err != nil {
			return err
		}
		plan.Runs = runnableRuns(runs, plan.Budget.MaxAttemptsPerRun)
		return nil
	})
	if err == nil {
		activity.GetLogger(ctx).Info("Experiment plan loaded", "batch_id", in.BatchID,
			"runs", len(plan.Runs), "spent_usd", plan.SpentUSD)
	}
	return plan, err
}

// runnableRuns lists the runs to start, in index order.
func runnableRuns(runs []sqlcdb.SimExperimentRun, maxAttempts int) []ExperimentRunRef {
	out := []ExperimentRunRef{}
	for _, run := range runs {
		if ExperimentRunStatus(run.Status).Runnable(int(run.Attempts), maxAttempts) {
			out = append(out, ExperimentRunRef{RunID: run.ID, RunIndex: run.RunIndex, Attempt: run.Attempts + 1})
		}
	}
	return out
}

// reconcileStaleRun settles a run a previous execution left running (a
// terminated batch workflow writes nothing): its latest attempt takes the
// status its pool reached, and a pool still in draft has its row marked
// cancelled so the run can be retried. Its workflow, if any, got only a
// cancel request from its closing parent and may still be running (and
// spending) meanwhile.
func reconcileStaleRun(ctx context.Context, q ExperimentQueries, run sqlcdb.SimExperimentRun) (sqlcdb.SimExperimentRun, error) {
	att, err := q.GetSimExperimentAttempt(ctx, sqlcdb.GetSimExperimentAttemptParams{RunID: run.ID, Attempt: run.Attempts})
	if err != nil {
		return run, fmt.Errorf("simulation: get attempt %d of run %d: %w", run.Attempts, run.ID, err)
	}
	poolStatus := PoolStatus(att.PoolStatus)
	reason := ""
	if poolStatus != PoolStatusComplete && poolStatus != PoolStatusPaused && poolStatus != PoolStatusCancelled {
		if err := q.UpdateSimPoolStatus(ctx, sqlcdb.UpdateSimPoolStatusParams{ID: att.PoolID, Status: string(PoolStatusCancelled)}); err != nil {
			return run, fmt.Errorf("simulation: cancel stale pool %d: %w", att.PoolID, err)
		}
		poolStatus, reason = PoolStatusCancelled, attemptErrInterrupted
	}
	status, errText := classifyAttempt(poolStatus, reason)
	if err := recordAttemptEnd(ctx, q, att, status, errText); err != nil {
		return run, err
	}
	run.Status, run.LastError = string(status), errText
	return run, nil
}

// recordAttemptEnd writes an attempt's outcome, with its pool's spend at
// that time, and copies it to the run.
func recordAttemptEnd(ctx context.Context, q ExperimentQueries, att sqlcdb.GetSimExperimentAttemptRow, status ExperimentRunStatus, errText string) error {
	if _, err := q.FinishSimExperimentAttempt(ctx, sqlcdb.FinishSimExperimentAttemptParams{
		RunID: att.RunID, Attempt: att.Attempt, Status: string(status), Error: errText, CostUSD: att.PoolCostUsd,
	}); err != nil {
		return fmt.Errorf("simulation: finish attempt %d of run %d: %w", att.Attempt, att.RunID, err)
	}
	if err := q.SetSimExperimentRunStatus(ctx, sqlcdb.SetSimExperimentRunStatusParams{
		ID: att.RunID, Status: string(status), LastError: errText,
	}); err != nil {
		return fmt.Errorf("simulation: set run %d status: %w", att.RunID, err)
	}
	return nil
}

// budgetFromRow decodes a batch's budget columns.
func budgetFromRow(b sqlcdb.SimExperimentBatch) (ExperimentBudget, error) {
	total, err := pgconv.NumericToFloat(b.MaxCostUsd)
	if err != nil {
		return ExperimentBudget{}, fmt.Errorf("simulation: decode max_cost_usd: %w", err)
	}
	perRun, err := pgconv.NumericToFloat(b.MaxCostUsdPerRun)
	if err != nil {
		return ExperimentBudget{}, fmt.Errorf("simulation: decode max_cost_usd_per_run: %w", err)
	}
	return ExperimentBudget{
		MaxCostUSD:        total,
		MaxCostUSDPerRun:  perRun,
		MaxConcurrentRuns: int(b.MaxConcurrentRuns),
		MaxAttemptsPerRun: int(b.MaxAttemptsPerRun),
	}, nil
}

// batchSpend reads the batch's live spend.
func batchSpend(ctx context.Context, q ExperimentQueries, batchID int32) (float64, error) {
	n, err := q.SimExperimentBatchSpend(ctx, batchID)
	if err != nil {
		return 0, fmt.Errorf("simulation: read experiment batch spend: %w", err)
	}
	spent, err := pgconv.NumericToFloat(n)
	if err != nil {
		return 0, fmt.Errorf("simulation: decode experiment batch spend: %w", err)
	}
	return spent, nil
}

// FinishExperimentBatchInput ends a batch execution.
type FinishExperimentBatchInput struct {
	BatchID int32             `json:"batch_id"`
	Outcome ExperimentOutcome `json:"outcome"`
	// SkippedRunIDs are the runnable runs the budget left unstarted.
	SkippedRunIDs []int32 `json:"skipped_run_ids,omitempty"`
	Error         string  `json:"error,omitempty"`
}

// FinishExperimentBatch marks the skipped runs and writes the batch's
// final status, computed from its runs (experimentBatchStatus).
func (a *ExperimentActivities) FinishExperimentBatch(ctx context.Context, in FinishExperimentBatchInput) (ExperimentBatchStatus, error) {
	var status ExperimentBatchStatus
	err := a.Tx.InTx(ctx, func(q ExperimentQueries) error {
		if len(in.SkippedRunIDs) > 0 {
			if err := q.MarkSimExperimentRunsSkipped(ctx, sqlcdb.MarkSimExperimentRunsSkippedParams{
				BatchID: in.BatchID, RunIds: in.SkippedRunIDs,
			}); err != nil {
				return fmt.Errorf("simulation: mark skipped runs: %w", err)
			}
		}
		rows, err := q.CountSimExperimentRunsByStatus(ctx, in.BatchID)
		if err != nil {
			return fmt.Errorf("simulation: count experiment runs: %w", err)
		}
		counts := make(map[ExperimentRunStatus]int, len(rows))
		for _, r := range rows {
			counts[ExperimentRunStatus(r.Status)] = int(r.Runs)
		}
		status = experimentBatchStatus(in.Outcome, counts)
		return q.FinishSimExperimentBatch(ctx, sqlcdb.FinishSimExperimentBatchParams{
			ID: in.BatchID, Status: string(status), Error: truncateError(in.Error),
		})
	})
	if err == nil {
		activity.GetLogger(ctx).Info("Experiment batch finished", "batch_id", in.BatchID, "status", string(status))
	}
	return status, err
}

// errStalePlan reports an attempt number that does not follow the run's
// stored attempts: another execution moved the run on. Not retryable.
var errStalePlan = errors.New("simulation: experiment run moved on since the plan was loaded")

// Application error types of the experiment activities' non-retryable
// errors.
const (
	// errTypePlanConflict: the run's stored attempts no longer match the
	// plan (another execution moved it on, or it has no attempt left).
	errTypePlanConflict = "ExperimentPlanConflict"
	// errTypeForeignRun: the run belongs to another batch.
	errTypeForeignRun = "ExperimentForeignRun"
	// errTypeInvalidSpec: the batch's stored spec cannot build the pool
	// (undecodable, an unknown variant or arm, an unencodable value).
	errTypeInvalidSpec = "ExperimentInvalidSpec"
)

// nonRetryable wraps err, of type errType, so Temporal does not retry the
// activity.
func nonRetryable(errType string, err error) error {
	return temporal.NewNonRetryableApplicationError(err.Error(), errType, err)
}
