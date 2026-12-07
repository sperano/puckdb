-- name: ListForecastGames :many
-- A season's completed regular-season games, for internal/forecast: the
-- games before a cutoff are the club games a player's availability is
-- measured against, those of a holdout window its schedule.
SELECT g.id, g.game_date, g.home_team_id, g.away_team_id
FROM games g
WHERE g.season = $1
  AND g.game_type = 'regular_season'
  AND g.game_state IN ('FINAL', 'OFF')
ORDER BY g.game_date, g.id;

-- name: ListForecastSkaterGames :many
-- Every skater box-score line of a season's completed regular-season games,
-- with the faceoffs he won and lost counted from the play by play (one row
-- per game and player, so the join cannot multiply box-score rows).
WITH faceoff_totals AS (
    SELECT game_id, player_id,
           SUM(won)::bigint AS faceoffs_won,
           SUM(lost)::bigint AS faceoffs_lost
    FROM (
        SELECT pe.game_id, pe.winning_player_id AS player_id, 1 AS won, 0 AS lost
        FROM play_events pe JOIN games g ON g.id = pe.game_id
        WHERE pe.type_desc_key = 'faceoff' AND g.season = $1 AND g.game_type = 'regular_season'
        UNION ALL
        SELECT pe.game_id, pe.losing_player_id, 0, 1
        FROM play_events pe JOIN games g ON g.id = pe.game_id
        WHERE pe.type_desc_key = 'faceoff' AND g.season = $1 AND g.game_type = 'regular_season'
    ) per_faceoff
    GROUP BY game_id, player_id
)
SELECT s.player_id, s.game_id, s.team_id, g.game_date, s.position::text AS position,
       s.toi_seconds, s.goals, s.assists, s.plus_minus, s.penalty_minutes,
       s.power_play_points, s.shots_on_goal, s.hits, s.blocked_shots,
       COALESCE(fo.faceoffs_won, 0)::bigint AS faceoffs_won,
       COALESCE(fo.faceoffs_lost, 0)::bigint AS faceoffs_lost
FROM game_skater_stats s
JOIN games g ON g.id = s.game_id
LEFT JOIN faceoff_totals fo ON fo.game_id = s.game_id AND fo.player_id = s.player_id
WHERE g.season = $1
  AND g.game_type = 'regular_season'
  AND g.game_state IN ('FINAL', 'OFF')
ORDER BY g.game_date, s.game_id, s.player_id;

-- name: ListForecastGoalieGames :many
-- Every goalie box-score line of a season's completed regular-season games,
-- dressed backups (no time on ice) included.
SELECT s.player_id, s.game_id, s.team_id, g.game_date,
       COALESCE(s.starter, FALSE)::boolean AS started,
       (s.decision IS NOT NULL AND s.decision = 'W')::boolean AS won,
       s.toi_seconds, s.shots_against, s.saves, s.goals_against
FROM game_goalie_stats s
JOIN games g ON g.id = s.game_id
WHERE g.season = $1
  AND g.game_type = 'regular_season'
  AND g.game_state IN ('FINAL', 'OFF')
ORDER BY g.game_date, s.game_id, s.player_id;
