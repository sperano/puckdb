package curiosity

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// comebackGoalsSQL lists the timed goal events of the scope's games.
const comebackGoalsSQL = `
SELECT e.game_id, e.period, e.time_in_period, e.sort_order, e.event_id, COALESCE(e.event_owner_team_id, 0)
FROM play_events e JOIN games g ON g.id = e.game_id
WHERE e.type_desc_key = 'goal' AND e.period_type <> 'SO' AND ` + scopeFilterSQL

// playByPlayGamesSQL lists the scope's games with at least one play-by-play
// event.
const playByPlayGamesSQL = `
SELECT g.id FROM games g
WHERE ` + scopeFilterSQL + ` AND EXISTS (SELECT 1 FROM play_events e WHERE e.game_id = g.id)`

// Comebacks answers a comeback query: every final game of the scope whose
// goal events add up to its score is measured for both teams.
func (s *PGStore) Comebacks(ctx context.Context, q ComebackQuery) (ComebackAnswer, error) {
	q, err := q.normalize()
	if err != nil {
		return ComebackAnswer{}, err
	}
	var games []comebackGame
	err = s.read(ctx, "comebacks", func(tx pgx.Tx) error {
		games, err = loadComebackGames(ctx, tx, q.Scope, q.TeamID)
		return err
	})
	if err != nil {
		return ComebackAnswer{}, err
	}
	return findComebacks(q, games), nil
}

// loadComebackGames reads the scope's games with their goals.
func loadComebackGames(ctx context.Context, tx pgx.Tx, scope Scope, teamID int64) ([]comebackGame, error) {
	scoped, err := loadScopeGames(ctx, tx, scope, teamID)
	if err != nil {
		return nil, err
	}
	args := []any{string(scope.GameType), scope.FromSeason, scope.ToSeason, teamID}
	withPBP, err := gameIDSet(ctx, tx, playByPlayGamesSQL, args)
	if err != nil {
		return nil, err
	}
	goals, err := loadGoals(ctx, tx, args)
	if err != nil {
		return nil, err
	}
	games := make([]comebackGame, len(scoped))
	for i, g := range scoped {
		games[i] = comebackGame{
			ID: g.ID, Season: g.Season, Date: g.Date, Decision: g.Decision,
			Home:          comebackSide{TeamID: g.Home.TeamID, Abbrev: g.Home.Abbrev, Score: g.Home.Score},
			Away:          comebackSide{TeamID: g.Away.TeamID, Abbrev: g.Away.Abbrev, Score: g.Away.Score},
			HasPlayByPlay: withPBP[g.ID], Goals: goals[g.ID],
		}
	}
	return games, nil
}

// gameIDSet runs a query returning game IDs.
func gameIDSet(ctx context.Context, tx pgx.Tx, sql string, args []any) (map[int64]bool, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("list play-by-play games: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list play-by-play games: %w", err)
	}
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

// loadGoals reads the scope's timed goal events by game.
func loadGoals(ctx context.Context, tx pgx.Tx, args []any) (map[int64][]goalEvent, error) {
	rows, err := tx.Query(ctx, comebackGoalsSQL, args...)
	if err != nil {
		return nil, fmt.Errorf("list goals: %w", err)
	}
	defer rows.Close()
	goals := map[int64][]goalEvent{}
	for rows.Next() {
		var gameID int64
		var e goalEvent
		if err := rows.Scan(&gameID, &e.Period, &e.Clock, &e.SortOrder, &e.EventID, &e.TeamID); err != nil {
			return nil, fmt.Errorf("scan goal: %w", err)
		}
		goals[gameID] = append(goals[gameID], e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list goals: %w", err)
	}
	return goals, nil
}
