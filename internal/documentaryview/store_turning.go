package documentaryview

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

var inactiveSlots = []string{draft.SlotInjuredReserve, draft.SlotInjuredPlus, draft.SlotNotActive}

func (s *PGStore) loadTurningPoints(ctx context.Context, league sqlcdb.YahooLeague) (documentary.TurningPoints, error) {
	if format, known := draft.ScoringFormatOf(league.ScoringType); !known || format != draft.FormatCategories {
		return documentary.TurningPoints{}, fmt.Errorf("%w: scoring type %q", ErrUnsupportedRules, league.ScoringType)
	}
	rows, err := s.q.GetYahooLeagueStatCategories(ctx, league.ID)
	if err != nil {
		return documentary.TurningPoints{}, fmt.Errorf("load documentary categories: %w", err)
	}
	categories, err := turningPointRules(league.ScoringType, rows)
	if err != nil {
		return documentary.TurningPoints{}, err
	}
	standings, production, moves, err := s.loadTurningRows(ctx, league)
	if err != nil {
		return documentary.TurningPoints{}, err
	}
	convertedMoves := turningMoves(moves, league.StartDate.Time, league.EndDate.Time)
	return documentary.Analyze(documentary.TurningPointInput{Through: league.EndDate.Time, Categories: categories,
		Standings: turningStandings(standings, league.StartDate.Time, league.EndDate.Time), Moves: convertedMoves,
		Production: turningProduction(league.ID, production, convertedMoves)})
}

func turningPointRules(scoringType string, rows []sqlcdb.YahooLeagueStatCategory) ([]documentary.Category, error) {
	if format, known := draft.ScoringFormatOf(scoringType); !known || format != draft.FormatCategories {
		return nil, fmt.Errorf("%w: scoring type %q", ErrUnsupportedRules, scoringType)
	}
	categories, unsupported := turningCategories(rows)
	if len(unsupported) > 0 {
		return nil, fmt.Errorf("%w: categories %v", ErrUnsupportedRules, unsupported)
	}
	if len(categories) == 0 {
		return nil, fmt.Errorf("%w: no supported scoring categories", ErrUnsupportedRules)
	}
	return categories, nil
}

func (s *PGStore) loadTurningRows(ctx context.Context, league sqlcdb.YahooLeague) (
	[]sqlcdb.YahooTeamSummary, []sqlcdb.ListYahooLeagueRosterDailyProductionRow,
	[]sqlcdb.ListYahooSeasonTransactionPlayersRow, error,
) {
	standings, err := s.q.GetYahooTeamSummariesByLeague(ctx, league.ID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load turning-point standings: %w", err)
	}
	production, err := s.q.ListYahooLeagueRosterDailyProduction(ctx, sqlcdb.ListYahooLeagueRosterDailyProductionParams{
		LeagueID: league.ID, FromDate: dateValue(league.StartDate.Time), ToDate: dateValue(league.EndDate.Time),
		MinimumShutoutToiSeconds: projection.DefaultGoalieShutoutMinTOI,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load turning-point production: %w", err)
	}
	moves, err := s.q.ListYahooSeasonTransactionPlayers(ctx, league.ID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load turning-point moves: %w", err)
	}
	return standings, production, moves, nil
}

func turningStandings(rows []sqlcdb.YahooTeamSummary, start, end time.Time) []documentary.Standing {
	result := make([]documentary.Standing, 0, len(rows))
	for _, row := range rows {
		if !row.StandingsCapturedAt.Valid || !row.StandingsRank.Valid || !row.Date.Valid ||
			row.Date.Time.Before(start) || row.Date.Time.After(end) {
			continue
		}
		result = append(result, documentary.Standing{Date: row.Date.Time, TeamID: row.TeamID, Rank: row.StandingsRank.Int32,
			SourceKey: fmt.Sprintf("league:%d/team:%d/date:%s", row.LeagueID, row.TeamID, row.Date.Time.Format(time.DateOnly))})
	}
	return result
}

func turningMoves(rows []sqlcdb.ListYahooSeasonTransactionPlayersRow, start, end time.Time) []documentary.Move {
	result := make([]documentary.Move, 0, len(rows))
	for _, row := range rows {
		if !row.Timestamp.Valid || !row.DestinationTeamID.Valid {
			continue
		}
		at := time.Unix(row.Timestamp.Int64, 0)
		date := resource.StandingsCaptureDate(at)
		if date.Before(start) || date.After(end) {
			continue
		}
		result = append(result, documentary.Move{Key: row.TransactionKey, Type: row.TransactionType,
			At: at, Date: date, PlayerID: row.YahooPlayerID, TeamID: row.DestinationTeamID.Int32})
	}
	return result
}

func turningProduction(leagueID int32, rows []sqlcdb.ListYahooLeagueRosterDailyProductionRow,
	moves []documentary.Move,
) []documentary.DailyProduction {
	ambiguous := ambiguousMoveDays(moves)
	result := make([]documentary.DailyProduction, 0, len(rows))
	for _, row := range rows {
		if slices.Contains(inactiveSlots, row.SelectedPosition) {
			continue
		}
		key := fmt.Sprintf("%s/%d", row.Date.Time.Format(time.DateOnly), row.YahooPlayerID)
		sources := []string{rosterSource(leagueID, row.TeamID, row.YahooPlayerID, row.Date.Time)}
		for _, gameID := range row.GameIds {
			sources = append(sources, fmt.Sprintf("game:%d", gameID))
		}
		sources = append(sources, ambiguous[key]...)
		result = append(result, documentary.DailyProduction{Date: row.Date.Time, TeamID: row.TeamID,
			PlayerID: row.YahooPlayerID, Slot: row.SelectedPosition, Active: row.SelectedPosition != draft.SlotBench,
			RosterAmbiguous: len(ambiguous[key]) > 0, Components: productionComponents(row), SourceKeys: sources})
	}
	return result
}

func ambiguousMoveDays(moves []documentary.Move) map[string][]string {
	result := make(map[string][]string)
	for _, move := range moves {
		key := fmt.Sprintf("%s/%d", move.Date.Format(time.DateOnly), move.PlayerID)
		result[key] = append(result[key], move.Key)
	}
	return result
}

func dateValue(value time.Time) pgtype.Date { return pgtype.Date{Time: value, Valid: true} }
