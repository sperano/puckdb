DROP TABLE IF EXISTS sim_experiment_attempts;
DROP TABLE IF EXISTS sim_experiment_runs;
DROP TABLE IF EXISTS sim_experiment_batches;
ALTER TABLE sim_pools
    DROP COLUMN IF EXISTS seed;
