-- name: CompareSkaters :many
-- Box-score totals of the listed skaters over one season's games of one
-- type, optionally within [start_date, end_date]; rows in player_ids order.
-- Faceoffs come from the play by play (a game without it adds none), since
-- the box score keeps only a per-game percentage.
WITH window_games AS (
    SELECT gss.*, g.game_date
    FROM game_skater_stats gss
    JOIN games g ON g.id = gss.game_id
    WHERE gss.player_id = ANY(sqlc.arg(player_ids)::bigint[])
      AND g.season = sqlc.arg(season)
      AND g.game_type = sqlc.arg(game_type)::public.game_type
      AND (sqlc.narg(start_date)::date IS NULL OR g.game_date >= sqlc.narg(start_date)::date)
      AND (sqlc.narg(end_date)::date IS NULL OR g.game_date <= sqlc.narg(end_date)::date)
),
faceoffs AS (
    SELECT f.player_id, sum(f.won)::bigint AS won, sum(f.lost)::bigint AS lost
    FROM (
        SELECT pe.winning_player_id AS player_id, 1 AS won, 0 AS lost
        FROM play_events pe
        JOIN window_games w ON w.game_id = pe.game_id AND w.player_id = pe.winning_player_id
        WHERE pe.type_desc_key = 'faceoff'
        UNION ALL
        SELECT pe.losing_player_id, 0, 1
        FROM play_events pe
        JOIN window_games w ON w.game_id = pe.game_id AND w.player_id = pe.losing_player_id
        WHERE pe.type_desc_key = 'faceoff'
    ) f
    GROUP BY f.player_id
)
SELECT w.player_id,
       p.first_name,
       p.last_name,
       p.position,
       (array_agg(w.team_id ORDER BY w.game_date DESC, w.game_id DESC))[1]::bigint AS last_team_id,
       min(w.game_date)::date AS first_game_date,
       max(w.game_date)::date AS last_game_date,
       count(*) AS gp,
       sum(w.goals) AS goals,
       sum(w.assists) AS assists,
       sum(w.points) AS points,
       sum(w.plus_minus) AS plus_minus,
       sum(w.penalty_minutes) AS pim,
       sum(w.shots_on_goal) AS sog,
       sum(w.power_play_goals) AS ppg,
       sum(w.power_play_points) AS ppp,
       sum(w.game_winning_goals) AS gwg,
       sum(w.hits) AS hits,
       sum(w.blocked_shots) AS blocks,
       sum(w.giveaways) AS giveaways,
       sum(w.takeaways) AS takeaways,
       round(sum(w.toi_seconds)::numeric / count(*) / 60, 1) AS avg_toi_min,
       coalesce(max(f.won), 0)::bigint AS faceoff_wins,
       coalesce(max(f.lost), 0)::bigint AS faceoff_losses,
       (CASE WHEN coalesce(max(f.won), 0) + coalesce(max(f.lost), 0) > 0
             THEN round(max(f.won)::numeric / (coalesce(max(f.won), 0) + coalesce(max(f.lost), 0)), 3)
        END)::numeric AS faceoff_pct
FROM window_games w
JOIN players p ON p.id = w.player_id
LEFT JOIN faceoffs f ON f.player_id = w.player_id
GROUP BY w.player_id, p.first_name, p.last_name, p.position
ORDER BY array_position(sqlc.arg(player_ids)::bigint[], w.player_id);

-- name: ListPlayerNHLSkaterSeasons :many
-- NHL seasons of the listed skaters, one row per club stint (club_skater_stats
-- holds only that stint's stats), in player_ids order, then by season and
-- the stint's first box-score game (NULL before box scores: by club ID).
SELECT c.player_id,
       p.first_name,
       p.last_name,
       c.season,
       c.team_id,
       coalesce(st.abbrev, '')::text AS team_abbrev,
       first_game.game_date AS first_game_date,
       c.games_played AS gp,
       c.goals,
       c.assists,
       c.points,
       c.plus_minus,
       c.penalty_minutes AS pim,
       c.power_play_goals AS ppg,
       c.shorthanded_goals AS shg,
       c.game_winning_goals AS gwg,
       c.overtime_goals AS otg,
       c.shots AS sog,
       round(c.shooting_pctg::numeric, 3) AS shooting_pct,
       round(c.avg_toi_per_game::numeric / 60, 1) AS avg_toi_min,
       round(c.faceoff_win_pctg::numeric, 3) AS faceoff_pct
FROM club_skater_stats c
JOIN players p ON p.id = c.player_id
LEFT JOIN season_teams st ON st.season = c.season AND st.team_id = c.team_id
LEFT JOIN LATERAL (
    SELECT min(g.game_date)::date AS game_date
    FROM game_skater_stats gss
    JOIN games g ON g.id = gss.game_id
    WHERE gss.player_id = c.player_id AND gss.team_id = c.team_id
      AND g.season = c.season AND g.game_type = c.game_type
) first_game ON TRUE
WHERE c.player_id = ANY(sqlc.arg(player_ids)::bigint[])
  AND c.game_type = sqlc.arg(game_type)::public.game_type
  AND c.season BETWEEN sqlc.arg(from_season) AND sqlc.arg(to_season)
ORDER BY array_position(sqlc.arg(player_ids)::bigint[], c.player_id), c.season,
         first_game.game_date NULLS LAST, c.team_id;

-- name: ListPlayerNHLGoalieSeasons :many
-- ListPlayerNHLSkaterSeasons for goalies (club_goalie_stats).
SELECT c.player_id,
       p.first_name,
       p.last_name,
       c.season,
       c.team_id,
       coalesce(st.abbrev, '')::text AS team_abbrev,
       first_game.game_date AS first_game_date,
       c.games_played AS gp,
       c.games_started AS gs,
       c.wins,
       c.losses,
       c.overtime_losses AS otl,
       c.shutouts,
       c.shots_against,
       c.saves,
       c.goals_against,
       round(c.save_percentage::numeric, 3) AS sv_pct,
       round(c.goals_against_average::numeric, 2) AS gaa,
       round(c.toi_seconds::numeric / 60, 1) AS toi_min
FROM club_goalie_stats c
JOIN players p ON p.id = c.player_id
LEFT JOIN season_teams st ON st.season = c.season AND st.team_id = c.team_id
LEFT JOIN LATERAL (
    SELECT min(g.game_date)::date AS game_date
    FROM game_goalie_stats ggs
    JOIN games g ON g.id = ggs.game_id
    WHERE ggs.player_id = c.player_id AND ggs.team_id = c.team_id
      AND g.season = c.season AND g.game_type = c.game_type
) first_game ON TRUE
WHERE c.player_id = ANY(sqlc.arg(player_ids)::bigint[])
  AND c.game_type = sqlc.arg(game_type)::public.game_type
  AND c.season BETWEEN sqlc.arg(from_season) AND sqlc.arg(to_season)
ORDER BY array_position(sqlc.arg(player_ids)::bigint[], c.player_id), c.season,
         first_game.game_date NULLS LAST, c.team_id;

-- name: ListTeamRecentResults :many
-- A club's completed regular-season and playoff games of one season, most
-- recent first; game_type NULL keeps both. OTL is a regular-season loss
-- decided in overtime or a shootout; a playoff loss is always L.
SELECT g.id AS game_id,
       g.game_date,
       g.game_type,
       (CASE WHEN g.home_team_id = sqlc.arg(team_id)::bigint THEN 'home' ELSE 'away' END)::text AS venue,
       (CASE WHEN g.home_team_id = sqlc.arg(team_id)::bigint THEN g.away_team_id ELSE g.home_team_id END)::bigint AS opponent_id,
       coalesce(opp.abbrev, '')::text AS opponent_abbrev,
       (CASE WHEN g.home_team_id = sqlc.arg(team_id)::bigint THEN g.home_team_score ELSE g.away_team_score END)::integer AS goals_for,
       (CASE WHEN g.home_team_id = sqlc.arg(team_id)::bigint THEN g.away_team_score ELSE g.home_team_score END)::integer AS goals_against,
       (CASE
            WHEN (g.home_team_id = sqlc.arg(team_id)::bigint) = (g.home_team_score > g.away_team_score) THEN 'W'
            WHEN g.game_type = 'regular_season' AND g.period_type <> 'REG' THEN 'OTL'
            ELSE 'L'
        END)::text AS result,
       g.period_type AS decided_in
FROM games g
LEFT JOIN season_teams opp
       ON opp.season = g.season
      AND opp.team_id = (CASE WHEN g.home_team_id = sqlc.arg(team_id)::bigint THEN g.away_team_id ELSE g.home_team_id END)
WHERE (g.home_team_id = sqlc.arg(team_id)::bigint OR g.away_team_id = sqlc.arg(team_id)::bigint)
  AND g.season = sqlc.arg(season)
  AND g.game_state IN ('OFF', 'FINAL')
  AND g.game_type IN ('regular_season', 'playoffs')
  AND (sqlc.narg(game_type)::public.game_type IS NULL OR g.game_type = sqlc.narg(game_type)::public.game_type)
ORDER BY g.game_date DESC, g.start_time_utc DESC NULLS LAST, g.id DESC
LIMIT sqlc.arg(result_limit);
