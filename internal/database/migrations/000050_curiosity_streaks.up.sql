-- Player streaks of the historical curiosity engine (internal/curiosity),
-- rebuilt per season and game type after each NHL season import.
CREATE TABLE curiosity_streak_builds (
    season INTEGER NOT NULL,
    game_type game_type NOT NULL,
    definitions_version TEXT NOT NULL,
    input_revision BIGINT NOT NULL,
    cutoff DATE,
    final_games INTEGER NOT NULL CHECK (final_games >= 0),
    games_without_box_score INTEGER NOT NULL CHECK (games_without_box_score >= 0),
    season_open BOOLEAN NOT NULL,
    built_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (season, game_type)
);

CREATE TABLE curiosity_player_streaks (
    season INTEGER NOT NULL,
    game_type game_type NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('points', 'goals', 'assists')),
    player_id BIGINT NOT NULL,
    start_game_id BIGINT NOT NULL,
    end_game_id BIGINT NOT NULL,
    start_date DATE NOT NULL,
    end_date DATE NOT NULL,
    games INTEGER NOT NULL CHECK (games >= 2),
    stat_total INTEGER NOT NULL,
    position player_position NOT NULL,
    team_ids BIGINT[] NOT NULL,
    censored BOOLEAN NOT NULL,
    active BOOLEAN NOT NULL,
    PRIMARY KEY (season, game_type, kind, player_id, start_game_id),
    FOREIGN KEY (season, game_type) REFERENCES curiosity_streak_builds (season, game_type) ON DELETE CASCADE
);

CREATE INDEX idx_curiosity_player_streaks_rank
    ON curiosity_player_streaks (game_type, kind, games DESC, start_date, player_id);
CREATE INDEX idx_curiosity_player_streaks_player
    ON curiosity_player_streaks (player_id);
