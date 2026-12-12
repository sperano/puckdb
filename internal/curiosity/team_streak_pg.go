package curiosity

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// playoffsStartedSQL reports whether season $1 has a final playoff game.
const playoffsStartedSQL = `
SELECT EXISTS (SELECT 1 FROM games
  WHERE season = $1 AND game_type = 'playoffs' AND game_state IN ('OFF', 'FINAL'))`

// TeamStreaks answers a team streak query from the scope's final games.
func (s *PGStore) TeamStreaks(ctx context.Context, q TeamStreakQuery) (TeamStreakAnswer, error) {
	q, err := q.normalize()
	if err != nil {
		return TeamStreakAnswer{}, err
	}
	var games []scopeGame
	var open map[int]bool
	err = s.read(ctx, "team streaks", func(tx pgx.Tx) error {
		if games, err = loadScopeGames(ctx, tx, q.Scope, q.TeamID); err != nil {
			return err
		}
		open, err = openSeasons(ctx, tx, q.Scope, s.today())
		return err
	})
	if err != nil {
		return TeamStreakAnswer{}, err
	}
	return findTeamStreaks(q, games, open), nil
}

// today is the store's clock in UTC.
func (s *PGStore) today() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// openSeasons returns the scope's seasons still being played: only the
// current season (July rollover), and its regular season only until a
// playoff game is final. A streak reaching such a season's last game is
// active.
func openSeasons(ctx context.Context, tx pgx.Tx, scope Scope, today time.Time) (map[int]bool, error) {
	current := CurrentSeason(today)
	if current < scope.FromSeason || current > scope.ToSeason {
		return map[int]bool{}, nil
	}
	open, err := seasonOpen(ctx, tx, current, scope.GameType)
	if err != nil {
		return nil, err
	}
	return map[int]bool{current: open}, nil
}

// seasonOpen reports whether the current season's game type is still being
// played (see openSeasons).
func seasonOpen(ctx context.Context, tx pgx.Tx, season int, gameType GameType) (bool, error) {
	if gameType == Playoffs {
		return true, nil
	}
	var started bool
	if err := tx.QueryRow(ctx, playoffsStartedSQL, season).Scan(&started); err != nil {
		return false, fmt.Errorf("check playoffs of %d: %w", season, err)
	}
	return !started, nil
}
