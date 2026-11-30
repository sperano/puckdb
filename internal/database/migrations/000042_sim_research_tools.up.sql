-- Per-pool research tools (wiki puckdb/simulation.md > "Research tools").
-- false (the default, the behaviour before this migration): the agents get
-- today's prompts and tool lists, byte for byte. true: draft and daily turns
-- also offer the read-only point-in-time research tools. Immutable after
-- creation, like the rest of the pool configuration.
ALTER TABLE sim_pools
    ADD COLUMN research_tools boolean NOT NULL DEFAULT false;
