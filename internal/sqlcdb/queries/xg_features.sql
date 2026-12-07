-- name: ListXGFeatureEvents :many
-- Every final game and its plays for one season/type. xgfeature orders and
-- filters in Go so a shot can only see the events preceding it. A header-only
-- row preserves final games whose play-by-play has not been imported.
SELECT
    g.id AS game_id,
    g.season,
    g.game_type,
    g.game_date,
    g.home_team_id,
    g.away_team_id,
    CASE WHEN e.event_id IS NULL THEN FALSE ELSE TRUE END AS has_event,
    COALESCE(e.event_id, 0)::bigint AS event_id,
    COALESCE(e.period, 0)::integer AS period,
    COALESCE(e.period_type, 'REG'::period_type) AS period_type,
    COALESCE(e.time_in_period, '') AS time_in_period,
    e.situation_code,
    e.home_team_defending_side,
    COALESCE(e.type_desc_key, 'stoppage'::play_event_type) AS type_desc_key,
    COALESCE(e.sort_order, 0)::integer AS sort_order,
    e.x_coord,
    e.y_coord,
    e.event_owner_team_id,
    e.shot_type,
    e.shooting_player_id,
    e.scoring_player_id,
    e.goalie_in_net_id
FROM games g
LEFT JOIN play_events e ON e.game_id = g.id
WHERE g.season = sqlc.arg(season)
  AND g.game_type = sqlc.arg(game_type)::game_type
  AND g.game_state IN ('FINAL', 'OFF')
ORDER BY g.game_date, g.id, e.period, e.sort_order, e.event_id;
