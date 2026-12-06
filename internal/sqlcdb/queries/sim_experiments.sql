-- Strategy lab experiment batches (wiki puckdb/simulation-experiments.md).

-- InsertSimExperimentBatch returns no row (pgx.ErrNoRows) when a batch of
-- that name exists: the caller then reads it and compares spec hashes, so a
-- retried create returns the same batch instead of a second one.
-- name: InsertSimExperimentBatch :one
INSERT INTO sim_experiment_batches (
    name, spec, spec_version, spec_hash, build_version,
    max_cost_usd, max_cost_usd_per_run, max_concurrent_runs, max_attempts_per_run
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (name) DO NOTHING
RETURNING *;

-- name: GetSimExperimentBatch :one
SELECT * FROM sim_experiment_batches WHERE id = $1;

-- name: GetSimExperimentBatchByName :one
SELECT * FROM sim_experiment_batches WHERE name = $1;

-- name: ListSimExperimentBatches :many
SELECT * FROM sim_experiment_batches ORDER BY id DESC LIMIT $1;

-- LockSimExperimentBatch serializes the plan load of overlapping batch
-- executions (a retried LoadExperimentPlan). Must run inside a transaction.
-- name: LockSimExperimentBatch :one
SELECT * FROM sim_experiment_batches WHERE id = $1 FOR UPDATE;

-- SimExperimentBatchSpend is what every pool the batch ever started has
-- spent so far (failed, cancelled and running attempts included), read
-- live from sim_pools.total_llm_cost_usd.
-- name: SimExperimentBatchSpend :one
SELECT COALESCE(SUM(p.total_llm_cost_usd), 0)::numeric AS spent_usd
FROM sim_experiment_attempts a
JOIN sim_experiment_runs r ON r.id = a.run_id
JOIN sim_pools p ON p.id = a.pool_id
WHERE r.batch_id = $1;

-- SimExperimentBatchSpends is SimExperimentBatchSpend for several batches
-- in one query; a batch with no attempt has no row.
-- name: SimExperimentBatchSpends :many
SELECT r.batch_id, COALESCE(SUM(p.total_llm_cost_usd), 0)::numeric AS spent_usd
FROM sim_experiment_attempts a
JOIN sim_experiment_runs r ON r.id = a.run_id
JOIN sim_pools p ON p.id = a.pool_id
WHERE r.batch_id = ANY(@batch_ids::int[])
GROUP BY r.batch_id;

-- name: MarkSimExperimentBatchRunning :exec
UPDATE sim_experiment_batches
SET status = 'running', error = '', started_at = NOW(), finished_at = NULL, updated_at = NOW()
WHERE id = $1;

-- name: FinishSimExperimentBatch :exec
UPDATE sim_experiment_batches
SET status = $2, error = $3, finished_at = NOW(), updated_at = NOW()
WHERE id = $1;

-- name: InsertSimExperimentRun :exec
INSERT INTO sim_experiment_runs (batch_id, run_index, season, seed, draft_rotation, variant, arm_order)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ListSimExperimentRuns :many
SELECT * FROM sim_experiment_runs WHERE batch_id = $1 ORDER BY run_index;

-- name: LockSimExperimentRun :one
SELECT * FROM sim_experiment_runs WHERE id = $1 FOR UPDATE;

-- name: SetSimExperimentRunStatus :exec
UPDATE sim_experiment_runs
SET status = $2, last_error = $3, updated_at = NOW()
WHERE id = $1;

-- name: StartSimExperimentRun :exec
UPDATE sim_experiment_runs
SET status = 'running', attempts = $2, last_error = '', updated_at = NOW()
WHERE id = $1;

-- MarkSimExperimentRunsSkipped marks the listed runs of a batch that the
-- budget left unstarted; a run that is no longer runnable keeps its status.
-- name: MarkSimExperimentRunsSkipped :exec
UPDATE sim_experiment_runs
SET status = 'skipped_budget', updated_at = NOW()
WHERE batch_id = $1
  AND id = ANY(@run_ids::int[])
  AND status IN ('pending', 'failed', 'cancelled', 'skipped_budget');

-- name: CountSimExperimentRunsByStatus :many
SELECT status, COUNT(*)::int AS runs
FROM sim_experiment_runs
WHERE batch_id = $1
GROUP BY status
ORDER BY status;

-- name: InsertSimExperimentAttempt :exec
INSERT INTO sim_experiment_attempts (run_id, attempt, pool_id, build_version)
VALUES ($1, $2, $3, $4);

-- GetSimExperimentAttempt is one attempt with its pool's live status
-- and spend.
-- name: GetSimExperimentAttempt :one
SELECT a.run_id, a.attempt, a.pool_id, a.status, a.error, a.cost_usd,
       p.status AS pool_status, p.total_llm_cost_usd AS pool_cost_usd
FROM sim_experiment_attempts a
JOIN sim_pools p ON p.id = a.pool_id
WHERE a.run_id = $1 AND a.attempt = $2;

-- FinishSimExperimentAttempt records an attempt's outcome once; a retry
-- finding it finished changes nothing (no row).
-- name: FinishSimExperimentAttempt :execrows
UPDATE sim_experiment_attempts
SET status = $3, error = $4, cost_usd = $5, finished_at = NOW()
WHERE run_id = $1 AND attempt = $2 AND status = 'running';

-- name: ListSimExperimentAttempts :many
SELECT a.run_id, a.attempt, a.pool_id, a.status, a.error, a.build_version,
       a.started_at, a.finished_at,
       p.total_llm_cost_usd AS pool_cost_usd
FROM sim_experiment_attempts a
JOIN sim_experiment_runs r ON r.id = a.run_id
JOIN sim_pools p ON p.id = a.pool_id
WHERE r.batch_id = $1
ORDER BY r.run_index, a.attempt;

-- InsertSimExperimentAgent inserts an agent of an experiment pool with its
-- draft position: a seeded pool keeps the order it was created with.
-- name: InsertSimExperimentAgent :one
INSERT INTO sim_agents (
    pool_id, provider, model, strategy,
    timeout_seconds, temperature, api_base, max_tokens, draft_position
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING id;
