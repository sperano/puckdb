package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/simfixtures"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/temporal"
	"github.com/sperano/puckdb/internal/worker/simulation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
)

// experimentResolver is a resolver over a private database holding the
// fixture season, with a Temporal mock recording every start.
type experimentResolver struct {
	r      *Resolver
	pool   *pgxpool.Pool
	mc     *MockTemporalClient
	starts []client.StartWorkflowOptions
	args   []any
}

func newExperimentResolver(t *testing.T, startErr error) *experimentResolver {
	t.Helper()
	pool := simfixtures.NewPool(t, simfixtures.NewDatabase(t))
	simfixtures.NewSeeder(t, pool).Exec(`INSERT INTO seasons (id, standings_start, standings_end)
		VALUES ($1, DATE '2024-10-04', DATE '2025-04-17')`, helperFixtureSeason)
	e := &experimentResolver{pool: pool, mc: &MockTemporalClient{}}
	e.mc.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			e.starts = append(e.starts, args.Get(1).(client.StartWorkflowOptions))
			e.args = append(e.args, args.Get(3))
		}).
		Return(&MockWorkflowRun{}, startErr)
	e.r = &Resolver{DB: pool, Queries: sqlcdb.New(pool), TemporalClient: e.mc}
	return e
}

func TestCreateSimExperimentBatchStoresTheGridAndStartsItsWorkflow(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()

	batch, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	assert.Equal(t, "baselines", batch.Name)
	assert.Equal(t, string(simulation.ExperimentBatchPending), batch.Status)
	assert.Equal(t, simulation.WorkflowIDForExperimentBatch(int32(batch.ID)), batch.WorkflowID)
	assert.Equal(t, simulation.ExperimentSpecVersion, batch.SpecVersion)
	assert.Equal(t, 5.0, batch.MaxCostUsd)
	assert.Equal(t, 1.0, batch.MaxCostUsdPerRun)
	assert.Equal(t, simulation.DefaultExperimentConcurrentRuns, batch.MaxConcurrentRuns)
	assert.Equal(t, simulation.DefaultExperimentAttemptsPerRun, batch.MaxAttemptsPerRun)
	assert.Equal(t, 0.0, batch.SpentUsd)
	assert.NotEmpty(t, batch.CreatedAt)

	spec, err := buildExperimentSpec(validExperimentInput())
	require.NoError(t, err)
	hash, err := spec.Hash()
	require.NoError(t, err)
	assert.Equal(t, hash, batch.SpecHash)
	var stored simulation.ExperimentSpec
	require.NoError(t, json.Unmarshal([]byte(batch.Spec), &stored))
	assert.Equal(t, spec, stored)

	require.Len(t, e.starts, 1)
	assert.Equal(t, client.StartWorkflowOptions{
		ID:                                       batch.WorkflowID,
		TaskQueue:                                temporal.QueueTasks,
		WorkflowIDReusePolicy:                    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
		WorkflowIDConflictPolicy:                 enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
		WorkflowExecutionErrorWhenAlreadyStarted: true,
	}, e.starts[0])
	assert.Equal(t, []any{simulation.ExperimentBatchInput{BatchID: int32(batch.ID)}}, e.args[0])

	runs, err := e.r.loadSimExperimentRuns(ctx, int32(batch.ID))
	require.NoError(t, err)
	require.Len(t, runs, 4)
	type cell struct {
		index, seed, rotation int
		order                 []string
	}
	var got []cell
	for _, run := range runs {
		got = append(got, cell{run.RunIndex, run.Seed, run.DraftRotation, run.ArmOrder})
		assert.Equal(t, string(simulation.ExperimentRunPending), run.Status)
		assert.Equal(t, simulation.DefaultExperimentVariant, run.Variant)
		assert.Nil(t, run.PoolID)
		assert.Empty(t, run.AttemptHistory)
	}
	assert.Equal(t, []cell{
		{0, 1, 0, []string{"best", "stream"}},
		{1, 1, 1, []string{"stream", "best"}},
		{2, 2, 0, []string{"best", "stream"}},
		{3, 2, 1, []string{"stream", "best"}},
	}, got)
}

// A retried create (same name, same spec) returns the batch and starts
// nothing more; another spec under the name is refused.
func TestCreateSimExperimentBatchIsIdempotentOnItsName(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	first, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `UPDATE sim_experiment_batches SET status = 'running' WHERE id = $1`, first.ID)
	require.NoError(t, err)

	again, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	assert.Equal(t, first.ID, again.ID)
	assert.Len(t, e.starts, 1, "no second start")

	other := validExperimentInput()
	other.Seeds = []int{3}
	_, err = e.r.createSimExperimentBatchImpl(ctx, other)
	require.ErrorIs(t, err, ErrExperimentNameTaken)

	var batches, runs int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM sim_experiment_batches`).Scan(&batches))
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM sim_experiment_runs`).Scan(&runs))
	assert.Equal(t, 1, batches)
	assert.Equal(t, 4, runs)
}

// A batch whose workflow failed to start stays pending; retrying the
// create starts it.
func TestCreateSimExperimentBatchRetryStartsAPendingBatch(t *testing.T) {
	t.Parallel()
	boom := errors.New("temporal down")
	e := newExperimentResolver(t, boom)
	ctx := context.Background()
	_, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.ErrorIs(t, err, boom)
	assert.ErrorContains(t, err, "stays pending")

	e.mc.ExpectedCalls = nil
	e.mc.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) { e.starts = append(e.starts, args.Get(1).(client.StartWorkflowOptions)) }).
		Return(&MockWorkflowRun{}, nil)
	batch, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	require.Len(t, e.starts, 2)
	assert.Equal(t, batch.WorkflowID, e.starts[1].ID)
}

func TestCreateSimExperimentBatchRejectsAnUnknownSeasonBeforeStoring(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	input := validExperimentInput()
	input.Seasons = []int{19001901}
	_, err := e.r.createSimExperimentBatchImpl(context.Background(), input)
	require.ErrorContains(t, err, "season 19001901")
	var batches int
	require.NoError(t, e.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM sim_experiment_batches`).Scan(&batches))
	assert.Zero(t, batches)
	assert.Empty(t, e.starts)
}

// Resume refuses a running batch (Temporal refuses the duplicate start)
// and a complete one (without asking Temporal), and starts the others.
func TestResumeSimExperimentBatch(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	batch, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	id := batch.ID

	_, err = e.pool.Exec(ctx, `UPDATE sim_experiment_batches SET status = 'incomplete' WHERE id = $1`, id)
	require.NoError(t, err)
	resumed, err := e.r.resumeSimExperimentBatchImpl(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, batch.ID, resumed.ID)
	require.Len(t, e.starts, 2)
	assert.Equal(t, batch.WorkflowID, e.starts[1].ID)

	e.mc.ExpectedCalls = nil
	e.mc.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, serviceerror.NewWorkflowExecutionAlreadyStarted("already started", "", ""))
	_, err = e.r.resumeSimExperimentBatchImpl(ctx, id)
	require.ErrorIs(t, err, ErrExperimentBatchRunning)

	_, err = e.pool.Exec(ctx, `UPDATE sim_experiment_batches SET status = 'complete' WHERE id = $1`, id)
	require.NoError(t, err)
	// A mock with no expectations panics if Temporal is called.
	e.r.TemporalClient = &MockTemporalClient{}
	_, err = e.r.resumeSimExperimentBatchImpl(ctx, id)
	require.ErrorIs(t, err, ErrExperimentBatchComplete)

	_, err = e.r.resumeSimExperimentBatchImpl(ctx, id+1)
	var notFound *ExperimentBatchNotFoundError
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, int32(id+1), notFound.ID)
}

func TestCancelSimExperimentBatchCancelsItsWorkflow(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	batch, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	e.mc.On("CancelWorkflow", mock.Anything, batch.WorkflowID, "").Return(nil).Once()

	got, err := e.r.cancelSimExperimentBatchImpl(ctx, batch.ID)
	require.NoError(t, err)
	assert.Equal(t, batch.ID, got.ID)
	e.mc.AssertExpectations(t)

	boom := errors.New("not found")
	e.mc.On("CancelWorkflow", mock.Anything, "sim-batch-999", "").Return(boom)
	_, err = e.r.cancelSimExperimentBatchImpl(ctx, 999)
	require.ErrorIs(t, err, boom)
}

// The reads attach attempts to runs, take the run's pool from its latest
// attempt and sum every attempt's live pool spend.
func TestSimExperimentBatchReadsRunsAttemptsAndSpend(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	batch, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)

	acts := newExperimentActivityRunner(t, e.pool)
	runs, err := e.r.loadSimExperimentRuns(ctx, int32(batch.ID))
	require.NoError(t, err)
	first, err := acts.start(int32(batch.ID), int32(runs[0].ID), 1)
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `UPDATE sim_pools SET total_llm_cost_usd = 0.25 WHERE id = $1`, first)
	require.NoError(t, err)
	_, err = acts.finish(int32(runs[0].ID), 1, "boom")
	require.NoError(t, err)
	second, err := acts.start(int32(batch.ID), int32(runs[0].ID), 2)
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `UPDATE sim_pools SET total_llm_cost_usd = 0.5 WHERE id = $1`, second)
	require.NoError(t, err)

	got, err := e.r.loadSimExperimentBatch(ctx, int32(batch.ID))
	require.NoError(t, err)
	assert.InDelta(t, 0.75, got.SpentUsd, 1e-9)

	runs, err = e.r.loadSimExperimentRuns(ctx, int32(batch.ID))
	require.NoError(t, err)
	run := runs[0]
	assert.Equal(t, string(simulation.ExperimentRunRunning), run.Status)
	assert.Equal(t, 2, run.Attempts)
	require.NotNil(t, run.PoolID)
	assert.Equal(t, int(second), *run.PoolID)
	require.Len(t, run.AttemptHistory, 2)
	assert.Equal(t, "failed", run.AttemptHistory[0].Status)
	assert.Equal(t, "boom", run.AttemptHistory[0].Error)
	assert.InDelta(t, 0.25, run.AttemptHistory[0].CostUsd, 1e-9)
	assert.NotNil(t, run.AttemptHistory[0].FinishedAt)
	assert.Equal(t, "running", run.AttemptHistory[1].Status)
	assert.Equal(t, "w1", run.AttemptHistory[1].BuildVersion)
	assert.Nil(t, run.AttemptHistory[1].FinishedAt)

	all, err := e.r.listSimExperimentBatches(ctx, nil)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.InDelta(t, 0.75, all[0].SpentUsd, 1e-9)

	missing, err := e.r.loadSimExperimentBatch(ctx, int32(batch.ID)+1)
	require.NoError(t, err)
	assert.Nil(t, missing)
}

// The list keeps the latest limit batches, newest first, each with its
// own spend (a batch with no attempt spent nothing), and refuses a limit
// outside [1, maxExperimentBatchListLimit].
func TestListSimExperimentBatchesLimitsAndReadsEachSpend(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	older, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	acts := newExperimentActivityRunner(t, e.pool)
	runs, err := e.r.loadSimExperimentRuns(ctx, int32(older.ID))
	require.NoError(t, err)
	poolID, err := acts.start(int32(older.ID), int32(runs[0].ID), 1)
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `UPDATE sim_pools SET total_llm_cost_usd = 0.4 WHERE id = $1`, poolID)
	require.NoError(t, err)
	newerInput := validExperimentInput()
	newerInput.Name = "newer"
	newer, err := e.r.createSimExperimentBatchImpl(ctx, newerInput)
	require.NoError(t, err)

	all, err := e.r.listSimExperimentBatches(ctx, nil)
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, []int{newer.ID, older.ID}, []int{all[0].ID, all[1].ID})
	assert.Equal(t, 0.0, all[0].SpentUsd)
	assert.InDelta(t, 0.4, all[1].SpentUsd, 1e-9)

	one := 1
	latest, err := e.r.listSimExperimentBatches(ctx, &one)
	require.NoError(t, err)
	require.Len(t, latest, 1)
	assert.Equal(t, newer.ID, latest[0].ID)

	upper := maxExperimentBatchListLimit
	capped, err := e.r.listSimExperimentBatches(ctx, &upper)
	require.NoError(t, err, "the upper bound is accepted")
	assert.Len(t, capped, 2)

	for _, bad := range []int{0, maxExperimentBatchListLimit + 1} {
		_, err := e.r.listSimExperimentBatches(ctx, &bad)
		assert.EqualError(t, err, fmt.Sprintf("limit %d out of range [1, %d]", bad, maxExperimentBatchListLimit))
	}
}

// Without a limit, the latest defaultExperimentBatchListLimit batches are
// listed, newest first.
func TestListSimExperimentBatchesDefaultsToTheLatestFifty(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	var ids []int
	for i := range defaultExperimentBatchListLimit + 1 {
		input := validExperimentInput()
		input.Name = fmt.Sprintf("batch %d", i)
		b, err := e.r.createSimExperimentBatchImpl(ctx, input)
		require.NoError(t, err)
		ids = append(ids, b.ID)
	}
	got, err := e.r.listSimExperimentBatches(ctx, nil)
	require.NoError(t, err)
	require.Len(t, got, defaultExperimentBatchListLimit)
	for i, b := range got {
		assert.Equal(t, ids[len(ids)-1-i], b.ID, "position %d", i)
	}
}

// The name is stored trimmed, so a retry with or without the spaces finds
// the same batch.
func TestCreateSimExperimentBatchTrimsTheName(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	input := validExperimentInput()
	input.Name = "  baselines \t"
	first, err := e.r.createSimExperimentBatchImpl(ctx, input)
	require.NoError(t, err)
	assert.Equal(t, "baselines", first.Name)
	_, err = e.pool.Exec(ctx, `UPDATE sim_experiment_batches SET status = 'running' WHERE id = $1`, first.ID)
	require.NoError(t, err)

	again, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	assert.Equal(t, first.ID, again.ID)
	assert.Len(t, e.starts, 1)
}

// A retried create of a batch still pending (its workflow has not marked
// it running yet, or a concurrent create started it) finds the workflow
// running: that is the create succeeding, not a failed start.
func TestCreateSimExperimentBatchRetryOfAStartingBatchSucceeds(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	first, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	require.Equal(t, string(simulation.ExperimentBatchPending), first.Status)

	e.mc.ExpectedCalls = nil
	e.mc.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, serviceerror.NewWorkflowExecutionAlreadyStarted("already started", "", "")).Once()
	again, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	assert.Equal(t, first.ID, again.ID)
	e.mc.AssertExpectations(t)
}

// An id outside int32 is refused before any narrowing: it would wrap onto
// another batch (2^32 + id addresses id). The query reads it as absent.
func TestSimExperimentBatchIDsOutsideInt32AreRefused(t *testing.T) {
	t.Parallel()
	e := newExperimentResolver(t, nil)
	ctx := context.Background()
	batch, err := e.r.createSimExperimentBatchImpl(ctx, validExperimentInput())
	require.NoError(t, err)
	// A mock with no expectations panics if Temporal is called.
	e.r.TemporalClient = &MockTemporalClient{}
	wrapped := 1<<32 + batch.ID

	_, err = e.r.cancelSimExperimentBatchImpl(ctx, wrapped)
	require.ErrorIs(t, err, ErrExperimentBatchID)
	_, err = e.r.resumeSimExperimentBatchImpl(ctx, wrapped)
	require.ErrorIs(t, err, ErrExperimentBatchID)
	_, err = e.r.cancelSimExperimentBatchImpl(ctx, 0)
	require.ErrorIs(t, err, ErrExperimentBatchID)
	got, err := e.r.getSimExperimentBatch(ctx, wrapped)
	require.NoError(t, err)
	assert.Nil(t, got)

	got, err = e.r.getSimExperimentBatch(ctx, batch.ID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, batch.ID, got.ID)
}

// experimentActivityRunner runs the real experiment activities in a test
// activity environment (they log through activity.GetLogger).
type experimentActivityRunner struct {
	acts *simulation.ExperimentActivities
	env  *testsuite.TestActivityEnvironment
}

func newExperimentActivityRunner(t *testing.T, pool *pgxpool.Pool) experimentActivityRunner {
	t.Helper()
	var ts testsuite.WorkflowTestSuite
	r := experimentActivityRunner{
		acts: &simulation.ExperimentActivities{Tx: simulation.NewPgxExperimentTransactor(pool), BuildVersion: "w1"},
		env:  ts.NewTestActivityEnvironment(),
	}
	r.env.RegisterActivity(r.acts.StartExperimentAttempt)
	r.env.RegisterActivity(r.acts.FinishExperimentAttempt)
	return r
}

func (r experimentActivityRunner) start(batchID, runID, attempt int32) (int32, error) {
	val, err := r.env.ExecuteActivity(r.acts.StartExperimentAttempt, simulation.StartExperimentAttemptInput{
		BatchID: batchID, RunID: runID, Attempt: attempt,
	})
	if err != nil {
		return 0, err
	}
	var poolID int32
	return poolID, val.Get(&poolID)
}

func (r experimentActivityRunner) finish(runID, attempt int32, childErr string) (simulation.FinishExperimentAttemptResult, error) {
	var res simulation.FinishExperimentAttemptResult
	val, err := r.env.ExecuteActivity(r.acts.FinishExperimentAttempt, simulation.FinishExperimentAttemptInput{
		RunID: runID, Attempt: attempt, ChildError: childErr,
	})
	if err != nil {
		return res, err
	}
	return res, val.Get(&res)
}
