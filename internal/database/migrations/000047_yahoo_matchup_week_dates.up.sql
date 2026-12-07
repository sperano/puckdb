-- The first and last fantasy days of a matchup's week, as Yahoo's scoreboard
-- states them (week_start, week_end). Most weeks run Monday to Sunday, but the
-- first week and the weeks around a long break do not, so the dates cannot be
-- derived from the week number. NULL until the matchup is imported again.
ALTER TABLE yahoo_matchups
    ADD COLUMN week_start date,
    ADD COLUMN week_end date,
    ADD CONSTRAINT yahoo_matchups_week_dates_check
        CHECK (week_start IS NULL OR week_end IS NULL OR week_start <= week_end);
