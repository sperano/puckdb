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

// finalRound is the playoff round of the Stanley Cup Final in the current
// format: the round digit of a playoff game ID (2023030411: round 4).
const finalRound = 4

// cupWins is the number of Final wins that ends the playoffs.
const cupWins = 4

// playoffsOverSQL reports whether a team of season $1 has won cupWins final
// games of round finalRound (the round is the eighth digit of the game ID).
var playoffsOverSQL = fmt.Sprintf(`
SELECT EXISTS (SELECT 1 FROM games
  WHERE season = $1 AND game_type = 'playoffs' AND game_state IN ('OFF', 'FINAL')
    AND substring(id::text, 8, 1) = '%d'
  GROUP BY CASE WHEN home_team_score > away_team_score THEN home_team_id ELSE away_team_id END
  HAVING count(*) >= %d)`, finalRound, cupWins)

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
// current season (July rollover), its regular season only until a playoff
// game is final and its playoffs only until a team has won the Cup. A
// streak reaching such a season's last game is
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
		var over bool
		if err := tx.QueryRow(ctx, playoffsOverSQL, season).Scan(&over); err != nil {
			return false, fmt.Errorf("check the final of %d: %w", season, err)
		}
		return !over, nil
	}
	var started bool
	if err := tx.QueryRow(ctx, playoffsStartedSQL, season).Scan(&started); err != nil {
		return false, fmt.Errorf("check playoffs of %d: %w", season, err)
	}
	return !started, nil
}
