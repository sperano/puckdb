-- name: ListXGFeatureEvents :many
-- Every play in each final game of one season/type. xgfeature orders and
-- filters in Go so a shot can only see the events preceding it.
SELECT
    g.id AS game_id,
    g.season,
    g.game_type,
    g.game_date,
    g.home_team_id,
    g.away_team_id,
    e.event_id,
    e.period,
    e.period_type,
    e.time_in_period,
    e.situation_code,
    e.home_team_defending_side,
    e.type_desc_key,
    e.sort_order,
    e.x_coord,
    e.y_coord,
    e.event_owner_team_id,
    e.shot_type,
    e.shooting_player_id,
    e.scoring_player_id,
    e.goalie_in_net_id
FROM games g
JOIN play_events e ON e.game_id = g.id
WHERE g.season = sqlc.arg(season)
  AND g.game_type = sqlc.arg(game_type)::game_type
  AND g.game_state IN ('FINAL', 'OFF')
ORDER BY g.game_date, g.id, e.period, e.sort_order, e.event_id;
