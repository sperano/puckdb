-- Queries of the head-to-head matchup odds (internal/matchupodds).

-- name: ListMatchupOddsPlayers :many
-- The NHL player matched to each listed Yahoo player, with his name; an
-- unmatched Yahoo player returns no row.
SELECT p.yahoo_id::integer AS yahoo_player_id, p.id AS nhl_player_id, p.first_name, p.last_name
FROM players p
WHERE p.yahoo_id = ANY(sqlc.arg(yahoo_player_ids)::bigint[])
ORDER BY p.yahoo_id;

-- name: ListNHLDayImportDates :many
-- The days of one season (full ID, 20262027) between from_date and to_date
-- that the NHL day import recorded as imported.
SELECT date
FROM nhl_day_imports
WHERE season = sqlc.arg(season)
  AND date BETWEEN sqlc.arg(from_date)::date AND sqlc.arg(to_date)::date
ORDER BY date;

-- name: ListRegularSeasonGameStates :many
-- The regular-season games between from_date and to_date and whether each
-- is final (its box scores counted).
SELECT g.id, g.game_date, (g.game_state IN ('FINAL', 'OFF'))::boolean AS final
FROM games g
WHERE g.game_type = 'regular_season'
  AND g.game_date BETWEEN sqlc.arg(from_date)::date AND sqlc.arg(to_date)::date
ORDER BY g.game_date, g.id;
