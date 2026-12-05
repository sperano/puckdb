-- Freshness of player feature snapshots (internal/playerfeature, wiki
-- puckdb/player-feature-snapshots.md). Every import that may change a
-- season's feature inputs (games, game_skater_stats, game_goalie_stats)
-- bumps the season's input revision once its writes are committed; a
-- snapshot records the revision its build read in the same database
-- snapshot as its input rows. A snapshot whose revision is below the
-- season's current one is stale: its inputs may have changed since. A build
-- that reads the rows of an import before that import's bump only makes a
-- snapshot look stale too early, never fresh too early.
CREATE TABLE player_feature_input_revisions (
    season integer PRIMARY KEY,
    revision bigint NOT NULL CHECK (revision > 0),
    changed_at timestamp with time zone NOT NULL
);

-- Snapshots built before this migration read no revision: 0, so the first
-- tracked import makes them stale.
ALTER TABLE player_feature_snapshots
    ADD COLUMN input_revision bigint NOT NULL DEFAULT 0 CHECK (input_revision >= 0);
