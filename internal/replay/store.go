package replay

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ErrGameNotFound is returned by Load for a game ID with no games row.
var ErrGameNotFound = errors.New("game not found")

// readSnapshot reads one game's rows in one snapshot, so a concurrent
// re-import cannot mix two versions of the game.
var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// PGStore reads replay inputs from PostgreSQL.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore returns a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Timeline loads one game's rows and builds its timeline.
func (s *PGStore) Timeline(ctx context.Context, gameID int64) (Timeline, error) {
	in, err := s.Load(ctx, gameID)
	if err != nil {
		return Timeline{}, err
	}
	return Build(in)
}

// Load reads one game's rows. Each list is read up to one row past its
// bound, so an oversized game fails Build with ErrTooLarge instead of
// being silently cut.
func (s *PGStore) Load(ctx context.Context, gameID int64) (Input, error) {
	var in Input
	err := pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		game, err := q.GetReplayGame(ctx, gameID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrGameNotFound
		}
		if err != nil {
			return fmt.Errorf("get game: %w", err)
		}
		in.Game = gameFromRow(game)
		return loadRows(ctx, q, gameID, &in)
	})
	if err != nil {
		return Input{}, fmt.Errorf("load replay input of game %d: %w", gameID, err)
	}
	return in, nil
}

func loadRows(ctx context.Context, q *sqlcdb.Queries, gameID int64, in *Input) error {
	events, err := q.ListReplayEvents(ctx, sqlcdb.ListReplayEventsParams{GameID: gameID, RowLimit: MaxEvents + 1})
	if err != nil {
		return fmt.Errorf("list events: %w", err)
	}
	shifts, err := q.ListReplayShifts(ctx, sqlcdb.ListReplayShiftsParams{GameID: gameID, RowLimit: MaxShifts + 1})
	if err != nil {
		return fmt.Errorf("list shifts: %w", err)
	}
	highlights, err := q.ListReplayGoalHighlights(ctx, sqlcdb.ListReplayGoalHighlightsParams{GameID: gameID, RowLimit: MaxHighlights + 1})
	if err != nil {
		return fmt.Errorf("list goal highlights: %w", err)
	}
	attempts, err := q.ListReplayShootoutAttempts(ctx, sqlcdb.ListReplayShootoutAttemptsParams{GameID: gameID, RowLimit: MaxAttempts + 1})
	if err != nil {
		return fmt.Errorf("list shootout attempts: %w", err)
	}
	in.Events = eventsFromRows(events)
	in.Shifts = shiftsFromRows(shifts)
	in.Highlights = highlightsFromRows(highlights)
	in.Shootout = attemptsFromRows(attempts)
	return nil
}

func gameFromRow(r sqlcdb.GetReplayGameRow) Game {
	g := Game{
		ID: r.ID, Season: r.Season, GameType: string(r.GameType), State: string(r.GameState),
		LastPeriod: int32(r.PeriodNumber), LastPeriodType: PeriodType(r.PeriodType),
		MaxRegulationPeriods: int32(r.MaxRegulationPeriods),
		HomeTeamID:           r.HomeTeamID, AwayTeamID: r.AwayTeamID,
		HomeScore: r.HomeTeamScore, AwayScore: r.AwayTeamScore,
	}
	g.Date = pgconv.FormatDate(r.GameDate)
	return g
}

func eventsFromRows(rows []sqlcdb.ListReplayEventsRow) []RawEvent {
	events := make([]RawEvent, len(rows))
	for i, r := range rows {
		e := RawEvent{
			EventID: r.EventID, Period: r.Period, PeriodType: PeriodType(r.PeriodType), Clock: r.TimeInPeriod,
			Situation: ptrInt4(r.SituationCode), Type: string(r.TypeDescKey), SortOrder: r.SortOrder,
			X: ptrInt4(r.XCoord), Y: ptrInt4(r.YCoord), OwnerTeamID: ptrInt8(r.EventOwnerTeamID),
			ShotType: r.ShotType.String, AwayScore: ptrInt4(r.AwayScore), HomeScore: ptrInt4(r.HomeScore),
			HighlightClipID: ptrInt8(r.HighlightClipID), HighlightURL: r.HighlightClipUrl.String,
			PenaltyTypeCode: r.PenaltyTypeCode.String, PenaltyDescKey: r.PenaltyDescKey.String,
			PenaltyMinutes: ptrInt4(r.PenaltyDuration), Reason: r.Reason.String,
		}
		if r.ZoneCode.Valid {
			e.Zone = string(r.ZoneCode.ZoneCode)
		}
		e.Players = eventPlayers(r)
		events[i] = e
	}
	return events
}

// eventPlayers lists the players an event row names, in column order.
func eventPlayers(r sqlcdb.ListReplayEventsRow) []Player {
	columns := []struct {
		role string
		id   pgtype.Int8
	}{
		{"winner", r.WinningPlayerID}, {"loser", r.LosingPlayerID},
		{"hitter", r.HittingPlayerID}, {"hittee", r.HitteePlayerID},
		{"scorer", r.ScoringPlayerID}, {"assist1", r.Assist1PlayerID}, {"assist2", r.Assist2PlayerID},
		{"shooter", r.ShootingPlayerID}, {"blocker", r.BlockingPlayerID}, {"goalie", r.GoalieInNetID},
		{"committedBy", r.CommittedByPlayerID}, {"drawnBy", r.DrawnByPlayerID},
		{"player", r.PlayerID},
	}
	players := []Player{}
	for _, c := range columns {
		if c.id.Valid {
			players = append(players, Player{PlayerID: c.id.Int64, Role: c.role})
		}
	}
	return players
}

func shiftsFromRows(rows []sqlcdb.ListReplayShiftsRow) []RawShift {
	shifts := make([]RawShift, len(rows))
	for i, r := range rows {
		shifts[i] = RawShift{
			ID: r.ID, PlayerID: r.PlayerID, TeamID: r.TeamID, Role: Role(r.Role),
			Period: r.Period, Start: r.StartTime, End: r.EndTime,
		}
	}
	return shifts
}

func highlightsFromRows(rows []sqlcdb.ListReplayGoalHighlightsRow) []RawHighlight {
	highlights := make([]RawHighlight, len(rows))
	for i, r := range rows {
		highlights[i] = RawHighlight{
			EventID: r.EventID, PlayerID: r.PlayerID, Period: int32(r.Period), Clock: r.TimeInPeriod,
			ClipID: ptrInt8(r.HighlightClipID), URL: r.HighlightClipUrl.String,
		}
	}
	return highlights
}

func attemptsFromRows(rows []sqlcdb.ListReplayShootoutAttemptsRow) []Attempt {
	attempts := make([]Attempt, len(rows))
	for i, r := range rows {
		attempts[i] = Attempt{
			Sequence: int32(r.Sequence), PlayerID: r.PlayerID, TeamID: r.TeamID, ShotType: r.ShotType,
			Goal: r.Result == sqlcdb.ShootoutResultGoal, GameWinner: r.GameWinner,
		}
	}
	return attempts
}

func ptrInt4(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	return &v.Int32
}

func ptrInt8(v pgtype.Int8) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}
