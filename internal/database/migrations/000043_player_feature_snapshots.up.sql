-- League-independent player feature snapshots (internal/playerfeature, wiki
-- puckdb/player-feature-snapshots.md): per regular-season skater and goalie,
-- totals over the season and over the last 5/10/20 games played, up to a
-- cutoff date. A snapshot is immutable; its identity is the season, the
-- cutoff, the calculation version and the hash of the input rows, so a
-- repeat build with unchanged inputs reuses it (last_seen_at moves) and a
-- corrected input row gives a new snapshot. The latest snapshot of a season
-- has the latest cutoff and, among those, the greatest last_seen_at. No column names a fantasy
-- league: league-specific (personalized) calculations live elsewhere.
CREATE TABLE player_feature_snapshots (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    season integer NOT NULL,
    cutoff date NOT NULL,
    calculation_version text NOT NULL,
    input_hash text NOT NULL,
    -- Coverage of the regular-season games dated on or before the cutoff:
    -- final games split by their box score (both clubs with skater and
    -- goalie rows, some rows, no rows), and games not final yet (postponed
    -- and cancelled games not counted).
    final_games integer NOT NULL CHECK (final_games >= 0),
    complete_games integer NOT NULL CHECK (complete_games >= 0),
    partial_games integer NOT NULL CHECK (partial_games >= 0),
    missing_games integer NOT NULL CHECK (missing_games >= 0),
    unfinished_games integer NOT NULL CHECK (unfinished_games >= 0),
    latest_game_date date,
    skaters integer NOT NULL CHECK (skaters >= 0),
    goalies integer NOT NULL CHECK (goalies >= 0),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    UNIQUE (season, cutoff, calculation_version, input_hash),
    CHECK (complete_games + partial_games + missing_games = final_games)
);

CREATE INDEX player_feature_snapshots_latest_idx
    ON player_feature_snapshots (season, cutoff DESC, last_seen_at DESC);

CREATE TABLE player_feature_skater_windows (
    snapshot_id uuid NOT NULL REFERENCES player_feature_snapshots(id) ON DELETE CASCADE,
    player_id bigint NOT NULL,
    game_window text NOT NULL CHECK (game_window IN ('season', 'last5', 'last10', 'last20')),
    team_id bigint NOT NULL,
    games_played integer NOT NULL CHECK (games_played > 0),
    first_game_date date NOT NULL,
    last_game_date date NOT NULL,
    toi_seconds integer NOT NULL,
    goals integer NOT NULL,
    assists integer NOT NULL,
    points integer NOT NULL,
    plus_minus integer NOT NULL,
    shots_on_goal integer NOT NULL,
    power_play_goals integer NOT NULL,
    power_play_points integer NOT NULL,
    hits integer NOT NULL,
    blocked_shots integer NOT NULL,
    penalty_minutes integer NOT NULL,
    PRIMARY KEY (snapshot_id, player_id, game_window)
);

CREATE TABLE player_feature_goalie_windows (
    snapshot_id uuid NOT NULL REFERENCES player_feature_snapshots(id) ON DELETE CASCADE,
    player_id bigint NOT NULL,
    game_window text NOT NULL CHECK (game_window IN ('season', 'last5', 'last10', 'last20')),
    team_id bigint NOT NULL,
    games_played integer NOT NULL CHECK (games_played > 0),
    first_game_date date NOT NULL,
    last_game_date date NOT NULL,
    games_started integer NOT NULL,
    toi_seconds integer NOT NULL,
    shots_against integer NOT NULL,
    saves integer NOT NULL,
    goals_against integer NOT NULL,
    wins integer NOT NULL,
    losses integer NOT NULL,
    ot_losses integer NOT NULL,
    shutouts integer NOT NULL,
    PRIMARY KEY (snapshot_id, player_id, game_window)
);
