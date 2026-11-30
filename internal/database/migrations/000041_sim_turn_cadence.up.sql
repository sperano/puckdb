-- Per-pool turn cadence (wiki puckdb/simulation.md > "Turn cadence").
-- 'daily' (the default, the behaviour before this migration): every agent
-- gets a ManageRoster turn every day of the window. 'weekly': agents get a
-- turn on the window's first day and every 7th day after it; waivers, the
-- lineup autopilot, stats and standings still run every day, so a weekly
-- pool needs lineup_mode 'autopilot'. Immutable after creation, like the
-- rest of the pool configuration.
ALTER TABLE sim_pools
    ADD COLUMN turn_cadence text NOT NULL DEFAULT 'daily',
    ADD CONSTRAINT ck_sim_pools_turn_cadence
        CHECK (turn_cadence IN ('daily', 'weekly')),
    ADD CONSTRAINT ck_sim_pools_weekly_turns_autopilot
        CHECK (turn_cadence = 'daily' OR lineup_mode = 'autopilot');
