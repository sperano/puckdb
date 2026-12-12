CREATE TABLE win_probability_publications (
    id BIGSERIAL PRIMARY KEY,
    season INTEGER NOT NULL,
    game_type TEXT NOT NULL,
    calculation_version TEXT NOT NULL,
    model_version TEXT NOT NULL,
    model_hash TEXT NOT NULL,
    training_cutoff DATE,
    model JSONB NOT NULL,
    built_at TIMESTAMPTZ NOT NULL,
    UNIQUE (season, game_type)
);
