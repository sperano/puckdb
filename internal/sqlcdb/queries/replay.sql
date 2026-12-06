-- name: GetReplayGame :one
-- One game's header for internal/replay's timeline.
SELECT
    id,
    season,
    game_type,
    game_date,
    game_state,
    period_number,
    period_type,
    max_regulation_periods,
    home_team_id,
    away_team_id,
    home_team_score,
    away_team_score
FROM games
WHERE id = sqlc.arg(game_id);

-- name: ListReplayEvents :many
-- One game's play-by-play events for internal/replay, at most row_limit
-- rows (the caller asks for one more than it accepts, so an oversized game
-- is refused rather than cut). Clock strings are returned as stored and
-- parsed in Go; the final order is decided in Go too.
SELECT
    event_id,
    period,
    period_type,
    time_in_period,
    situation_code,
    type_desc_key,
    sort_order,
    x_coord,
    y_coord,
    zone_code,
    event_owner_team_id,
    shot_type,
    shooting_player_id,
    goalie_in_net_id,
    blocking_player_id,
    scoring_player_id,
    assist1_player_id,
    assist2_player_id,
    away_score,
    home_score,
    highlight_clip_id,
    highlight_clip_url,
    penalty_type_code,
    penalty_desc_key,
    penalty_duration,
    committed_by_player_id,
    drawn_by_player_id,
    hitting_player_id,
    hittee_player_id,
    winning_player_id,
    losing_player_id,
    player_id,
    reason
FROM play_events
WHERE game_id = sqlc.arg(game_id)
ORDER BY period, sort_order, event_id
LIMIT sqlc.arg(row_limit);

-- name: ListReplayShifts :many
-- One game's regular shifts (type 517) for internal/replay, at most
-- row_limit rows, with the player's role on the shift's club from the box
-- score: 'skater' (game_skater_stats row), 'goalie' (game_goalie_stats row
-- only) or 'unknown' (neither; kept so the timeline can report it).
SELECT
    s.id,
    s.player_id,
    s.team_id,
    s.period,
    s.start_time,
    s.end_time,
    (CASE
        WHEN stats.player_id IS NOT NULL THEN 'skater'
        WHEN goalies.player_id IS NOT NULL THEN 'goalie'
        ELSE 'unknown'
    END)::text AS role
FROM shifts s
LEFT JOIN game_skater_stats stats
  ON stats.game_id = s.game_id
 AND stats.player_id = s.player_id
 AND stats.team_id = s.team_id
LEFT JOIN game_goalie_stats goalies
  ON goalies.game_id = s.game_id
 AND goalies.player_id = s.player_id
 AND goalies.team_id = s.team_id
WHERE s.game_id = sqlc.arg(game_id)
  AND s.type_code = '517'
ORDER BY s.period, s.start_time, s.id
LIMIT sqlc.arg(row_limit);

-- name: ListReplayGoalHighlights :many
-- One game's goal highlight rows for internal/replay, at most row_limit.
SELECT
    event_id,
    player_id,
    period,
    time_in_period,
    highlight_clip_id,
    highlight_clip_url
FROM goal_highlights
WHERE game_id = sqlc.arg(game_id)
ORDER BY event_id
LIMIT sqlc.arg(row_limit);

-- name: ListReplayShootoutAttempts :many
-- One game's shootout attempts in order for internal/replay, at most
-- row_limit.
SELECT
    sequence,
    player_id,
    team_id,
    shot_type,
    result,
    game_winner
FROM shootout_attempts
WHERE game_id = sqlc.arg(game_id)
ORDER BY sequence
LIMIT sqlc.arg(row_limit);
