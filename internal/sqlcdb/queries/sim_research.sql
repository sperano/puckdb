-- Point-in-time reads behind the simulation's research tools (wiki
-- puckdb/simulation.md > "Research tools"). before_date is always the
-- turn's sim date: every query reads only regular-season games with
-- game_date < before_date, so neither the results of the sim date itself
-- (turns run before that day's games) nor anything later is visible. The
-- one exception is ListSimResearchTeamUpcomingGames, which reads the
-- schedule (date, opponents) of later games and never their score.
-- Nothing here reads player_season_totals, player_awards, Edge or landing
-- data.

-- CountSimResearchPlayerNameMatches counts the players whose normalized
-- "first last" name matches pattern and who have a regular-season
-- box-score row before before_date (the players SearchSimResearchPlayers
-- ranks), so the search can refuse a name too vague to rank
-- (searchMaxNameMatches) instead of truncating it, and its count never
-- reveals a player who has not played yet.
-- name: CountSimResearchPlayerNameMatches :one
SELECT COUNT(*)::INT AS matches
FROM players p
WHERE (p.first_name_normalized || ' ' || p.last_name_normalized) LIKE sqlc.arg('pattern')::TEXT
  AND (EXISTS (
        SELECT 1 FROM game_skater_stats s JOIN games g ON g.id = s.game_id
        WHERE s.player_id = p.id AND g.game_type = 'regular_season'
          AND g.game_date < sqlc.arg('before_date')::DATE)
    OR EXISTS (
        SELECT 1 FROM game_goalie_stats gs JOIN games g ON g.id = gs.game_id
        WHERE gs.player_id = p.id AND g.game_type = 'regular_season'
          AND g.game_date < sqlc.arg('before_date')::DATE));

-- SearchSimResearchPlayers returns the players whose normalized "first
-- last" name matches pattern (a LIKE pattern the caller escapes) and who
-- have a regular-season box-score row before before_date, in any season,
-- with the team and date of their latest such row: a player who has not
-- played yet is not found. Every name match is ranked, most recently
-- active first; the caller bounds the matches first
-- (CountSimResearchPlayerNameMatches).
-- name: SearchSimResearchPlayers :many
SELECT p.id AS player_id, p.first_name, p.last_name, p.position,
       lr.team_id, lr.game_date AS last_game_date
FROM players p
JOIN LATERAL (
    SELECT r.team_id, g.game_date
    FROM (
        SELECT s.game_id, s.team_id FROM game_skater_stats s WHERE s.player_id = p.id
        UNION ALL
        SELECT gs.game_id, gs.team_id FROM game_goalie_stats gs WHERE gs.player_id = p.id
    ) r
    JOIN games g ON g.id = r.game_id
    WHERE g.game_type = 'regular_season'
      AND g.game_date < sqlc.arg('before_date')::DATE
    ORDER BY g.game_date DESC, g.id DESC
    LIMIT 1
) lr ON TRUE
WHERE (p.first_name_normalized || ' ' || p.last_name_normalized) LIKE sqlc.arg('pattern')::TEXT
ORDER BY lr.game_date DESC, p.last_name, p.first_name, p.id
LIMIT sqlc.arg('max_rows')::INT;

-- ListSimResearchSkaterGameLog returns a skater's regular-season games of
-- one season before before_date, newest first.
-- name: ListSimResearchSkaterGameLog :many
SELECT g.id AS game_id, g.game_date, s.team_id, s.is_home,
       (CASE WHEN s.is_home THEN g.away_team_id ELSE g.home_team_id END)::BIGINT AS opponent_id,
       s.goals, s.assists, s.plus_minus, s.penalty_minutes, s.power_play_points,
       s.shots_on_goal, s.toi_seconds
FROM game_skater_stats s
JOIN games g ON g.id = s.game_id
WHERE s.player_id = sqlc.arg('player_id')
  AND g.season = sqlc.arg('season')
  AND g.game_type = 'regular_season'
  AND g.game_date < sqlc.arg('before_date')::DATE
ORDER BY g.game_date DESC, g.id DESC
LIMIT sqlc.arg('max_rows')::INT;

-- ListSimResearchGoalieGameLog is ListSimResearchSkaterGameLog for a goalie.
-- name: ListSimResearchGoalieGameLog :many
SELECT g.id AS game_id, g.game_date, s.team_id, s.is_home,
       (CASE WHEN s.is_home THEN g.away_team_id ELSE g.home_team_id END)::BIGINT AS opponent_id,
       s.decision, s.shots_against, s.saves, s.goals_against, s.toi_seconds
FROM game_goalie_stats s
JOIN games g ON g.id = s.game_id
WHERE s.player_id = sqlc.arg('player_id')
  AND g.season = sqlc.arg('season')
  AND g.game_type = 'regular_season'
  AND g.game_date < sqlc.arg('before_date')::DATE
ORDER BY g.game_date DESC, g.id DESC
LIMIT sqlc.arg('max_rows')::INT;

-- ListSimResearchSkaterTotals sums each listed skater's regular-season
-- games of one season before before_date, and separately those on or
-- after recent_from (the recent window). A skater without such a game
-- has no row.
-- name: ListSimResearchSkaterTotals :many
SELECT
    s.player_id,
    COUNT(*)::INT AS games,
    COALESCE(SUM(s.goals), 0)::INT AS goals,
    COALESCE(SUM(s.assists), 0)::INT AS assists,
    COALESCE(SUM(s.plus_minus), 0)::INT AS plus_minus,
    COALESCE(SUM(s.penalty_minutes), 0)::INT AS pim,
    COALESCE(SUM(s.power_play_points), 0)::INT AS ppp,
    COALESCE(SUM(s.shots_on_goal), 0)::INT AS sog,
    COALESCE(SUM(s.toi_seconds), 0)::BIGINT AS toi_seconds,
    COUNT(*) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE)::INT AS recent_games,
    COALESCE(SUM(s.goals) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_goals,
    COALESCE(SUM(s.assists) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_assists,
    COALESCE(SUM(s.plus_minus) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_plus_minus,
    COALESCE(SUM(s.penalty_minutes) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_pim,
    COALESCE(SUM(s.power_play_points) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_ppp,
    COALESCE(SUM(s.shots_on_goal) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_sog,
    COALESCE(SUM(s.toi_seconds) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::BIGINT AS recent_toi_seconds
FROM game_skater_stats s
JOIN games g ON g.id = s.game_id
WHERE s.player_id = ANY(sqlc.arg('player_ids')::BIGINT[])
  AND g.season = sqlc.arg('season')
  AND g.game_type = 'regular_season'
  AND g.game_date < sqlc.arg('before_date')::DATE
GROUP BY s.player_id
ORDER BY s.player_id;

-- ListSimResearchGoalieTotals is ListSimResearchSkaterTotals for goalies.
-- name: ListSimResearchGoalieTotals :many
SELECT
    s.player_id,
    COUNT(*)::INT AS games,
    COUNT(*) FILTER (WHERE s.decision = 'W')::INT AS wins,
    COUNT(*) FILTER (WHERE s.decision = 'L')::INT AS losses,
    COUNT(*) FILTER (WHERE s.decision = 'OTL')::INT AS ot_losses,
    COALESCE(SUM(s.goals_against), 0)::INT AS goals_against,
    COALESCE(SUM(s.shots_against), 0)::INT AS shots_against,
    COALESCE(SUM(s.saves), 0)::INT AS saves,
    COALESCE(SUM(s.toi_seconds), 0)::BIGINT AS toi_seconds,
    COUNT(*) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE)::INT AS recent_games,
    COUNT(*) FILTER (WHERE s.decision = 'W' AND g.game_date >= sqlc.arg('recent_from')::DATE)::INT AS recent_wins,
    COUNT(*) FILTER (WHERE s.decision = 'L' AND g.game_date >= sqlc.arg('recent_from')::DATE)::INT AS recent_losses,
    COUNT(*) FILTER (WHERE s.decision = 'OTL' AND g.game_date >= sqlc.arg('recent_from')::DATE)::INT AS recent_ot_losses,
    COALESCE(SUM(s.goals_against) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_goals_against,
    COALESCE(SUM(s.shots_against) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_shots_against,
    COALESCE(SUM(s.saves) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::INT AS recent_saves,
    COALESCE(SUM(s.toi_seconds) FILTER (WHERE g.game_date >= sqlc.arg('recent_from')::DATE), 0)::BIGINT AS recent_toi_seconds
FROM game_goalie_stats s
JOIN games g ON g.id = s.game_id
WHERE s.player_id = ANY(sqlc.arg('player_ids')::BIGINT[])
  AND g.season = sqlc.arg('season')
  AND g.game_type = 'regular_season'
  AND g.game_date < sqlc.arg('before_date')::DATE
GROUP BY s.player_id
ORDER BY s.player_id;

-- ListSimResearchSkaterSeasons sums a skater's regular-season games per
-- season, for the seasons from min_season up to (not including) season,
-- newest first. game_date < before_date is redundant with the season bound
-- and kept as the shared horizon guard.
-- name: ListSimResearchSkaterSeasons :many
SELECT
    g.season,
    COUNT(*)::INT AS games,
    COALESCE(SUM(s.goals), 0)::INT AS goals,
    COALESCE(SUM(s.assists), 0)::INT AS assists,
    COALESCE(SUM(s.plus_minus), 0)::INT AS plus_minus,
    COALESCE(SUM(s.penalty_minutes), 0)::INT AS pim,
    COALESCE(SUM(s.power_play_points), 0)::INT AS ppp,
    COALESCE(SUM(s.shots_on_goal), 0)::INT AS sog,
    COALESCE(SUM(s.toi_seconds), 0)::BIGINT AS toi_seconds
FROM game_skater_stats s
JOIN games g ON g.id = s.game_id
WHERE s.player_id = sqlc.arg('player_id')
  AND g.season < sqlc.arg('season')
  AND g.season >= sqlc.arg('min_season')
  AND g.game_type = 'regular_season'
  AND g.game_date < sqlc.arg('before_date')::DATE
GROUP BY g.season
ORDER BY g.season DESC;

-- ListSimResearchGoalieSeasons is ListSimResearchSkaterSeasons for a goalie.
-- name: ListSimResearchGoalieSeasons :many
SELECT
    g.season,
    COUNT(*)::INT AS games,
    COUNT(*) FILTER (WHERE s.decision = 'W')::INT AS wins,
    COUNT(*) FILTER (WHERE s.decision = 'L')::INT AS losses,
    COUNT(*) FILTER (WHERE s.decision = 'OTL')::INT AS ot_losses,
    COALESCE(SUM(s.goals_against), 0)::INT AS goals_against,
    COALESCE(SUM(s.shots_against), 0)::INT AS shots_against,
    COALESCE(SUM(s.saves), 0)::INT AS saves,
    COALESCE(SUM(s.toi_seconds), 0)::BIGINT AS toi_seconds
FROM game_goalie_stats s
JOIN games g ON g.id = s.game_id
WHERE s.player_id = sqlc.arg('player_id')
  AND g.season < sqlc.arg('season')
  AND g.season >= sqlc.arg('min_season')
  AND g.game_type = 'regular_season'
  AND g.game_date < sqlc.arg('before_date')::DATE
GROUP BY g.season
ORDER BY g.season DESC;

-- ListSimResearchTeamPastGames returns a team's completed regular-season
-- games of one season before before_date, newest first, with the score
-- and how the game ended (period_type: REG, OT or SO).
-- name: ListSimResearchTeamPastGames :many
SELECT id AS game_id, game_date, home_team_id, away_team_id,
       home_team_score, away_team_score, period_type
FROM games
WHERE season = sqlc.arg('season')
  AND game_type = 'regular_season'
  AND game_state IN ('OFF', 'FINAL')
  AND game_date < sqlc.arg('before_date')::DATE
  AND (home_team_id = sqlc.arg('team_id') OR away_team_id = sqlc.arg('team_id'))
ORDER BY game_date DESC, id DESC
LIMIT sqlc.arg('max_rows')::INT;

-- ListSimResearchTeamUpcomingGames returns a team's regular-season games
-- of one season on or after before_date, soonest first: date and teams
-- only, never a score, state or result.
-- name: ListSimResearchTeamUpcomingGames :many
SELECT id AS game_id, game_date, home_team_id, away_team_id
FROM games
WHERE season = sqlc.arg('season')
  AND game_type = 'regular_season'
  AND game_date >= sqlc.arg('before_date')::DATE
  AND (home_team_id = sqlc.arg('team_id') OR away_team_id = sqlc.arg('team_id'))
ORDER BY game_date, id
LIMIT sqlc.arg('max_rows')::INT;

-- ListSimResearchStandings returns the season's latest standings snapshot
-- dated before before_date (the standings after that day's games), best
-- first. Empty before the season's first snapshot.
-- name: ListSimResearchStandings :many
SELECT st.date, st.team_id, st.team_abbrev, st.wins, st.losses, st.ot_losses, st.points,
       st.division_abbrev, st.conference_abbrev
FROM standings_snapshots st
WHERE st.season = sqlc.arg('season')::INT
  AND st.date = (
      SELECT MAX(ss.date) FROM standings_snapshots ss
      WHERE ss.season = sqlc.arg('season')::INT
        AND ss.date < sqlc.arg('before_date')::DATE
  )
ORDER BY st.points DESC, st.wins DESC, st.team_abbrev;

-- ListSimResearchTeamAbbrevs maps the season's team ids to abbreviations,
-- for the research tools' team and opponent labels.
-- name: ListSimResearchTeamAbbrevs :many
SELECT team_id, abbrev
FROM season_teams
WHERE season = sqlc.arg('season')
ORDER BY team_id;
