ALTER TABLE yahoo_matchups
    DROP CONSTRAINT IF EXISTS yahoo_matchups_week_dates_check,
    DROP COLUMN IF EXISTS week_end,
    DROP COLUMN IF EXISTS week_start;
