ALTER TABLE sim_pools
    DROP CONSTRAINT ck_sim_pools_weekly_turns_autopilot,
    DROP CONSTRAINT ck_sim_pools_turn_cadence,
    DROP COLUMN turn_cadence;
