-- Strategy lab experiment batches (wiki puckdb/simulation-experiments.md).
--
-- sim_pools.seed: NULL for a pool created through createSimPool (random
-- draft order and daily processing order, as before). Set for a pool an
-- experiment batch creates: its agents are inserted with their
-- draft_position, which the workflow keeps, and the daily processing order
-- is derived from the seed, so the pool's orders are a function of its
-- configuration.
ALTER TABLE sim_pools
    ADD COLUMN seed bigint;

-- One batch: a grid of paired pools (seasons x seeds x draft rotations x
-- variants) over the same arms, with a total and a per-run spend cap. The
-- spec is the normalized input, immutable; spec_hash its canonical hash.
CREATE TABLE sim_experiment_batches (
    id serial PRIMARY KEY,
    name text NOT NULL UNIQUE CHECK (btrim(name) <> ''),
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'running', 'complete', 'incomplete',
                          'budget_exhausted', 'cancelled', 'failed')),
    spec jsonb NOT NULL,
    spec_version integer NOT NULL CHECK (spec_version > 0),
    spec_hash text NOT NULL,
    build_version text NOT NULL,
    max_cost_usd numeric NOT NULL CHECK (max_cost_usd > 0),
    max_cost_usd_per_run numeric NOT NULL
        CHECK (max_cost_usd_per_run > 0 AND max_cost_usd_per_run <= max_cost_usd),
    max_concurrent_runs integer NOT NULL CHECK (max_concurrent_runs > 0),
    max_attempts_per_run integer NOT NULL CHECK (max_attempts_per_run > 0),
    workflow_id text GENERATED ALWAYS AS ('sim-batch-' || id::text) STORED,
    error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- One cell of the grid. Every variant of one (season, seed, draft_rotation)
-- shares the seed and the draft order (arm_order: arm names by draft
-- position), which is what pairs them.
CREATE TABLE sim_experiment_runs (
    id serial PRIMARY KEY,
    batch_id integer NOT NULL REFERENCES sim_experiment_batches (id) ON DELETE CASCADE,
    run_index integer NOT NULL CHECK (run_index >= 0),
    season integer NOT NULL REFERENCES seasons (id),
    seed bigint NOT NULL,
    draft_rotation integer NOT NULL CHECK (draft_rotation >= 0),
    variant text NOT NULL,
    arm_order text[] NOT NULL,
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'running', 'complete', 'paused', 'failed',
                          'cancelled', 'skipped_budget')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (batch_id, run_index),
    UNIQUE (batch_id, season, seed, draft_rotation, variant)
);

-- Every pool a run started, failures included: a resumed batch retries a
-- failed or cancelled run with a new pool and keeps the old one here.
CREATE TABLE sim_experiment_attempts (
    run_id integer NOT NULL REFERENCES sim_experiment_runs (id) ON DELETE CASCADE,
    attempt integer NOT NULL CHECK (attempt > 0),
    pool_id integer NOT NULL UNIQUE REFERENCES sim_pools (id),
    status text NOT NULL DEFAULT 'running'
        CHECK (status IN ('running', 'complete', 'paused', 'failed', 'cancelled')),
    error text NOT NULL DEFAULT '',
    cost_usd numeric NOT NULL DEFAULT 0,
    build_version text NOT NULL,
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    PRIMARY KEY (run_id, attempt)
);
