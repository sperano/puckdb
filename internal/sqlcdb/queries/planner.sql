-- Queries of the weekly roster planner (internal/planner).

-- name: GetLatestYahooTeamRosterDateOnOrBefore :one
-- The latest date on or before on_or_before with an imported roster row of
-- the team; NULL when it has none by then. Reads the primary key's
-- (league_id, team_id, date) prefix.
SELECT MAX(date)::date AS date
FROM yahoo_team_rosters
WHERE league_id = sqlc.arg(league_id) AND team_id = sqlc.arg(team_id)
  AND date <= sqlc.arg(on_or_before)::date;

-- name: ListPlannerPlayerClubs :many
-- The current NHL club of each listed Yahoo player matched to an NHL player
-- with a club; an unmatched or clubless player returns no row.
SELECT p.yahoo_id::integer AS yahoo_player_id, p.team_id::bigint AS nhl_team_id
FROM players p
WHERE p.yahoo_id = ANY(sqlc.arg(yahoo_player_ids)::bigint[])
  AND p.team_id IS NOT NULL
ORDER BY p.yahoo_id;

-- name: ListPlannerTeamGames :many
-- The regular-season games of the listed clubs between from_date and
-- to_date (inclusive NHL game dates).
SELECT g.id, g.game_date, g.start_time_utc, g.game_schedule_state, g.home_team_id, g.away_team_id
FROM games g
WHERE (g.home_team_id = ANY(sqlc.arg(team_ids)::bigint[]) OR g.away_team_id = ANY(sqlc.arg(team_ids)::bigint[]))
  AND g.game_type = 'regular_season'
  AND g.game_date BETWEEN sqlc.arg(from_date)::date AND sqlc.arg(to_date)::date
ORDER BY g.game_date, g.id;

-- name: CountYahooTeamAddsSince :one
-- Players a team acquired from free agents or waivers in successful
-- transactions at or after since_unix (Yahoo's transaction timestamp).
SELECT COUNT(*)::integer AS adds
FROM yahoo_transaction_players tp
JOIN yahoo_transactions t
  ON t.league_id = tp.league_id AND t.transaction_key = tp.transaction_key
WHERE tp.league_id = sqlc.arg(league_id)
  AND tp.destination_type = 'team'
  AND tp.destination_team_key = sqlc.arg(team_key)
  AND tp.source_type IN ('freeagents', 'waivers')
  AND t.status = 'successful'
  AND t.timestamp >= sqlc.arg(since_unix)::bigint;
