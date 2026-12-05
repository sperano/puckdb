package playerfeature

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// readSnapshot reads every input query in one snapshot of the database, so
// a concurrent import cannot give games and rows from two moments.
var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// Load reads the input of one season's features up to cutoff (a date), and
// the season's input revision in the same database snapshot.
func (s *PGStore) Load(ctx context.Context, season int, cutoff time.Time) (Input, error) {
	in := Input{Season: season, Cutoff: dateOnly(cutoff)}
	err := pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		var err error
		if in.Games, err = loadGames(ctx, q, season, in.Cutoff); err != nil {
			return err
		}
		if in.Skaters, err = loadSkaters(ctx, q, season, in.Cutoff); err != nil {
			return err
		}
		if in.Goalies, err = loadGoalies(ctx, q, season, in.Cutoff); err != nil {
			return err
		}
		in.Revision, _, err = ReadInputRevision(ctx, q, season)
		return err
	})
	if err != nil {
		return Input{}, fmt.Errorf("load player feature input of season %d: %w", season, err)
	}
	return in, nil
}

func loadGames(ctx context.Context, q *sqlcdb.Queries, season int, cutoff time.Time) ([]Game, error) {
	rows, err := q.ListPlayerFeatureGames(ctx, sqlcdb.ListPlayerFeatureGamesParams{
		Season: int32(season), Cutoff: pgDate(cutoff),
	})
	if err != nil {
		return nil, fmt.Errorf("list games: %w", err)
	}
	games := make([]Game, len(rows))
	for i, r := range rows {
		games[i] = Game{
			ID: r.ID, Date: r.GameDate.Time, State: gameState(r.GameState, r.GameScheduleState),
			HomeTeamID: r.HomeTeamID, AwayTeamID: r.AwayTeamID,
		}
	}
	return games, nil
}

// gameState maps the NHL states: OFF and FINAL are final, a postponed or
// cancelled game is called off, anything else is not over yet.
func gameState(state sqlcdb.GameState, schedule sqlcdb.GameScheduleState) GameState {
	switch {
	case state == sqlcdb.GameStateOFF || state == sqlcdb.GameStateFINAL:
		return GameFinal
	case state == sqlcdb.GameStatePPD || schedule == sqlcdb.GameScheduleStatePPD ||
		schedule == sqlcdb.GameScheduleStateCNCL:
		return GameCalledOff
	default:
		return GameUnfinished
	}
}

func loadSkaters(ctx context.Context, q *sqlcdb.Queries, season int, cutoff time.Time) ([]SkaterGame, error) {
	rows, err := q.ListPlayerFeatureSkaterRows(ctx, sqlcdb.ListPlayerFeatureSkaterRowsParams{
		Season: int32(season), Cutoff: pgDate(cutoff),
	})
	if err != nil {
		return nil, fmt.Errorf("list skater rows: %w", err)
	}
	skaters := make([]SkaterGame, len(rows))
	for i, r := range rows {
		skaters[i] = SkaterGame{
			GameID: r.GameID, PlayerID: r.PlayerID, TeamID: r.TeamID, TOISeconds: int(r.TOISeconds),
			Goals: int(r.Goals), Assists: int(r.Assists), Points: int(r.Points),
			PlusMinus: int(r.PlusMinus), ShotsOnGoal: int(r.ShotsOnGoal),
			PowerPlayGoals: int(r.PowerPlayGoals), PowerPlayPoints: int(r.PowerPlayPoints),
			Hits: int(r.Hits), BlockedShots: int(r.BlockedShots), PenaltyMinutes: int(r.PenaltyMinutes),
		}
	}
	return skaters, nil
}

func loadGoalies(ctx context.Context, q *sqlcdb.Queries, season int, cutoff time.Time) ([]GoalieGame, error) {
	rows, err := q.ListPlayerFeatureGoalieRows(ctx, sqlcdb.ListPlayerFeatureGoalieRowsParams{
		Season: int32(season), Cutoff: pgDate(cutoff),
	})
	if err != nil {
		return nil, fmt.Errorf("list goalie rows: %w", err)
	}
	goalies := make([]GoalieGame, len(rows))
	for i, r := range rows {
		decision := DecisionNone
		if r.Decision.Valid {
			decision = GoalieDecision(r.Decision.GoalieDecision)
		}
		goalies[i] = GoalieGame{
			GameID: r.GameID, PlayerID: r.PlayerID, TeamID: r.TeamID,
			Starter: r.Starter.Valid && r.Starter.Bool, Decision: decision,
			TOISeconds: int(r.TOISeconds), ShotsAgainst: int(r.ShotsAgainst),
			Saves: int(r.Saves), GoalsAgainst: int(r.GoalsAgainst),
		}
	}
	return goalies, nil
}

// dateOnly is t's calendar date at midnight UTC.
func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: t, Valid: !t.IsZero()}
}
