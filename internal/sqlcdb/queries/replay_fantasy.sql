-- name: ListReplayFantasyRoster :many
-- One Yahoo team's roster snapshot of one fantasy day for
-- internal/replayfantasy, with each player's NHL match (players.yahoo_id is
-- unique) and a display name: the NHL player's, else the league pool's
-- Yahoo name, else empty.
SELECT
    r.player_id AS yahoo_player_id,
    r.selected_position,
    p.id AS nhl_player_id,
    COALESCE(
        NULLIF(TRIM(COALESCE(p.first_name, '') || ' ' || COALESCE(p.last_name, '')), ''),
        lp.full_name,
        ''
    )::text AS name
FROM yahoo_team_rosters r
JOIN yahoo_leagues l ON l.id = r.league_id
LEFT JOIN players p ON p.yahoo_id = r.player_id
LEFT JOIN yahoo_league_players lp
    ON lp.league_id = r.league_id AND lp.season = l.season AND lp.player_id = r.player_id
WHERE r.league_id = sqlc.arg(league_id)
  AND r.team_id = sqlc.arg(team_id)
  AND r.date = sqlc.arg(date)
ORDER BY r.player_id;

-- name: ListReplayFantasyAppearances :many
-- The box-score rows (skater or goalie) of the given NHL players in every
-- game of one date.
SELECT s.game_id, s.player_id, s.team_id
FROM game_skater_stats s
JOIN games g ON g.id = s.game_id
WHERE g.game_date = sqlc.arg(date) AND s.player_id = ANY(sqlc.arg(player_ids)::bigint[])
UNION
SELECT s.game_id, s.player_id, s.team_id
FROM game_goalie_stats s
JOIN games g ON g.id = s.game_id
WHERE g.game_date = sqlc.arg(date) AND s.player_id = ANY(sqlc.arg(player_ids)::bigint[])
ORDER BY game_id, player_id;

-- name: ListReplayFantasyScratches :many
-- The given NHL players scratched from one game.
SELECT player_id, team_id
FROM game_scratches
WHERE game_id = sqlc.arg(game_id) AND player_id = ANY(sqlc.arg(player_ids)::bigint[])
ORDER BY player_id;
