package curiosity

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// shotKindsSQL are the play-by-play event types counted as shots.
const shotKindsSQL = `('shot-on-goal', 'goal')`

// clockPatternSQL matches a MM:SS clock whose seconds are below 60, the
// clocks parseClock reads.
const clockPatternSQL = `'^[0-9]{2}:[0-5][0-9]$'`

// firstShotsSQL gives, per scope game and team, the shot count (every
// non-shootout shot event of the team), the count with an invalid clock, and the team's first shot in event order.
const firstShotsSQL = `
WITH shots AS (
  SELECT e.game_id, e.event_owner_team_id AS team_id, e.type_desc_key = 'goal' AS goal, e.period,
         e.time_in_period, e.sort_order, e.event_id, COALESCE(e.scoring_player_id, e.shooting_player_id, 0) AS shooter
  FROM play_events e JOIN games g ON g.id = e.game_id
  WHERE e.type_desc_key IN ` + shotKindsSQL + ` AND e.period_type <> 'SO' AND e.event_owner_team_id IS NOT NULL
    AND ` + scopeFilterSQL + `
)
SELECT DISTINCT ON (game_id, team_id) game_id, team_id, goal, period, time_in_period, sort_order, event_id, shooter,
       count(*) OVER (PARTITION BY game_id, team_id),
       count(*) FILTER (WHERE time_in_period !~ ` + clockPatternSQL + `) OVER (PARTITION BY game_id, team_id)
FROM shots
ORDER BY game_id, team_id, period, time_in_period, sort_order, event_id`

// FirstShots answers a team first-shot query over the scope's verified
// games.
func (s *PGStore) FirstShots(ctx context.Context, q FirstShotQuery) (FirstShotAnswer, error) {
	q, err := q.normalize()
	if err != nil {
		return FirstShotAnswer{}, err
	}
	var games []firstShotGame
	err = s.read(ctx, "first shots", func(tx pgx.Tx) error {
		games, err = loadFirstShotGames(ctx, tx, q.Scope, q.TeamID)
		return err
	})
	if err != nil {
		return FirstShotAnswer{}, err
	}
	return findFirstShots(q, games)
}

// loadFirstShotGames reads the scope's games with each team's shots.
func loadFirstShotGames(ctx context.Context, tx pgx.Tx, scope Scope, teamID int64) ([]firstShotGame, error) {
	scoped, err := loadScopeGames(ctx, tx, scope, teamID)
	if err != nil {
		return nil, err
	}
	games := make([]firstShotGame, len(scoped))
	byID := make(map[int64]*firstShotGame, len(scoped))
	for i, g := range scoped {
		games[i] = firstShotGame{scopeGame: g, sides: map[int64]firstShotSide{}}
		byID[g.ID] = &games[i]
	}
	rows, err := tx.Query(ctx, firstShotsSQL, string(scope.GameType), scope.FromSeason, scope.ToSeason, teamID)
	if err != nil {
		return nil, fmt.Errorf("list first shots: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var side firstShotSide
		e := &side.First
		if err := rows.Scan(&e.GameID, &e.TeamID, &e.Goal, &e.Period, &e.Clock, &e.sortOrder, &e.eventID,
			&e.ShooterID, &side.Shots, &side.BadClocks); err != nil {
			return nil, fmt.Errorf("scan first shot: %w", err)
		}
		g := byID[e.GameID]
		if g == nil {
			continue
		}
		describeShot(e, g.scopeGame)
		g.sides[e.TeamID] = side
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list first shots: %w", err)
	}
	return games, nil
}

// describeShot fills a shot's game, team and opponent.
func describeShot(e *ShotEvent, g scopeGame) {
	e.Date, e.Season = g.Date, g.Season
	own, opp := g.Home, g.Away
	if e.TeamID == g.Away.TeamID {
		own, opp = g.Away, g.Home
	}
	e.Team, e.OpponentID, e.Opponent = own.Abbrev, opp.TeamID, opp.Abbrev
}
