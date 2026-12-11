package xgfeature

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

var ErrUnsupportedGameType = errors.New("xg features support regular season and playoffs only")

// PGStore builds feature datasets from the current canonical play-by-play.
type PGStore struct {
	queries *sqlcdb.Queries
}

func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{queries: sqlcdb.New(pool)}
}

// LoadSeason reads every event in final games of one season and game type.
// The query is one PostgreSQL statement, so the rows share one snapshot.
func (s *PGStore) LoadSeason(ctx context.Context, season int32, gameType string) (Dataset, error) {
	if gameType != "regular_season" && gameType != "playoffs" {
		return Dataset{}, fmt.Errorf("%w: %s", ErrUnsupportedGameType, gameType)
	}
	rows, err := s.queries.ListXGFeatureEvents(ctx, sqlcdb.ListXGFeatureEventsParams{
		Season: season, GameType: sqlcdb.GameType(gameType),
	})
	if err != nil {
		return Dataset{}, fmt.Errorf("list xg feature events for %d %s: %w", season, gameType, err)
	}
	dataset, err := Build(inputsFromRows(rows))
	if err != nil {
		return Dataset{}, fmt.Errorf("build xg feature dataset for %d %s: %w", season, gameType, err)
	}
	return dataset, nil
}

func inputsFromRows(rows []sqlcdb.ListXGFeatureEventsRow) []Input {
	inputs := make([]Input, 0)
	byGame := make(map[int64]int)
	for _, row := range rows {
		i, ok := byGame[row.GameID]
		if !ok {
			i = len(inputs)
			byGame[row.GameID] = i
			inputs = append(inputs, Input{Game: Game{
				ID: row.GameID, Season: row.Season, Date: pgconv.FormatDate(row.GameDate),
				GameType: string(row.GameType), HomeTeamID: row.HomeTeamID, AwayTeamID: row.AwayTeamID,
			}})
		}
		if row.HasEvent {
			inputs[i].Events = append(inputs[i].Events, eventFromRow(row))
		}
	}
	return inputs
}

func eventFromRow(row sqlcdb.ListXGFeatureEventsRow) RawEvent {
	return RawEvent{
		EventID: row.EventID, Period: row.Period, PeriodType: string(row.PeriodType),
		Clock: row.TimeInPeriod, SortOrder: row.SortOrder, Type: string(row.TypeDescKey),
		OwnerTeamID: pgconv.Int8Ptr(row.EventOwnerTeamID), X: pgconv.Int4Ptr(row.XCoord), Y: pgconv.Int4Ptr(row.YCoord),
		HomeTeamDefendingSide: iceSide(row.HomeTeamDefendingSide), Situation: pgconv.Int4Ptr(row.SituationCode),
		ShootingPlayerID: pgconv.Int8Ptr(row.ShootingPlayerID), ScoringPlayerID: pgconv.Int8Ptr(row.ScoringPlayerID),
		GoalieInNetID: pgconv.Int8Ptr(row.GoalieInNetID), ShotType: row.ShotType.String,
	}
}

func iceSide(side sqlcdb.NullIceSide) string {
	if !side.Valid {
		return ""
	}
	return string(side.IceSide)
}
