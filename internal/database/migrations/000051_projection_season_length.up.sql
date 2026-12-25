-- nhl-baseline-v8 builds on v7 and follows the target season's length: its
-- max_games is the target season's scheduled games per club, and history
-- games count as a share of their season's length (see
-- internal/projection/season_length.go). It adds no config column; it fits
-- and stores its aging curve like v4 to v7.
ALTER TABLE projection_snapshots
    DROP CONSTRAINT projection_snapshots_aging_curve_check,
    ADD CONSTRAINT projection_snapshots_aging_curve_check
        CHECK (model_version NOT IN (
            'nhl-baseline-v4', 'nhl-baseline-v5', 'nhl-baseline-v6', 'nhl-baseline-v7', 'nhl-baseline-v8'
        ) OR aging_curve IS NOT NULL);
