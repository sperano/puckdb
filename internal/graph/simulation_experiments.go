package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/temporal"
	"github.com/sperano/puckdb/internal/worker/simulation"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
)

// ErrExperimentNameTaken: a batch of that name exists with another spec.
var ErrExperimentNameTaken = errors.New("a sim experiment batch of that name exists with another spec")

// ErrExperimentBatchRunning: the batch's workflow is running.
var ErrExperimentBatchRunning = errors.New("sim experiment batch is already running")

// ErrExperimentBatchComplete: every run of the batch completed.
var ErrExperimentBatchComplete = errors.New("sim experiment batch is complete: nothing to resume")

// ErrExperimentBatchID: a batch id outside 1..math.MaxInt32, which no
// batch has (narrowing it to int32 would wrap onto another batch).
var ErrExperimentBatchID = errors.New("sim experiment batch id out of range")

// defaultExperimentBatchListLimit and maxExperimentBatchListLimit bound
// simExperimentBatches.
const (
	defaultExperimentBatchListLimit = 50
	maxExperimentBatchListLimit     = 200
)

// experimentBatchID narrows a GraphQL batch id, refusing one no int32
// batch id can be.
func experimentBatchID(id int) (int32, error) {
	if id < 1 || id > math.MaxInt32 {
		return 0, fmt.Errorf("%w: %d not in [1, %d]", ErrExperimentBatchID, id, math.MaxInt32)
	}
	return int32(id), nil
}

// ExperimentBatchNotFoundError: no batch has that id.
type ExperimentBatchNotFoundError struct{ ID int32 }

func (e *ExperimentBatchNotFoundError) Error() string {
	return fmt.Sprintf("sim experiment batch %d not found", e.ID)
}

// createSimExperimentBatchImpl validates the input, stores the batch and
// its runs in one transaction, then starts its workflow. A batch of the
// same name (trimmed) and spec hash is a retried create: it is returned,
// and started only if it never was (still pending); a start refused
// because the batch already runs (a concurrent create, or one whose
// workflow has not marked it running yet) is that create succeeding.
func (r *Resolver) createSimExperimentBatchImpl(ctx context.Context, input model.CreateSimExperimentBatchInput) (*model.SimExperimentBatch, error) {
	if r.DB == nil {
		return nil, errDatabaseNotConfigured
	}
	spec, err := buildExperimentSpec(input)
	if err != nil {
		return nil, err
	}
	for _, season := range spec.Seasons {
		if _, err := r.Queries.GetSeason(ctx, season); err != nil {
			return nil, fmt.Errorf("season %d: %w", season, err)
		}
	}
	batch, created, err := r.insertExperimentBatch(ctx, strings.TrimSpace(input.Name), spec)
	if err != nil {
		return nil, err
	}
	if created || batch.Status == string(simulation.ExperimentBatchPending) {
		if err := r.startExperimentBatch(ctx, batch.ID); err != nil && !errors.Is(err, ErrExperimentBatchRunning) {
			return nil, fmt.Errorf("start sim experiment batch %d (it stays pending; resumeSimExperimentBatch starts it): %w", batch.ID, err)
		}
	}
	return r.loadSimExperimentBatch(ctx, batch.ID)
}

// insertExperimentBatch stores the batch and its runs, or returns the
// existing batch of that name when its spec hash matches (created false).
func (r *Resolver) insertExperimentBatch(ctx context.Context, name string, spec simulation.ExperimentSpec) (sqlcdb.SimExperimentBatch, bool, error) {
	hash, err := spec.Hash()
	if err != nil {
		return sqlcdb.SimExperimentBatch{}, false, fmt.Errorf("hash sim experiment spec: %w", err)
	}
	params, err := experimentBatchParams(name, spec, hash)
	if err != nil {
		return sqlcdb.SimExperimentBatch{}, false, err
	}
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return sqlcdb.SimExperimentBatch{}, false, fmt.Errorf("begin sim experiment tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op once committed
	q := r.Queries.WithTx(tx)

	batch, err := q.InsertSimExperimentBatch(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		existing, getErr := q.GetSimExperimentBatchByName(ctx, params.Name)
		if getErr != nil {
			return sqlcdb.SimExperimentBatch{}, false, fmt.Errorf("read sim experiment batch %q: %w", params.Name, getErr)
		}
		if existing.SpecHash != hash {
			return sqlcdb.SimExperimentBatch{}, false, fmt.Errorf("%w: %q", ErrExperimentNameTaken, params.Name)
		}
		return existing, false, nil
	}
	if err != nil {
		return sqlcdb.SimExperimentBatch{}, false, fmt.Errorf("insert sim experiment batch: %w", err)
	}
	for _, run := range spec.Runs() {
		if err := q.InsertSimExperimentRun(ctx, sqlcdb.InsertSimExperimentRunParams{
			BatchID: batch.ID, RunIndex: int32(run.Index), Season: run.Season, Seed: run.Seed,
			DraftRotation: int32(run.Rotation), Variant: run.Variant, ArmOrder: run.ArmOrder,
		}); err != nil {
			return sqlcdb.SimExperimentBatch{}, false, fmt.Errorf("insert sim experiment run %d: %w", run.Index, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return sqlcdb.SimExperimentBatch{}, false, fmt.Errorf("commit sim experiment batch: %w", err)
	}
	return batch, true, nil
}

// experimentBatchParams encodes the batch row.
func experimentBatchParams(name string, spec simulation.ExperimentSpec, hash string) (sqlcdb.InsertSimExperimentBatchParams, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return sqlcdb.InsertSimExperimentBatchParams{}, fmt.Errorf("encode sim experiment spec: %w", err)
	}
	total, err := pgconv.NumericFromFloat(spec.Budget.MaxCostUSD)
	if err != nil {
		return sqlcdb.InsertSimExperimentBatchParams{}, fmt.Errorf("encode maxCostUsd: %w", err)
	}
	perRun, err := pgconv.NumericFromFloat(spec.Budget.MaxCostUSDPerRun)
	if err != nil {
		return sqlcdb.InsertSimExperimentBatchParams{}, fmt.Errorf("encode maxCostUsdPerRun: %w", err)
	}
	return sqlcdb.InsertSimExperimentBatchParams{
		Name:              name,
		Spec:              raw,
		SpecVersion:       simulation.ExperimentSpecVersion,
		SpecHash:          hash,
		BuildVersion:      config.BuildNumber,
		MaxCostUsd:        total,
		MaxCostUsdPerRun:  perRun,
		MaxConcurrentRuns: int32(spec.Budget.MaxConcurrentRuns),
		MaxAttemptsPerRun: int32(spec.Budget.MaxAttemptsPerRun),
	}, nil
}

// startExperimentBatch starts a new execution of the batch's workflow.
// A closed execution of the same ID may be followed by a new one (a
// resume); a running one refuses it (ErrExperimentBatchRunning), so two
// executions never run one batch.
func (r *Resolver) startExperimentBatch(ctx context.Context, batchID int32) error {
	opts := client.StartWorkflowOptions{
		ID:                                       simulation.WorkflowIDForExperimentBatch(batchID),
		TaskQueue:                                temporal.QueueTasks,
		WorkflowIDReusePolicy:                    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
		WorkflowIDConflictPolicy:                 enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
		WorkflowExecutionErrorWhenAlreadyStarted: true,
	}
	_, err := r.TemporalClient.ExecuteWorkflow(ctx, opts, simulation.SimExperimentBatchWorkflowName,
		simulation.ExperimentBatchInput{BatchID: batchID})
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &started) {
		return fmt.Errorf("%w: batch %d", ErrExperimentBatchRunning, batchID)
	}
	return err
}

// resumeSimExperimentBatchImpl starts a new execution of a batch that is
// not complete.
func (r *Resolver) resumeSimExperimentBatchImpl(ctx context.Context, rawID int) (*model.SimExperimentBatch, error) {
	id, err := experimentBatchID(rawID)
	if err != nil {
		return nil, err
	}
	batch, err := r.Queries.GetSimExperimentBatch(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &ExperimentBatchNotFoundError{ID: id}
	}
	if err != nil {
		return nil, fmt.Errorf("read sim experiment batch %d: %w", id, err)
	}
	if batch.Status == string(simulation.ExperimentBatchComplete) {
		return nil, fmt.Errorf("%w: batch %d", ErrExperimentBatchComplete, id)
	}
	if err := r.startExperimentBatch(ctx, id); err != nil {
		return nil, err
	}
	return r.loadSimExperimentBatch(ctx, id)
}

// cancelSimExperimentBatchImpl requests the batch workflow's cancellation.
func (r *Resolver) cancelSimExperimentBatchImpl(ctx context.Context, rawID int) (*model.SimExperimentBatch, error) {
	id, err := experimentBatchID(rawID)
	if err != nil {
		return nil, err
	}
	if err := r.TemporalClient.CancelWorkflow(ctx, simulation.WorkflowIDForExperimentBatch(id), ""); err != nil {
		return nil, fmt.Errorf("cancel sim experiment batch %d: %w", id, err)
	}
	return r.loadSimExperimentBatch(ctx, id)
}

// loadSimExperimentBatch reads one batch with its spend; nil when absent.
func (r *Resolver) loadSimExperimentBatch(ctx context.Context, id int32) (*model.SimExperimentBatch, error) {
	batch, err := r.Queries.GetSimExperimentBatch(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read sim experiment batch %d: %w", id, err)
	}
	return r.decodeExperimentBatch(ctx, batch)
}

// getSimExperimentBatch is loadSimExperimentBatch for a GraphQL id: nil
// for an id no batch can have.
func (r *Resolver) getSimExperimentBatch(ctx context.Context, rawID int) (*model.SimExperimentBatch, error) {
	id, err := experimentBatchID(rawID)
	if err != nil {
		return nil, nil
	}
	return r.loadSimExperimentBatch(ctx, id)
}

// listSimExperimentBatches reads the latest limit batches, newest first,
// with their spend read in one query.
func (r *Resolver) listSimExperimentBatches(ctx context.Context, limit *int) ([]*model.SimExperimentBatch, error) {
	n := defaultExperimentBatchListLimit
	if limit != nil {
		n = *limit
	}
	if n < 1 || n > maxExperimentBatchListLimit {
		return nil, fmt.Errorf("limit %d out of range [1, %d]", n, maxExperimentBatchListLimit)
	}
	rows, err := r.Queries.ListSimExperimentBatches(ctx, int32(n))
	if err != nil {
		return nil, fmt.Errorf("list sim experiment batches: %w", err)
	}
	ids := make([]int32, len(rows))
	for i, b := range rows {
		ids[i] = b.ID
	}
	spends, err := r.Queries.SimExperimentBatchSpends(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read sim experiment batch spends: %w", err)
	}
	spent := make(map[int32]pgtype.Numeric, len(spends))
	for _, s := range spends {
		spent[s.BatchID] = s.SpentUsd
	}
	out := make([]*model.SimExperimentBatch, 0, len(rows))
	for _, b := range rows {
		m, err := decodeExperimentBatch(b, spent[b.ID])
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func (r *Resolver) decodeExperimentBatch(ctx context.Context, b sqlcdb.SimExperimentBatch) (*model.SimExperimentBatch, error) {
	spent, err := r.Queries.SimExperimentBatchSpend(ctx, b.ID)
	if err != nil {
		return nil, fmt.Errorf("read sim experiment batch %d spend: %w", b.ID, err)
	}
	return decodeExperimentBatch(b, spent)
}

// decodeExperimentBatch maps a batch row and its spend.
func decodeExperimentBatch(b sqlcdb.SimExperimentBatch, spent pgtype.Numeric) (*model.SimExperimentBatch, error) {
	nums := make([]float64, 0, 3)
	for _, n := range []pgtype.Numeric{b.MaxCostUsd, b.MaxCostUsdPerRun, spent} {
		f, err := finiteNumeric(n)
		if err != nil {
			return nil, fmt.Errorf("decode sim experiment batch %d amounts: %w", b.ID, err)
		}
		nums = append(nums, f)
	}
	return &model.SimExperimentBatch{
		ID:                int(b.ID),
		Name:              b.Name,
		Status:            b.Status,
		WorkflowID:        b.WorkflowID.String,
		Spec:              string(b.Spec),
		SpecVersion:       int(b.SpecVersion),
		SpecHash:          b.SpecHash,
		BuildVersion:      b.BuildVersion,
		MaxCostUsd:        nums[0],
		MaxCostUsdPerRun:  nums[1],
		MaxConcurrentRuns: int(b.MaxConcurrentRuns),
		MaxAttemptsPerRun: int(b.MaxAttemptsPerRun),
		SpentUsd:          nums[2],
		Error:             b.Error,
		CreatedAt:         formatTimestamp(b.CreatedAt),
		StartedAt:         optionalTimestamp(b.StartedAt),
		FinishedAt:        optionalTimestamp(b.FinishedAt),
	}, nil
}
