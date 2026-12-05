-- Player change radar alerts (internal/usagealert, wiki
-- puckdb/usage-alerts.md): the sustained usage changes internal/usagechange
-- detects over one season's games up to a cutoff, precomputed after imports.
-- A snapshot is immutable; its identity is the season, the cutoff, the
-- calculation version and the hash of its content (coverage, every
-- compared player's metric statuses and every alert), so a refresh that
-- detects the same reuses it (last_seen_at moves) and corrected data that
-- changes a detection gives a new snapshot. Freshness compares
-- input_revision with player_feature_input_revisions, which every import
-- of the season's games bumps. League-independent: no column names a
-- fantasy league.
CREATE TABLE usage_alert_snapshots (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    season integer NOT NULL,
    cutoff date NOT NULL,
    calculation_version text NOT NULL,
    feature_version text NOT NULL,
    detection_version text NOT NULL,
    content_hash text NOT NULL,
    -- Coverage of the final regular-season games dated on or before the
    -- cutoff, by input.
    final_games integer NOT NULL CHECK (final_games >= 0),
    shift_chart_games integer NOT NULL CHECK (shift_chart_games >= 0),
    play_by_play_games integer NOT NULL CHECK (play_by_play_games >= 0),
    logs_imported_games integer NOT NULL CHECK (logs_imported_games >= 0),
    logs_missing_games integer NOT NULL CHECK (logs_missing_games >= 0),
    logs_unverifiable_games integer NOT NULL CHECK (logs_unverifiable_games >= 0),
    latest_game_date date,
    skaters integer NOT NULL CHECK (skaters >= 0),
    goalies integer NOT NULL CHECK (goalies >= 0),
    alerts integer NOT NULL CHECK (alerts >= 0),
    -- Comparisons per metric and status: [{"metric", "status", "count"}].
    status_counts jsonb NOT NULL,
    input_revision bigint NOT NULL CHECK (input_revision >= 0),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    UNIQUE (season, cutoff, calculation_version, content_hash),
    CHECK (logs_imported_games + logs_missing_games + logs_unverifiable_games = final_games)
);

CREATE INDEX usage_alert_snapshots_latest_idx
    ON usage_alert_snapshots (season, cutoff DESC, last_seen_at DESC);

-- Every compared player of a snapshot with each metric's status, so a
-- reader tells "no alert: stable" from "no alert: input missing".
CREATE TABLE usage_alert_players (
    snapshot_id uuid NOT NULL REFERENCES usage_alert_snapshots(id) ON DELETE CASCADE,
    player_id bigint NOT NULL,
    role text NOT NULL CHECK (role IN ('skater', 'goalie')),
    team_id bigint NOT NULL,
    -- {"<metric>": "<status>"} in usagechange's names.
    metric_statuses jsonb NOT NULL,
    PRIMARY KEY (snapshot_id, player_id, role)
);

CREATE INDEX usage_alert_players_team_idx ON usage_alert_players (snapshot_id, team_id);

-- One alert per detected change: its numbers, the regime break, the
-- evidence games, and the date it expires (the recent window's last game
-- plus the alert lifetime).
CREATE TABLE usage_alerts (
    snapshot_id uuid NOT NULL REFERENCES usage_alert_snapshots(id) ON DELETE CASCADE,
    player_id bigint NOT NULL,
    role text NOT NULL CHECK (role IN ('skater', 'goalie')),
    metric text NOT NULL,
    rank integer NOT NULL CHECK (rank > 0),
    team_id bigint NOT NULL,
    category text NOT NULL CHECK (category IN ('usage', 'production')),
    direction text NOT NULL CHECK (direction IN ('up', 'down')),
    baseline jsonb NOT NULL,
    recent jsonb NOT NULL,
    delta double precision NOT NULL,
    std_err double precision NOT NULL,
    z double precision NOT NULL,
    ci_low double precision NOT NULL,
    ci_high double precision NOT NULL,
    supporting_games integer NOT NULL CHECK (supporting_games >= 0),
    games_with_value integer NOT NULL CHECK (games_with_value >= supporting_games),
    regime_break jsonb,
    evidence jsonb NOT NULL,
    expires_on date NOT NULL,
    PRIMARY KEY (snapshot_id, player_id, role, metric),
    UNIQUE (snapshot_id, rank)
);

CREATE INDEX usage_alerts_team_idx ON usage_alerts (snapshot_id, team_id);
