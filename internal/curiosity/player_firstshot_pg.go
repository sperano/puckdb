package curiosity

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// finalGameSQL keeps the final games g of game type $1.
const finalGameSQL = `g.game_type = $1::game_type AND g.game_state IN ('OFF', 'FINAL')`

// playerFirstShotsSQL reads, for every player whose first game of game type
// $1 falls in seasons $2-$3: the debut, his first shot (from season $4,
// FirstShotSeason) in event order, his games up to that shot's game (every
// game without one) and how many of those are verified (each team's timed
// shots equal its header shots on goal, the header has shots on goal for
// both teams, every clock MM:SS).
const playerFirstShotsSQL = `
WITH scope_players AS (
  SELECT DISTINCT s.player_id FROM game_skater_stats s JOIN games g ON g.id = s.game_id
  WHERE ` + finalGameSQL + ` AND g.season BETWEEN $2 AND $3
), debut AS (
  SELECT DISTINCT ON (s.player_id) s.player_id, g.id AS game_id, g.game_date, g.season
  FROM game_skater_stats s JOIN games g ON g.id = s.game_id
  WHERE s.player_id IN (SELECT player_id FROM scope_players) AND ` + finalGameSQL + `
  ORDER BY s.player_id, g.game_date, g.id
), cand AS (
  SELECT * FROM debut WHERE season BETWEEN $2 AND $3
), first_shot AS (
  SELECT DISTINCT ON (c.player_id) c.player_id, e.game_id, g.game_date, e.type_desc_key = 'goal' AS goal,
         e.period, e.time_in_period, e.event_owner_team_id AS team_id
  FROM play_events e
  JOIN games g ON g.id = e.game_id
  JOIN cand c ON c.player_id = COALESCE(e.scoring_player_id, e.shooting_player_id) AND c.season >= $4
  WHERE e.type_desc_key IN ` + shotKindsSQL + ` AND e.period_type <> 'SO' AND ` + finalGameSQL + `
    AND g.season >= $4
  ORDER BY c.player_id, g.game_date, g.id, e.period, e.time_in_period, e.sort_order, e.event_id
), upto AS (
  SELECT c.player_id, g.id AS game_id, g.home_team_id, g.away_team_id, g.home_team_sog, g.away_team_sog
  FROM cand c
  JOIN game_skater_stats s ON s.player_id = c.player_id
  JOIN games g ON g.id = s.game_id
  LEFT JOIN first_shot f ON f.player_id = c.player_id
  WHERE c.season >= $4 AND ` + finalGameSQL + `
    AND (f.game_id IS NULL OR (g.game_date, g.id) <= (f.game_date, f.game_id))
), verified AS (
  SELECT u.player_id, count(*) AS games,
         count(*) FILTER (WHERE u.home_team_sog > 0 AND u.away_team_sog > 0 AND v.home = u.home_team_sog
                            AND v.away = u.away_team_sog AND v.bad = 0) AS verified
  FROM upto u
  CROSS JOIN LATERAL (
    SELECT count(*) FILTER (WHERE e.event_owner_team_id = u.home_team_id) AS home,
           count(*) FILTER (WHERE e.event_owner_team_id = u.away_team_id) AS away,
           count(*) FILTER (WHERE e.time_in_period !~ ` + clockPatternSQL + `) AS bad
    FROM play_events e
    WHERE e.game_id = u.game_id AND e.type_desc_key IN ` + shotKindsSQL + ` AND e.period_type <> 'SO'
  ) v
  GROUP BY u.player_id
)
SELECT c.player_id, COALESCE(p.first_name || ' ' || p.last_name, ''), c.game_id, c.game_date, c.season,
       f.game_id IS NOT NULL, COALESCE(v.games, 0), COALESCE(v.verified, 0),
       COALESCE(f.game_id, 0), COALESCE(fg.season, 0), COALESCE(f.game_date, c.game_date), COALESCE(f.goal, false),
       COALESCE(f.period, 0), COALESCE(f.time_in_period, ''), COALESCE(f.team_id, 0),
       COALESCE(fg.home_team_id, 0), COALESCE(fg.away_team_id, 0),
       COALESCE(ht.abbrev, ''), COALESCE(at.abbrev, '')
FROM cand c
LEFT JOIN players p ON p.id = c.player_id
LEFT JOIN first_shot f ON f.player_id = c.player_id
LEFT JOIN verified v ON v.player_id = c.player_id
LEFT JOIN games fg ON fg.id = f.game_id
LEFT JOIN season_teams ht ON ht.season = fg.season AND ht.team_id = fg.home_team_id
LEFT JOIN season_teams at ON at.season = fg.season AND at.team_id = fg.away_team_id
ORDER BY c.player_id`

// PlayerFirstShots answers a first career shot query.
func (s *PGStore) PlayerFirstShots(ctx context.Context, q PlayerFirstShotQuery) (PlayerFirstShotAnswer, error) {
	q, err := q.normalize()
	if err != nil {
		return PlayerFirstShotAnswer{}, err
	}
	var debuts []debutRow
	err = s.read(ctx, "player first shots", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, playerFirstShotsSQL, string(q.GameType), q.FromSeason, q.ToSeason, FirstShotSeason)
		if err != nil {
			return err
		}
		debuts, err = pgx.CollectRows(rows, scanDebut)
		return err
	})
	if err != nil {
		return PlayerFirstShotAnswer{}, err
	}
	return findPlayerFirstShots(q, debuts), nil
}

// scanDebut scans one playerFirstShotsSQL row.
func scanDebut(r pgx.CollectableRow) (debutRow, error) {
	var d debutRow
	var home, away int64
	var homeAbbrev, awayAbbrev string
	e := &d.Shot
	err := r.Scan(&d.PlayerID, &d.Name, &d.DebutGameID, &d.DebutDate, &d.Season, &d.HasShot, &d.GamesPlayed,
		&d.VerifiedGames, &e.GameID, &e.Season, &e.Date, &e.Goal, &e.Period, &e.Clock, &e.TeamID, &home, &away,
		&homeAbbrev, &awayAbbrev)
	if err != nil {
		return d, fmt.Errorf("scan first shot: %w", err)
	}
	e.ShooterID = d.PlayerID
	if d.HasShot {
		describeShot(e, scopeGame{
			Date: e.Date, Season: e.Season,
			Home: gameSide{TeamID: home, Abbrev: homeAbbrev}, Away: gameSide{TeamID: away, Abbrev: awayAbbrev},
		})
	}
	return d, nil
}
