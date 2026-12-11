-- =============================================================================
-- Yahoo Matchups Queries
-- =============================================================================

-- name: UpsertYahooMatchupBatch :batchexec
INSERT INTO yahoo_matchups (
    league_id, week, team1_id, team2_id,
    team1_points, team2_points, status,
    is_playoffs, is_consolation, week_start, week_end
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (league_id, week, team1_id, team2_id) DO UPDATE SET
    team1_points = EXCLUDED.team1_points,
    team2_points = EXCLUDED.team2_points,
    status = EXCLUDED.status,
    is_playoffs = EXCLUDED.is_playoffs,
    is_consolation = EXCLUDED.is_consolation,
    week_start = EXCLUDED.week_start,
    week_end = EXCLUDED.week_end,
    updated_at = NOW()
WHERE (yahoo_matchups.team1_points, yahoo_matchups.team2_points,
       yahoo_matchups.status, yahoo_matchups.is_playoffs,
       yahoo_matchups.is_consolation, yahoo_matchups.week_start,
       yahoo_matchups.week_end)
      IS DISTINCT FROM
      (EXCLUDED.team1_points, EXCLUDED.team2_points,
       EXCLUDED.status, EXCLUDED.is_playoffs,
       EXCLUDED.is_consolation, EXCLUDED.week_start,
       EXCLUDED.week_end);

-- name: GetYahooMatchupsByLeague :many
SELECT * FROM yahoo_matchups
WHERE league_id = $1
ORDER BY week, team1_id;

-- name: GetYahooMatchupsByWeek :many
SELECT * FROM yahoo_matchups
WHERE league_id = $1 AND week = $2
ORDER BY team1_id;

-- name: GetYahooMatchupsByTeam :many
SELECT * FROM yahoo_matchups
WHERE league_id = $1 AND (team1_id = $2 OR team2_id = $2)
ORDER BY week;

-- name: CountYahooMatchups :one
SELECT COUNT(*) FROM yahoo_matchups;

-- name: CountYahooMatchupsByLeague :one
SELECT COUNT(*) FROM yahoo_matchups WHERE league_id = $1;

-- name: GetYahooTeamMatchupOnDate :one
-- The matchup of a team whose week (week_start to week_end, inclusive) holds
-- on_date; no row when no imported matchup with week dates covers it.
SELECT * FROM yahoo_matchups
WHERE league_id = sqlc.arg(league_id)
  AND (team1_id = sqlc.arg(team_id) OR team2_id = sqlc.arg(team_id))
  AND week_start <= sqlc.arg(on_date)::date
  AND week_end >= sqlc.arg(on_date)::date
ORDER BY week
LIMIT 1;
