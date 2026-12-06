package simulation

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/simfixtures"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
)

const (
	experimentTestSeason = 20232024
	experimentTestBuild  = "build-123"
	// experimentPerRunCap is the test batch's per-run cap in USD.
	experimentPerRunCap = 1.5
)

// experimentFixture is a private database holding one batch whose spec is
// testExperimentSpec over experimentTestSeason, and its runs.
type experimentFixture struct {
	pool    *pgxpool.Pool
	q       *sqlcdb.Queries
	batchID int32
	runIDs  []int32
	acts    *ExperimentActivities
	env     *testsuite.TestActivityEnvironment
}

func newExperimentFixture(t *testing.T) experimentFixture {
	t.Helper()
	pool := simfixtures.NewPool(t, simfixtures.NewDatabase(t))
	ctx := context.Background()
	_, err := pool.Exec(ctx, `INSERT INTO seasons (id, standings_start, standings_end)
		VALUES ($1, DATE '2023-10-10', DATE '2024-04-18')`, experimentTestSeason)
	require.NoError(t, err)

	spec := testExperimentSpec()
	spec.Seasons = []int32{experimentTestSeason}
	spec.Seeds = []int64{7}
	spec.Budget.MaxCostUSDPerRun = experimentPerRunCap
	spec.Variants[1].ResearchTools = true // "autopilot"
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	q := sqlcdb.New(pool)
	batch, err := q.InsertSimExperimentBatch(ctx, sqlcdb.InsertSimExperimentBatchParams{
		Name: "lab", Spec: raw, SpecVersion: ExperimentSpecVersion, SpecHash: "h", BuildVersion: "api-build",
		MaxCostUsd: numeric(t, 10), MaxCostUsdPerRun: numeric(t, experimentPerRunCap),
		MaxConcurrentRuns: 2, MaxAttemptsPerRun: 2,
	})
	require.NoError(t, err)
	f := experimentFixture{pool: pool, q: q, batchID: batch.ID,
		acts: &ExperimentActivities{Tx: NewPgxExperimentTransactor(pool), BuildVersion: experimentTestBuild}}
	for _, r := range spec.Runs() {
		require.NoError(t, q.InsertSimExperimentRun(ctx, sqlcdb.InsertSimExperimentRunParams{
			BatchID: batch.ID, RunIndex: int32(r.Index), Season: r.Season, Seed: r.Seed,
			DraftRotation: int32(r.Rotation), Variant: r.Variant, ArmOrder: r.ArmOrder,
		}))
	}
	runs, err := q.ListSimExperimentRuns(ctx, batch.ID)
	require.NoError(t, err)
	for _, r := range runs {
		f.runIDs = append(f.runIDs, r.ID)
	}
	var suite testsuite.WorkflowTestSuite
	f.env = suite.NewTestActivityEnvironment()
	for _, r := range experimentActivityRegistrations(f.acts) {
		f.env.RegisterActivity(r.fn)
	}
	return f
}

func numeric(t *testing.T, f float64) pgtype.Numeric {
	t.Helper()
	n, err := pgconv.NumericFromFloat(f)
	require.NoError(t, err)
	return n
}

func (f experimentFixture) start(t *testing.T, run int, attempt int32) (int32, error) {
	t.Helper()
	val, err := f.env.ExecuteActivity(f.acts.StartExperimentAttempt, StartExperimentAttemptInput{
		BatchID: f.batchID, RunID: f.runIDs[run], Attempt: attempt,
	})
	if err != nil {
		return 0, err
	}
	var poolID int32
	require.NoError(t, val.Get(&poolID))
	return poolID, nil
}

func (f experimentFixture) finish(t *testing.T, in FinishExperimentAttemptInput) FinishExperimentAttemptResult {
	t.Helper()
	val, err := f.env.ExecuteActivity(f.acts.FinishExperimentAttempt, in)
	require.NoError(t, err)
	var res FinishExperimentAttemptResult
	require.NoError(t, val.Get(&res))
	return res
}

func (f experimentFixture) run(t *testing.T, run int) sqlcdb.SimExperimentRun {
	t.Helper()
	r, err := f.q.LockSimExperimentRun(context.Background(), f.runIDs[run])
	require.NoError(t, err)
	return r
}

func (f experimentFixture) setPool(t *testing.T, poolID int32, status PoolStatus, cost float64) {
	t.Helper()
	_, err := f.pool.Exec(context.Background(),
		`UPDATE sim_pools SET status = $2, total_llm_cost_usd = $3 WHERE id = $1`, poolID, string(status), cost)
	require.NoError(t, err)
}

func TestStartExperimentAttemptCreatesTheSeededPoolOfTheRun(t *testing.T) {
	f := newExperimentFixture(t)
	ctx := context.Background()
	// Run 3: rotation 1, variant "autopilot".
	poolID, err := f.start(t, 3, 1)
	require.NoError(t, err)

	pool, err := f.q.GetSimPool(ctx, poolID)
	require.NoError(t, err)
	assert.Equal(t, "lab run 3 (autopilot, season 20232024, seed 7, rotation 1, attempt 1)", pool.Name)
	assert.Equal(t, int32(experimentTestSeason), pool.Season)
	assert.Equal(t, int64(7), pool.Seed.Int64)
	assert.True(t, pool.Seed.Valid)
	assert.Equal(t, string(LineupModeAutopilot), pool.LineupMode)
	assert.Equal(t, string(TurnCadenceWeekly), pool.TurnCadence)
	assert.Equal(t, int32(10), pool.MaxSeasonDays)
	assert.Equal(t, int32(3), pool.NumTeams)
	capUSD, err := pgconv.NumericToFloat(pool.MaxLLMCostUsdPerPool)
	require.NoError(t, err)
	assert.InDelta(t, experimentPerRunCap, capUSD, spendDelta)
	assert.Equal(t, string(PoolStatusDraft), pool.Status)
	assert.True(t, pool.ResearchTools, "the variant's research tools")
	assert.Equal(t, v1FixedCategories, pool.Categories)
	assert.Equal(t, [8]int32{2, 2, 2, 3, 2, 1, 6, 3}, [8]int32{
		pool.RosterC, pool.RosterLW, pool.RosterRW, pool.RosterD,
		pool.RosterG, pool.RosterUtil, pool.RosterBN, pool.RosterIR,
	}, "C, LW, RW, D, G, Util, BN, IR")
	assert.Equal(t, int32(2), pool.WaiverDays)
	assert.Equal(t, int32(21), pool.DraftRounds)
	assert.Equal(t, StopAfterNever.String(), pool.StopAfter)

	agentPoolID, err := f.start(t, 0, 1) // variant "agent"
	require.NoError(t, err)
	agentPool, err := f.q.GetSimPool(ctx, agentPoolID)
	require.NoError(t, err)
	assert.False(t, agentPool.ResearchTools)
	assert.Equal(t, string(LineupModeAgent), agentPool.LineupMode)

	agents, err := f.q.ListSimAgentsByPool(ctx, poolID)
	require.NoError(t, err)
	require.Len(t, agents, 3)
	models := []string{}
	for i, a := range agents {
		models = append(models, a.Model)
		assert.Equal(t, int32(i+1), a.DraftPosition.Int32)
		assert.Equal(t, "baseline", a.Provider)
	}
	assert.Equal(t, []string{"streamer", "punt-goalies", "best-available"}, models)

	run := f.run(t, 3)
	assert.Equal(t, string(ExperimentRunRunning), run.Status)
	assert.Equal(t, int32(1), run.Attempts)
	att, err := f.q.GetSimExperimentAttempt(ctx, sqlcdb.GetSimExperimentAttemptParams{RunID: run.ID, Attempt: 1})
	require.NoError(t, err)
	assert.Equal(t, poolID, att.PoolID)
	assert.Equal(t, string(ExperimentRunRunning), att.Status)

	cfg, err := poolConfigFromRow(pool)
	require.NoError(t, err)
	require.NotNil(t, cfg.Seed)
	assert.Equal(t, int64(7), *cfg.Seed)
}

// A retried start, or two overlapping ones, create one pool: the run row
// lock serializes them and the second finds the attempt.
func TestStartExperimentAttemptIsIdempotent(t *testing.T) {
	f := newExperimentFixture(t)
	first, err := f.start(t, 0, 1)
	require.NoError(t, err)
	again, err := f.start(t, 0, 1)
	require.NoError(t, err)
	assert.Equal(t, first, again)

	var wg sync.WaitGroup
	ids := make([]int32, 2)
	errs := make([]error, 2)
	for i := range 2 {
		var ts testsuite.WorkflowTestSuite
		env := ts.NewTestActivityEnvironment()
		env.RegisterActivity(f.acts.StartExperimentAttempt)
		wg.Go(func() {
			val, err := env.ExecuteActivity(f.acts.StartExperimentAttempt, StartExperimentAttemptInput{
				BatchID: f.batchID, RunID: f.runIDs[1], Attempt: 1,
			})
			if errs[i] = err; err == nil {
				errs[i] = val.Get(&ids[i])
			}
		})
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	assert.Equal(t, ids[0], ids[1])

	var pools int
	require.NoError(t, f.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM sim_pools`).Scan(&pools))
	assert.Equal(t, 2, pools, "one pool per run")
}

func TestStartExperimentAttemptRefusesAStaleOrForeignAttempt(t *testing.T) {
	f := newExperimentFixture(t)
	_, err := f.start(t, 0, 2)
	var appErr *temporal.ApplicationError
	require.ErrorAs(t, err, &appErr)
	assert.True(t, appErr.NonRetryable())
	assert.Equal(t, errTypePlanConflict, appErr.Type())
	assert.Contains(t, err.Error(), "run moved on since the plan was loaded")

	_, err = f.env.ExecuteActivity(f.acts.StartExperimentAttempt, StartExperimentAttemptInput{
		BatchID: f.batchID + 1, RunID: f.runIDs[0], Attempt: 1,
	})
	require.ErrorAs(t, err, &appErr)
	assert.True(t, appErr.NonRetryable())
	assert.Equal(t, errTypeForeignRun, appErr.Type())
	assert.Contains(t, err.Error(), "is not in batch")
}

func TestStartExperimentAttemptRefusesAnUndecodableSpec(t *testing.T) {
	f := newExperimentFixture(t)
	_, err := f.pool.Exec(context.Background(),
		`UPDATE sim_experiment_batches SET spec = '{"arms": 5}' WHERE id = $1`, f.batchID)
	require.NoError(t, err)
	_, err = f.start(t, 0, 1)
	var appErr *temporal.ApplicationError
	require.ErrorAs(t, err, &appErr)
	assert.True(t, appErr.NonRetryable())
	assert.Equal(t, errTypeInvalidSpec, appErr.Type())
	assert.Contains(t, err.Error(), "decode experiment spec")
	assert.Equal(t, int32(0), f.run(t, 0).Attempts, "nothing created")
}

// An attempt past the batch's max_attempts_per_run is refused as a plan
// conflict, creating nothing.
func TestStartExperimentAttemptRefusesAnAttemptBeyondTheMax(t *testing.T) {
	f := newExperimentFixture(t)
	ctx := context.Background()
	_, err := f.pool.Exec(ctx, `UPDATE sim_experiment_batches SET max_attempts_per_run = 1 WHERE id = $1`, f.batchID)
	require.NoError(t, err)
	_, err = f.start(t, 0, 1)
	require.NoError(t, err)
	f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[0], Attempt: 1, ChildError: "failed"})

	_, err = f.start(t, 0, 2)
	var appErr *temporal.ApplicationError
	require.ErrorAs(t, err, &appErr)
	assert.True(t, appErr.NonRetryable())
	assert.Equal(t, errTypePlanConflict, appErr.Type())
	assert.Contains(t, err.Error(), "attempt 2 exceeds max 1")
	assert.Equal(t, int32(1), f.run(t, 0).Attempts)
	var attempts int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT COUNT(*) FROM sim_experiment_attempts WHERE run_id = $1`,
		f.runIDs[0]).Scan(&attempts))
	assert.Equal(t, 1, attempts, "no new attempt row")
}

// A stored spec that decodes but no longer resolves the run's variant, or
// one of its arms, is refused as an invalid spec, creating nothing.
func TestStartExperimentAttemptRefusesAnUnresolvableVariantOrArm(t *testing.T) {
	for _, tc := range []struct {
		name, update, want string
	}{
		{"variant", `jsonb_set(spec, '{variants,0,name}', '"renamed"')`, "experiment variant"},
		{"arm", `jsonb_set(spec, '{arms,0,name}', '"renamed"')`, "experiment arm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExperimentFixture(t)
			ctx := context.Background()
			_, err := f.pool.Exec(ctx, `UPDATE sim_experiment_batches SET spec = `+tc.update+` WHERE id = $1`, f.batchID)
			require.NoError(t, err)
			_, err = f.start(t, 0, 1)
			var appErr *temporal.ApplicationError
			require.ErrorAs(t, err, &appErr)
			assert.True(t, appErr.NonRetryable())
			assert.Equal(t, errTypeInvalidSpec, appErr.Type())
			assert.Contains(t, err.Error(), tc.want)
			assert.Equal(t, int32(0), f.run(t, 0).Attempts, "nothing created")
			var pools int
			require.NoError(t, f.pool.QueryRow(ctx, `SELECT COUNT(*) FROM sim_pools`).Scan(&pools))
			assert.Zero(t, pools, "the pool insert rolled back")
		})
	}
}

func TestFinishExperimentAttemptRecordsThePoolOutcomeOnce(t *testing.T) {
	f := newExperimentFixture(t)
	poolID, err := f.start(t, 0, 1)
	require.NoError(t, err)
	f.setPool(t, poolID, PoolStatusComplete, 0.75)

	in := FinishExperimentAttemptInput{RunID: f.runIDs[0], Attempt: 1}
	res := f.finish(t, in)
	assert.Equal(t, ExperimentRunComplete, res.Status)
	assert.InDelta(t, 0.75, res.CostUSD, spendDelta)

	// The pool's spend moving afterwards does not change the record.
	f.setPool(t, poolID, PoolStatusComplete, 2)
	again := f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[0], Attempt: 1, ChildError: "late"})
	assert.Equal(t, res, again)
	run := f.run(t, 0)
	assert.Equal(t, string(ExperimentRunComplete), run.Status)
	assert.Empty(t, run.LastError)
}

func TestFinishExperimentAttemptClassifiesFailuresAndUnstartedPools(t *testing.T) {
	f := newExperimentFixture(t)
	ctx := context.Background()
	failedPool, err := f.start(t, 0, 1)
	require.NoError(t, err)
	res := f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[0], Attempt: 1, ChildError: "draft pick failed"})
	assert.Equal(t, ExperimentRunFailed, res.Status)
	run := f.run(t, 0)
	assert.Equal(t, "draft pick failed", run.LastError)
	pool, err := f.q.GetSimPool(ctx, failedPool)
	require.NoError(t, err)
	assert.Equal(t, string(PoolStatusDraft), pool.Status, "a failed pool keeps its status")

	unstarted, err := f.start(t, 1, 1)
	require.NoError(t, err)
	res = f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[1], Attempt: 1, NotStarted: true})
	assert.Equal(t, ExperimentRunCancelled, res.Status)
	assert.Equal(t, attemptErrNotStarted, f.run(t, 1).LastError)
	pool, err = f.q.GetSimPool(ctx, unstarted)
	require.NoError(t, err)
	assert.Equal(t, string(PoolStatusCancelled), pool.Status)

	paused, err := f.start(t, 2, 1)
	require.NoError(t, err)
	f.setPool(t, paused, PoolStatusPaused, experimentPerRunCap)
	res = f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[2], Attempt: 1})
	assert.Equal(t, ExperimentRunPaused, res.Status)
	assert.InDelta(t, experimentPerRunCap, res.CostUSD, spendDelta)
}

func (f experimentFixture) loadPlan(t *testing.T) ExperimentPlan {
	t.Helper()
	val, err := f.env.ExecuteActivity(f.acts.LoadExperimentPlan, ExperimentBatchInput{BatchID: f.batchID})
	require.NoError(t, err)
	var plan ExperimentPlan
	require.NoError(t, val.Get(&plan))
	return plan
}

// A resumed batch: completed and paused runs stay results, a failed run
// with attempts left is retried, a run out of attempts is not, a run left
// running by a terminated execution is settled from its pool, and the
// spend of every attempt counts.
func TestLoadExperimentPlanSettlesStaleRunsAndListsRunnableOnes(t *testing.T) {
	f := newExperimentFixture(t)
	ctx := context.Background()

	complete, _ := f.start(t, 0, 1)
	f.setPool(t, complete, PoolStatusComplete, 0.5)
	f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[0], Attempt: 1})

	paused, _ := f.start(t, 1, 1)
	f.setPool(t, paused, PoolStatusPaused, 1.5)
	f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[1], Attempt: 1})

	failed, _ := f.start(t, 2, 1)
	f.setPool(t, failed, PoolStatusDraft, 0.25)
	f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[2], Attempt: 1, ChildError: "boom"})

	for attempt := int32(1); attempt <= 2; attempt++ {
		_, err := f.start(t, 3, attempt)
		require.NoError(t, err)
		f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[3], Attempt: attempt, ChildError: "boom"})
	}

	stale, _ := f.start(t, 4, 1) // left running, its pool still in draft
	f.setPool(t, stale, PoolStatusDraft, 0.125)

	plan := f.loadPlan(t)
	assert.Equal(t, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: experimentPerRunCap, MaxConcurrentRuns: 2, MaxAttemptsPerRun: 2}, plan.Budget)
	assert.InDelta(t, 0.5+1.5+0.25+0.125, plan.SpentUSD, spendDelta)

	want := []ExperimentRunRef{
		{RunID: f.runIDs[2], RunIndex: 2, Attempt: 2},
		{RunID: f.runIDs[4], RunIndex: 4, Attempt: 2},
	}
	for i := 5; i < len(f.runIDs); i++ {
		want = append(want, ExperimentRunRef{RunID: f.runIDs[i], RunIndex: int32(i), Attempt: 1})
	}
	assert.Equal(t, want, plan.Runs)

	run := f.run(t, 4)
	assert.Equal(t, string(ExperimentRunCancelled), run.Status)
	assert.Equal(t, attemptErrInterrupted, run.LastError)
	pool, err := f.q.GetSimPool(ctx, stale)
	require.NoError(t, err)
	assert.Equal(t, string(PoolStatusCancelled), pool.Status)

	batch, err := f.q.GetSimExperimentBatch(ctx, f.batchID)
	require.NoError(t, err)
	assert.Equal(t, string(ExperimentBatchRunning), batch.Status)
	assert.True(t, batch.StartedAt.Valid)
}

func TestFinishExperimentBatchMarksSkippedRunsAndComputesTheStatus(t *testing.T) {
	f := newExperimentFixture(t)
	ctx := context.Background()
	for i := range f.runIDs[:len(f.runIDs)-2] {
		poolID, err := f.start(t, i, 1)
		require.NoError(t, err)
		f.setPool(t, poolID, PoolStatusComplete, 0)
		f.finish(t, FinishExperimentAttemptInput{RunID: f.runIDs[i], Attempt: 1})
	}
	skipped := f.runIDs[len(f.runIDs)-2:]
	val, err := f.env.ExecuteActivity(f.acts.FinishExperimentBatch, FinishExperimentBatchInput{
		BatchID: f.batchID, Outcome: ExperimentOutcomeDone, SkippedRunIDs: skipped,
	})
	require.NoError(t, err)
	var status ExperimentBatchStatus
	require.NoError(t, val.Get(&status))
	assert.Equal(t, ExperimentBatchBudgetExhausted, status)
	assert.Equal(t, string(ExperimentRunSkippedBudget), f.run(t, len(f.runIDs)-2).Status)
	assert.Equal(t, string(ExperimentRunSkippedBudget), f.run(t, len(f.runIDs)-1).Status)
	// A completed run listed as skipped keeps its status.
	require.NoError(t, f.q.MarkSimExperimentRunsSkipped(ctx, sqlcdb.MarkSimExperimentRunsSkippedParams{
		BatchID: f.batchID, RunIds: []int32{f.runIDs[0]},
	}))
	assert.Equal(t, string(ExperimentRunComplete), f.run(t, 0).Status)

	_, err = f.env.ExecuteActivity(f.acts.FinishExperimentBatch, FinishExperimentBatchInput{
		BatchID: f.batchID, Outcome: ExperimentOutcomeCancelled, Error: "canceled",
	})
	require.NoError(t, err)
	batch, err := f.q.GetSimExperimentBatch(ctx, f.batchID)
	require.NoError(t, err)
	assert.Equal(t, string(ExperimentBatchCancelled), batch.Status)
	assert.Equal(t, "canceled", batch.Error)
	assert.True(t, batch.FinishedAt.Valid)
}
