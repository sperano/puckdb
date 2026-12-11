CREATE TABLE xg_publications (
    id BIGSERIAL PRIMARY KEY,
    season INTEGER NOT NULL,
    game_type TEXT NOT NULL,
    calculation_version TEXT NOT NULL,
    feature_version TEXT NOT NULL,
    feature_hash TEXT NOT NULL,
    model_version TEXT NOT NULL,
    model_hash TEXT NOT NULL,
    training_cutoff DATE,
    source_max_game_date DATE,
    coverage JSONB NOT NULL,
    model JSONB NOT NULL,
    built_at TIMESTAMPTZ NOT NULL,
    UNIQUE (season, game_type)
);

CREATE TABLE xg_shots (
    publication_id BIGINT NOT NULL REFERENCES xg_publications(id) ON DELETE CASCADE,
    game_id BIGINT NOT NULL,
    event_id BIGINT NOT NULL,
    game_date DATE NOT NULL,
    period INTEGER NOT NULL,
    clock TEXT NOT NULL,
    team_id BIGINT,
    shooter_id BIGINT,
    goalie_id BIGINT,
    shot_type TEXT NOT NULL,
    x DOUBLE PRECISION,
    y DOUBLE PRECISION,
    goal BOOLEAN NOT NULL,
    empty_net BOOLEAN NOT NULL,
    expected_goal DOUBLE PRECISION,
    exclusions JSONB NOT NULL,
    PRIMARY KEY (publication_id, game_id, event_id)
);

CREATE INDEX xg_shots_game ON xg_shots (publication_id, game_id, event_id);
CREATE INDEX xg_shots_shooter ON xg_shots (publication_id, shooter_id, game_id, event_id);
CREATE INDEX xg_shots_goalie ON xg_shots (publication_id, goalie_id, game_id, event_id);

CREATE TABLE xg_quality (
    publication_id BIGINT NOT NULL REFERENCES xg_publications(id) ON DELETE CASCADE,
    scope TEXT NOT NULL CHECK (scope IN ('game', 'player')),
    game_id BIGINT NOT NULL,
    player_id BIGINT,
    team_id BIGINT,
    role TEXT NOT NULL CHECK (role IN ('team', 'shooter', 'goalie')),
    attempts INTEGER NOT NULL,
    goals INTEGER NOT NULL,
    expected_goals DOUBLE PRECISION NOT NULL,
    goals_above_expected DOUBLE PRECISION NOT NULL
);

CREATE INDEX xg_quality_game ON xg_quality (publication_id, scope, game_id, role);
CREATE INDEX xg_quality_player ON xg_quality (publication_id, scope, player_id, game_id, role);
