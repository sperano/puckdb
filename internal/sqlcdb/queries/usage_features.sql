-- Inputs of internal/usagefeature: one season's regular-season usage up to
-- a cutoff date. Box-score rows come from ListPlayerFeatureSkaterRows and
-- ListPlayerFeatureGoalieRows.

-- name: ListUsageFeatureGames :many
-- Each game with what tells its inputs apart from zeros: whether its shift
-- chart (regular shifts) and play by play were imported, and the box-score
-- totals only the player game logs fill (game-winning goals, power-play
-- points) next to the power-play goals the box score always has.
SELECT g.id, g.game_date, g.game_state, g.game_schedule_state, g.home_team_id, g.away_team_id,
       g.period_type,
       EXISTS (SELECT 1 FROM shifts s WHERE s.game_id = g.id AND s.type_code = '517')::boolean AS has_shifts,
       EXISTS (SELECT 1 FROM play_events p WHERE p.game_id = g.id)::boolean AS has_play_by_play,
       COALESCE(box.game_winning_goals, 0)::integer AS game_winning_goals,
       COALESCE(box.power_play_goals, 0)::integer AS power_play_goals,
       COALESCE(box.power_play_points, 0)::integer AS power_play_points
FROM games g
LEFT JOIN LATERAL (
    SELECT sum(s.game_winning_goals) AS game_winning_goals,
           sum(s.power_play_goals) AS power_play_goals,
           sum(s.power_play_points) AS power_play_points
    FROM game_skater_stats s
    WHERE s.game_id = g.id
) box ON true
WHERE g.season = sqlc.arg(season) AND g.game_type = 'regular_season'
  AND g.game_date <= sqlc.arg(cutoff)::date
ORDER BY g.game_date, g.id;

-- name: ListUsageFeatureShifts :many
-- The regular shifts of every game up to the cutoff, filtered like
-- ListEvenStrengthShiftsForGame (players with a box-score row on the
-- shift's club), the input of evenstrength.Derive and DeriveStrength.
SELECT
    s.game_id,
    s.player_id,
    s.team_id,
    s.period,
    s.start_time,
    s.end_time,
    (stats.player_id IS NOT NULL)::boolean AS is_skater
FROM shifts s
JOIN games g ON g.id = s.game_id
LEFT JOIN game_skater_stats stats
  ON stats.game_id = s.game_id
 AND stats.player_id = s.player_id
 AND stats.team_id = s.team_id
LEFT JOIN game_goalie_stats goalies
  ON goalies.game_id = s.game_id
 AND goalies.player_id = s.player_id
 AND goalies.team_id = s.team_id
WHERE g.season = sqlc.arg(season) AND g.game_type = 'regular_season'
  AND g.game_date <= sqlc.arg(cutoff)::date
  AND s.type_code = '517'
  AND (stats.player_id IS NOT NULL OR goalies.player_id IS NOT NULL)
ORDER BY s.game_id, s.id;

-- name: ListUsageFeatureShotAttempts :many
-- Individual shot attempts per game and shooter: shots on goal, missed and
-- blocked shots (by their shooter) and goals (by their scorer), shootout
-- attempts left out.
SELECT p.game_id,
       COALESCE(p.shooting_player_id, p.scoring_player_id)::bigint AS player_id,
       count(*)::integer AS attempts
FROM play_events p
JOIN games g ON g.id = p.game_id
WHERE g.season = sqlc.arg(season) AND g.game_type = 'regular_season'
  AND g.game_date <= sqlc.arg(cutoff)::date
  AND p.period_type <> 'SO'
  AND p.type_desc_key IN ('shot-on-goal', 'missed-shot', 'blocked-shot', 'goal')
  AND COALESCE(p.shooting_player_id, p.scoring_player_id) IS NOT NULL
GROUP BY p.game_id, COALESCE(p.shooting_player_id, p.scoring_player_id)
ORDER BY p.game_id, player_id;
