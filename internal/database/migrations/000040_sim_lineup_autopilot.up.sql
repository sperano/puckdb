-- Per-pool lineup mode (wiki puckdb/simulation.md > "Lineup autopilot").
-- 'agent' (the default, the behaviour before this migration): each agent
-- sets its own lineup with set_lineup. 'autopilot': agents are not offered
-- set_lineup; the SetAutopilotLineups activity sets every agent's active
-- lineup each day, after the agent turns and before the day is scored.
-- Immutable after creation, like the rest of the pool configuration.
ALTER TABLE sim_pools
    ADD COLUMN lineup_mode text NOT NULL DEFAULT 'agent',
    ADD CONSTRAINT ck_sim_pools_lineup_mode
        CHECK (lineup_mode IN ('agent', 'autopilot'));

-- One autopilot_lineup_done marker per (pool, agent, day): the autopilot
-- commit inserts it before any other write, so a retried or overlapping
-- attempt of the same day fails on this index and writes nothing (the
-- daily_turn_done pattern of migration 000027).
CREATE UNIQUE INDEX ux_sim_transactions_autopilot_lineup_done
    ON sim_transactions (pool_id, agent_id, date)
    WHERE type = 'autopilot_lineup_done';
