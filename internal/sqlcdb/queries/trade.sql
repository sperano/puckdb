-- Queries of the trade scenario builder (internal/trade).

-- name: ListTradeReplacementPlayers :many
-- The league's imported player pool without the players on any team's
-- roster on roster_date, with each player's current NHL club when he is
-- matched to an NHL player with one (0 otherwise).
SELECT lp.player_id::integer AS yahoo_player_id,
       lp.full_name,
       lp.eligible_positions,
       lp.status,
       COALESCE(p.team_id, 0)::bigint AS nhl_team_id
FROM yahoo_league_players lp
LEFT JOIN players p ON p.yahoo_id = lp.player_id
WHERE lp.league_key = sqlc.arg(league_key)
  AND NOT EXISTS (
    SELECT 1 FROM yahoo_team_rosters r
    WHERE r.league_id = sqlc.arg(league_id) AND r.date = sqlc.arg(roster_date)::date AND r.player_id = lp.player_id
  )
ORDER BY lp.player_id;

-- name: GetLatestRegularSeasonGameDate :one
-- The latest regular-season game date imported for a season (full ID such
-- as 20262027); NULL when none is.
SELECT MAX(game_date)::date AS date
FROM games
WHERE season = sqlc.arg(season) AND game_type = 'regular_season';
