//go:build integration

package simulation

// TestIntegrationExperimentBatch runs experiment batches of the three
// baseline policies through the real batch workflow, pool workflows,
// activities, PostgreSQL and a Temporal server:
//
//   - a batch runs every run as a seeded pool whose agents keep the
//     run's draft order, and completes;
//   - a second start of a running batch's workflow ID is refused, with
//     the options createSimExperimentBatch and resume use;
//   - a second batch of the same spec reproduces every run's draft,
//     rosters, totals and standings;
//   - a cancelled batch cancels its running pool and leaves the other
//     runs pending; a new execution (a resume) retries the cancelled run
//     with a new pool and runs the rest, and the batch completes.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

const (
	experimentITSeason      int32 = 20412042
	experimentITStart             = "2041-11-01"
	experimentITDays              = 10
	experimentITOffset      int64 = 4000
	experimentITSeasonDays        = 6
	experimentITTimeout           = 5 * time.Minute
	experimentITPollEvery         = 50 * time.Millisecond
	experimentITDraftRounds       = baselineTestDraftRounds
)

func TestIntegrationExperimentBatch(t *testing.T) {
	pgPool := requireIntegrationEnv(t)
	redisClient := connectRedisForTest(t)
	defer redisClient.Close()
	tc, tcCleanup := startTemporalForTest(t)
	defer tcCleanup()
	ctx := context.Background()

	cfg := smallSeasonConfig{
		Season: experimentITSeason, StartDate: experimentITStart, Days: experimentITDays,
		GamesPerDay: 1, NumTeams: 4, SkatersPerTeam: 10, GoaliesPerTeam: 2,
		Seed: 20411101, IDOffset: experimentITOffset,
	}
	seedSmallSeason(t, ctx, pgPool, cfg, 3*experimentITDraftRounds)
	defer setupExperimentWorker(t, tc, pgPool, redisClient)()

	spec := experimentITSpec()
	first := insertExperimentITBatch(t, ctx, pgPool, "it-first", spec)
	run := startExperimentITBatch(t, ctx, tc, first)
	assertDuplicateStartRefused(t, ctx, tc, first)
	waitBatch(t, ctx, run, nil)
	assertBatchStatus(t, ctx, pgPool, first, ExperimentBatchComplete)
	firstRuns := assertRunsCompleteInArmOrder(t, ctx, pgPool, spec, first, 1)

	second := insertExperimentITBatch(t, ctx, pgPool, "it-second", spec)
	waitBatch(t, ctx, startExperimentITBatch(t, ctx, tc, second), nil)
	secondRuns := assertRunsCompleteInArmOrder(t, ctx, pgPool, spec, second, 1)
	for i := range firstRuns {
		assert.Equal(t, poolOutcome(t, ctx, pgPool, firstRuns[i]), poolOutcome(t, ctx, pgPool, secondRuns[i]),
			"run %d reproduces", i)
	}

	assertCancelThenResume(t, ctx, tc, pgPool, spec)
}

// experimentITSpec: three baseline arms over the seeded season, one seed,
// every draft rotation, agent lineups, one pool at a time. The roster is
// the small season's compact one, which the stored spec carries as is
// (createSimExperimentBatch would refuse it; the activities do not
// re-validate).
func experimentITSpec() ExperimentSpec {
	roster := map[RosterSlot]int{}
	for slot, n := range smallSeasonRosterSpec {
		roster[slot] = int(n)
	}
	return ExperimentSpec{
		Seasons: []int32{experimentITSeason}, Seeds: []int64{5}, DraftRotations: 3,
		Pool: ExperimentPool{
			Categories: append([]string(nil), v1FixedCategories...), RosterPositions: roster,
			WaiverDays: smallSeasonWaiverDays, DraftRounds: experimentITDraftRounds, StopAfter: StopAfterNever,
			MaxSeasonDays: experimentITSeasonDays, LineupMode: LineupModeAgent, TurnCadence: TurnCadenceDaily,
		},
		Arms: []ExperimentArm{
			{Name: "best", Agent: ExperimentAgent{Provider: ProviderBaseline, Model: string(BaselineBestAvailable)}},
			{Name: "stream", Agent: ExperimentAgent{Provider: ProviderBaseline, Model: string(BaselineStreamer)}},
			{Name: "punt", Agent: ExperimentAgent{Provider: ProviderBaseline, Model: string(BaselinePuntGoalies)}},
		},
		Variants: []ExperimentVariant{{Name: DefaultExperimentVariant, LineupMode: LineupModeAgent, TurnCadence: TurnCadenceDaily}},
		Budget:   ExperimentBudget{MaxCostUSD: 1, MaxCostUSDPerRun: 0.5, MaxConcurrentRuns: 1, MaxAttemptsPerRun: 2},
	}
}

func setupExperimentWorker(t *testing.T, tc client.Client, pgPool *pgxpool.Pool, redisClient *redis.Client) func() {
	t.Helper()
	progressActs := &shared.ProgressActivities{RedisClient: redisClient}
	w := worker.New(tc, "puckdb-tasks", worker.Options{})
	RegisterSimPoolWorkflow(w)
	RegisterActivities(w, &Activities{Queries: sqlcdb.New(pgPool), Tx: NewPgxTransactor(pgPool)})
	RegisterExperimentBatchWorkflow(w)
	RegisterExperimentActivities(w, &ExperimentActivities{Tx: NewPgxExperimentTransactor(pgPool), BuildVersion: "it"})
	w.RegisterActivity(progressActs.Save)
	w.RegisterActivity(progressActs.Load)
	w.RegisterActivity(progressActs.DeleteBatch)
	require.NoError(t, w.Start())
	return w.Stop
}

// insertExperimentITBatch stores a batch and its runs the way
// createSimExperimentBatch does.
func insertExperimentITBatch(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, name string, spec ExperimentSpec) int32 {
	t.Helper()
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	hash, err := spec.Hash()
	require.NoError(t, err)
	total, err := pgconv.NumericFromFloat(spec.Budget.MaxCostUSD)
	require.NoError(t, err)
	perRun, err := pgconv.NumericFromFloat(spec.Budget.MaxCostUSDPerRun)
	require.NoError(t, err)
	q := sqlcdb.New(pgPool)
	batch, err := q.InsertSimExperimentBatch(ctx, sqlcdb.InsertSimExperimentBatchParams{
		Name: name, Spec: raw, SpecVersion: ExperimentSpecVersion, SpecHash: hash, BuildVersion: "it",
		MaxCostUsd: total, MaxCostUsdPerRun: perRun,
		MaxConcurrentRuns: int32(spec.Budget.MaxConcurrentRuns), MaxAttemptsPerRun: int32(spec.Budget.MaxAttemptsPerRun),
	})
	require.NoError(t, err)
	for _, r := range spec.Runs() {
		require.NoError(t, q.InsertSimExperimentRun(ctx, sqlcdb.InsertSimExperimentRunParams{
			BatchID: batch.ID, RunIndex: int32(r.Index), Season: r.Season, Seed: r.Seed,
			DraftRotation: int32(r.Rotation), Variant: r.Variant, ArmOrder: r.ArmOrder,
		}))
	}
	return batch.ID
}

// experimentITStartOptions are the start options of the API's
// startExperimentBatch.
func experimentITStartOptions(batchID int32) client.StartWorkflowOptions {
	return client.StartWorkflowOptions{
		ID:                                       WorkflowIDForExperimentBatch(batchID),
		TaskQueue:                                "puckdb-tasks",
		WorkflowIDReusePolicy:                    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
		WorkflowIDConflictPolicy:                 enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
		WorkflowExecutionErrorWhenAlreadyStarted: true,
	}
}

func startExperimentITBatch(t *testing.T, ctx context.Context, tc client.Client, batchID int32) client.WorkflowRun {
	t.Helper()
	run, err := tc.ExecuteWorkflow(ctx, experimentITStartOptions(batchID), SimExperimentBatchWorkflowName,
		ExperimentBatchInput{BatchID: batchID})
	require.NoError(t, err)
	return run
}

func assertDuplicateStartRefused(t *testing.T, ctx context.Context, tc client.Client, batchID int32) {
	t.Helper()
	_, err := tc.ExecuteWorkflow(ctx, experimentITStartOptions(batchID), SimExperimentBatchWorkflowName,
		ExperimentBatchInput{BatchID: batchID})
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	require.True(t, errors.As(err, &started), "duplicate start: %v", err)
}

// waitBatch waits for the execution; check (nil = must succeed) judges
// its error.
func waitBatch(t *testing.T, ctx context.Context, run client.WorkflowRun, check func(error) bool) {
	t.Helper()
	waitCtx, cancel := context.WithTimeout(ctx, experimentITTimeout)
	defer cancel()
	err := run.Get(waitCtx, nil)
	if check == nil {
		require.NoError(t, err)
		return
	}
	require.True(t, check(err), "batch execution ended with %v", err)
}

func assertBatchStatus(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, batchID int32, want ExperimentBatchStatus) {
	t.Helper()
	batch, err := sqlcdb.New(pgPool).GetSimExperimentBatch(ctx, batchID)
	require.NoError(t, err)
	assert.Equal(t, string(want), batch.Status, batch.Error)
	assert.True(t, batch.FinishedAt.Valid)
}

// assertRunsCompleteInArmOrder checks every run completed with attempts
// pools, its last pool seeded with the run's seed, complete, at no cost,
// with its agents in the run's draft order, and returns those pools.
func assertRunsCompleteInArmOrder(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, spec ExperimentSpec, batchID int32, attempts int32) []int32 {
	t.Helper()
	q := sqlcdb.New(pgPool)
	runs, err := q.ListSimExperimentRuns(ctx, batchID)
	require.NoError(t, err)
	require.Len(t, runs, spec.RunCount())
	pools := make([]int32, 0, len(runs))
	for _, run := range runs {
		require.Equal(t, string(ExperimentRunComplete), run.Status, "run %d: %s", run.RunIndex, run.LastError)
		require.Equal(t, attempts, run.Attempts, "run %d", run.RunIndex)
		att, err := q.GetSimExperimentAttempt(ctx, sqlcdb.GetSimExperimentAttemptParams{RunID: run.ID, Attempt: run.Attempts})
		require.NoError(t, err)
		assert.Equal(t, string(ExperimentRunComplete), att.Status)
		assert.Equal(t, string(PoolStatusComplete), att.PoolStatus)
		pool, err := q.GetSimPool(ctx, att.PoolID)
		require.NoError(t, err)
		assert.Equal(t, run.Seed, pool.Seed.Int64)
		agents, err := q.ListSimAgentsByPool(ctx, att.PoolID)
		require.NoError(t, err)
		var models []string
		for _, a := range agents {
			models = append(models, a.Model)
		}
		var want []string
		for _, name := range run.ArmOrder {
			arm, err := spec.Arm(name)
			require.NoError(t, err)
			want = append(want, arm.Agent.Model)
		}
		assert.Equal(t, want, models, "run %d draft order", run.RunIndex)
		assertBaselinePoolClean(t, ctx, pgPool, att.PoolID)
		pools = append(pools, att.PoolID)
	}
	spent, err := q.SimExperimentBatchSpend(ctx, batchID)
	require.NoError(t, err)
	f, err := pgconv.NumericToFloat(spent)
	require.NoError(t, err)
	assert.Zero(t, f)
	return pools
}

// assertCancelThenResume cancels a batch once its first pool runs, then
// resumes it.
func assertCancelThenResume(t *testing.T, ctx context.Context, tc client.Client, pgPool *pgxpool.Pool, spec ExperimentSpec) {
	t.Helper()
	q := sqlcdb.New(pgPool)
	batchID := insertExperimentITBatch(t, ctx, pgPool, "it-cancel", spec)
	run := startExperimentITBatch(t, ctx, tc, batchID)
	runs, err := q.ListSimExperimentRuns(ctx, batchID)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		r, err := q.LockSimExperimentRun(ctx, runs[0].ID)
		return err == nil && r.Status == string(ExperimentRunRunning)
	}, experimentITTimeout, experimentITPollEvery)
	require.NoError(t, tc.CancelWorkflow(ctx, WorkflowIDForExperimentBatch(batchID), ""))
	waitBatch(t, ctx, run, func(err error) bool {
		var cancelled *temporal.CanceledError
		return errors.As(err, &cancelled)
	})
	assertBatchStatus(t, ctx, pgPool, batchID, ExperimentBatchCancelled)

	// The cancel lands while some run's pool is running (usually the
	// first): that run is cancelled with its pool, the runs before it
	// completed and the ones after it were never started.
	runs, err = q.ListSimExperimentRuns(ctx, batchID)
	require.NoError(t, err)
	cancelled := -1
	for i, r := range runs {
		switch {
		case r.Status == string(ExperimentRunCancelled):
			require.Equal(t, -1, cancelled, "one run in flight")
			cancelled = i
			att, err := q.GetSimExperimentAttempt(ctx, sqlcdb.GetSimExperimentAttemptParams{RunID: r.ID, Attempt: 1})
			require.NoError(t, err)
			assert.Equal(t, string(PoolStatusCancelled), att.PoolStatus)
		case cancelled >= 0:
			assert.Equal(t, string(ExperimentRunPending), r.Status, "run %d after the cancelled one", r.RunIndex)
			assert.Zero(t, r.Attempts)
		default:
			// One pool at a time: every run before the cancelled one ran to its end.
			assert.Equal(t, string(ExperimentRunComplete), r.Status, "run %d before the cancelled one", r.RunIndex)
		}
	}
	require.GreaterOrEqual(t, cancelled, 0, "the cancel reached a running pool")

	waitBatch(t, ctx, startExperimentITBatch(t, ctx, tc, batchID), nil)
	assertBatchStatus(t, ctx, pgPool, batchID, ExperimentBatchComplete)
	runs, err = q.ListSimExperimentRuns(ctx, batchID)
	require.NoError(t, err)
	assert.Equal(t, int32(2), runs[cancelled].Attempts, "the cancelled run got a new pool")
	for _, r := range runs {
		assert.Equal(t, string(ExperimentRunComplete), r.Status, "run %d", r.RunIndex)
	}
}
