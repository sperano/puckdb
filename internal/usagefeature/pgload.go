package usagefeature

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sperano/puckdb/internal/evenstrength"
	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// readSnapshot reads every input query in one snapshot, so a concurrent
// import cannot mix two moments.
var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// PGStore reads usage inputs from PostgreSQL.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore returns a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Load reads the input of one season's usage features up to cutoff (a
// date), deriving time on ice by strength and even-strength pairs from the
// shift charts once the read transaction has ended, so the derivation holds
// neither a connection nor a snapshot.
func (s *PGStore) Load(ctx context.Context, season int, cutoff time.Time) (Input, error) {
	in := Input{Season: season, Cutoff: dateOnly(cutoff)}
	seasonID, day := int32(season), pgtype.Date{Time: in.Cutoff, Valid: true}
	var shifts []sqlcdb.ListUsageFeatureShiftsRow
	err := pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		var err error
		if in.InputRevision, _, err = playerfeature.ReadInputRevision(ctx, q, season); err != nil {
			return err
		}
		if in.Games, err = loadGames(ctx, q, seasonID, day); err != nil {
			return err
		}
		if in.Skaters, err = loadSkaters(ctx, q, seasonID, day); err != nil {
			return err
		}
		if in.Goalies, err = loadGoalies(ctx, q, seasonID, day); err != nil {
			return err
		}
		if in.ShotAttempts, err = loadShotAttempts(ctx, q, seasonID, day); err != nil {
			return err
		}
		shifts, err = q.ListUsageFeatureShifts(ctx, sqlcdb.ListUsageFeatureShiftsParams{Season: seasonID, Cutoff: day})
		if err != nil {
			return fmt.Errorf("list shifts: %w", err)
		}
		return nil
	})
	if err != nil {
		return Input{}, fmt.Errorf("load usage feature input of season %d: %w", season, err)
	}
	addShiftCharts(&in, shifts)
	return in, nil
}

func loadGames(ctx context.Context, q *sqlcdb.Queries, season int32, cutoff pgtype.Date) ([]Game, error) {
	rows, err := q.ListUsageFeatureGames(ctx, sqlcdb.ListUsageFeatureGamesParams{Season: season, Cutoff: cutoff})
	if err != nil {
		return nil, fmt.Errorf("list games: %w", err)
	}
	games := make([]Game, len(rows))
	for i, r := range rows {
		games[i] = Game{
			Game: playerfeature.Game{
				ID: r.ID, Date: r.GameDate.Time, State: gameState(r.GameState, r.GameScheduleState),
				HomeTeamID: r.HomeTeamID, AwayTeamID: r.AwayTeamID,
			},
			ShiftChart: r.HasShifts,
			PlayByPlay: r.HasPlayByPlay,
			Logs:       logCoverage(r.PeriodType, int(r.GameWinningGoals), int(r.PowerPlayGoals), int(r.PowerPlayPoints)),
		}
	}
	return games, nil
}

// gameState maps the NHL states as playerfeature does.
func gameState(state sqlcdb.GameState, schedule sqlcdb.GameScheduleState) playerfeature.GameState {
	switch {
	case state == sqlcdb.GameStateOFF || state == sqlcdb.GameStateFINAL:
		return playerfeature.GameFinal
	case state == sqlcdb.GameStatePPD || schedule == sqlcdb.GameScheduleStatePPD ||
		schedule == sqlcdb.GameScheduleStateCNCL:
		return playerfeature.GameCalledOff
	default:
		return playerfeature.GameUnfinished
	}
}

// logCoverage tells from a final game's box-score totals whether its player
// game logs were imported: every game decided before the shootout has one
// game-winning goal, and every power-play goal is a power-play point.
func logCoverage(lastPeriod sqlcdb.PeriodType, gameWinningGoals, powerPlayGoals, powerPlayPoints int) LogCoverage {
	switch {
	case powerPlayPoints < powerPlayGoals:
		return LogsMissing
	case gameWinningGoals > 0:
		return LogsImported
	case lastPeriod == sqlcdb.PeriodTypeSO:
		return LogsUnverifiable
	default:
		return LogsMissing
	}
}

func loadSkaters(ctx context.Context, q *sqlcdb.Queries, season int32, cutoff pgtype.Date) ([]SkaterGame, error) {
	rows, err := q.ListPlayerFeatureSkaterRows(ctx, sqlcdb.ListPlayerFeatureSkaterRowsParams{Season: season, Cutoff: cutoff})
	if err != nil {
		return nil, fmt.Errorf("list skater rows: %w", err)
	}
	skaters := make([]SkaterGame, len(rows))
	for i, r := range rows {
		skaters[i] = SkaterGame{
			GameID: r.GameID, PlayerID: r.PlayerID, TeamID: r.TeamID, TOISeconds: int(r.TOISeconds),
			ShotsOnGoal: int(r.ShotsOnGoal), PowerPlayPoints: int(r.PowerPlayPoints),
		}
	}
	return skaters, nil
}

func loadGoalies(ctx context.Context, q *sqlcdb.Queries, season int32, cutoff pgtype.Date) ([]GoalieGame, error) {
	rows, err := q.ListPlayerFeatureGoalieRows(ctx, sqlcdb.ListPlayerFeatureGoalieRowsParams{Season: season, Cutoff: cutoff})
	if err != nil {
		return nil, fmt.Errorf("list goalie rows: %w", err)
	}
	goalies := make([]GoalieGame, len(rows))
	for i, r := range rows {
		goalies[i] = GoalieGame{
			GameID: r.GameID, PlayerID: r.PlayerID, TeamID: r.TeamID,
			TOISeconds: int(r.TOISeconds), ShotsAgainst: int(r.ShotsAgainst),
		}
		if r.Starter.Valid {
			starter := r.Starter.Bool
			goalies[i].Starter = &starter
		}
	}
	return goalies, nil
}

func loadShotAttempts(ctx context.Context, q *sqlcdb.Queries, season int32, cutoff pgtype.Date) ([]ShotAttempts, error) {
	rows, err := q.ListUsageFeatureShotAttempts(ctx, sqlcdb.ListUsageFeatureShotAttemptsParams{Season: season, Cutoff: cutoff})
	if err != nil {
		return nil, fmt.Errorf("list shot attempts: %w", err)
	}
	attempts := make([]ShotAttempts, len(rows))
	for i, r := range rows {
		attempts[i] = ShotAttempts{GameID: r.GameID, PlayerID: r.PlayerID, Attempts: int(r.Attempts)}
	}
	return attempts, nil
}

// addShiftCharts splits the shifts, ordered by game, into one chart per
// game and derives each game's time on ice by strength and even-strength
// pairs.
func addShiftCharts(in *Input, rows []sqlcdb.ListUsageFeatureShiftsRow) {
	for start := 0; start < len(rows); {
		end := start
		for end < len(rows) && rows[end].GameID == rows[start].GameID {
			end++
		}
		addShiftChart(in, rows[start].GameID, toShifts(rows[start:end]))
		start = end
	}
}

func toShifts(rows []sqlcdb.ListUsageFeatureShiftsRow) []evenstrength.Shift {
	shifts := make([]evenstrength.Shift, len(rows))
	for i, r := range rows {
		shifts[i] = evenstrength.Shift{
			PlayerID: r.PlayerID, TeamID: r.TeamID, Period: r.Period,
			Start: r.StartTime, End: r.EndTime, IsSkater: r.IsSkater,
		}
	}
	return shifts
}

// addShiftChart appends one game's derived rows to in.
func addShiftChart(in *Input, gameID int64, shifts []evenstrength.Shift) {
	strength := evenstrength.DeriveStrength(shifts)
	for _, s := range strength.Skaters {
		in.SkaterStrength = append(in.SkaterStrength, SkaterStrength{
			GameID: gameID, PlayerID: s.PlayerID, TeamID: s.TeamID, StrengthTOI: strengthTOI(s.StrengthTOI),
		})
	}
	for _, c := range strength.Clubs {
		in.ClubStrength = append(in.ClubStrength, ClubStrength{
			GameID: gameID, TeamID: c.TeamID, StrengthTOI: strengthTOI(c.StrengthTOI),
		})
	}
	for _, p := range evenstrength.Derive(shifts, nil).Pairs {
		in.Pairs = append(in.Pairs, Pair{
			GameID: gameID, PlayerID: p.PlayerID, TeammateID: p.TeammateID, SharedSeconds: int(p.SharedSeconds),
		})
	}
}

func strengthTOI(t evenstrength.StrengthTOI) StrengthTOI {
	return StrengthTOI{Even: int(t.Even), PowerPlay: int(t.PowerPlay), ShortHanded: int(t.ShortHanded)}
}
