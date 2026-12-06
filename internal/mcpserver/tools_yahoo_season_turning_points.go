package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const yahooSeasonTurningPointsToolName = "get_yahoo_season_turning_points"

type yahooSeasonTurningPoints struct {
	LeagueID int32  `json:"league_id"`
	Season   int32  `json:"season"`
	From     string `json:"from"`
	documentary.TurningPoints
}

func yahooSeasonTurningPointsTool(q yahooQueries, guard leagueGuard) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool(yahooSeasonTurningPointsToolName,
			mcp.WithDescription("Calculate descriptive Yahoo season turning points as JSON from official standings captures, "+
				"transactions, exact league categories, dated rosters and final NHL game production. Standings swings are "+
				"what was known at each capture; move and bench production are labeled hindsight through the cutoff. "+
				"Ambiguous roster days are reported and excluded, and a player-day is attributed to at most one move."),
			mcp.WithNumber(leagueIDArg, mcp.Required(), mcp.Description("Yahoo league ID")),
			mcp.WithString(timelineFromArg, mcp.Description("First date, YYYY-MM-DD; defaults to the league start")),
			mcp.WithString(timelineThroughArg, mcp.Description("Cutoff date, YYYY-MM-DD; defaults to the league end")),
		),
		Handler: guard.scoped(func(ctx context.Context, req mcp.CallToolRequest, leagueID int32) (*mcp.CallToolResult, error) {
			result, errResult, err := loadYahooSeasonTurningPoints(ctx, q, req, leagueID)
			if errResult != nil {
				return errResult, nil
			}
			if errors.Is(err, errLeagueNotImported) {
				return unknownLeagueResult(leagueID), nil
			}
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return ResultJSON(result)
		}),
	}
}

func loadYahooSeasonTurningPoints(ctx context.Context, q yahooQueries, req mcp.CallToolRequest,
	leagueID int32,
) (yahooSeasonTurningPoints, *mcp.CallToolResult, error) {
	league, start, end, errResult, err := turningPointRange(ctx, q, req, leagueID)
	if errResult != nil || err != nil {
		return yahooSeasonTurningPoints{}, errResult, err
	}
	evidence, err := loadTurningPointEvidence(ctx, q, league, start, end)
	if err != nil {
		return yahooSeasonTurningPoints{}, nil, err
	}
	report, err := documentary.Analyze(evidence)
	if err != nil {
		return yahooSeasonTurningPoints{}, nil, err
	}
	return yahooSeasonTurningPoints{LeagueID: league.ID, Season: fullSeasonID(league.Season),
		From: start.Format(time.DateOnly), TurningPoints: report}, nil, nil
}

func turningPointRange(ctx context.Context, q yahooQueries, req mcp.CallToolRequest,
	leagueID int32,
) (sqlcdb.YahooLeague, time.Time, time.Time, *mcp.CallToolResult, error) {
	league, err := loadLeague(ctx, q, leagueID)
	if err != nil {
		return league, time.Time{}, time.Time{}, nil, err
	}
	from, errResult := optionalDate(req, timelineFromArg)
	if errResult != nil {
		return league, time.Time{}, time.Time{}, errResult, nil
	}
	through, errResult := optionalDate(req, timelineThroughArg)
	if errResult != nil {
		return league, time.Time{}, time.Time{}, errResult, nil
	}
	start, end, errResult := timelineRange(league, from, through)
	return league, start, end, errResult, nil
}

func loadTurningPointEvidence(ctx context.Context, q yahooQueries, league sqlcdb.YahooLeague,
	start, end time.Time,
) (documentary.TurningPointInput, error) {
	if format, known := draft.ScoringFormatOf(league.ScoringType); !known || format != draft.FormatCategories {
		return documentary.TurningPointInput{}, fmt.Errorf("league %d scoring type %q is unsupported for turning points",
			league.ID, league.ScoringType)
	}
	categories, err := q.GetYahooLeagueStatCategories(ctx, league.ID)
	if err != nil {
		return documentary.TurningPointInput{}, fmt.Errorf("load turning-point categories of league %d: %w", league.ID, err)
	}
	modeled, unsupported := documentaryCategories(categories)
	if len(unsupported) > 0 {
		return documentary.TurningPointInput{}, fmt.Errorf("league %d has unsupported turning-point categories: %v", league.ID, unsupported)
	}
	if len(modeled) == 0 {
		return documentary.TurningPointInput{}, fmt.Errorf("league %d has no supported scoring categories", league.ID)
	}
	standings, production, moves, err := loadTurningPointRows(ctx, q, league.ID, start, end)
	if err != nil {
		return documentary.TurningPointInput{}, err
	}
	convertedMoves := documentaryMoves(moves, start, end)
	return documentary.TurningPointInput{Through: end, Categories: modeled,
		Standings: documentaryStandingRows(standings, start, end), Moves: convertedMoves,
		Production: documentaryProductionRows(league.ID, production, convertedMoves)}, nil
}

func loadTurningPointRows(ctx context.Context, q yahooQueries, leagueID int32, start, end time.Time,
) ([]sqlcdb.YahooTeamSummary, []sqlcdb.ListYahooLeagueRosterDailyProductionRow,
	[]sqlcdb.ListYahooSeasonTransactionPlayersRow, error,
) {
	standings, err := q.GetYahooTeamSummariesByLeague(ctx, leagueID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load turning-point standings of league %d: %w", leagueID, err)
	}
	production, err := q.ListYahooLeagueRosterDailyProduction(ctx, sqlcdb.ListYahooLeagueRosterDailyProductionParams{
		LeagueID: leagueID, FromDate: dateValue(start), ToDate: dateValue(end),
		MinimumShutoutToiSeconds: projection.DefaultGoalieShutoutMinTOI,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load turning-point production of league %d: %w", leagueID, err)
	}
	moves, err := q.ListYahooSeasonTransactionPlayers(ctx, leagueID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load turning-point moves of league %d: %w", leagueID, err)
	}
	return standings, production, moves, nil
}

func documentaryCategories(rows []sqlcdb.YahooLeagueStatCategory) ([]documentary.Category, []string) {
	supported, unsupported := valueCategories(rows)
	result := make([]documentary.Category, 0, len(supported))
	for _, category := range supported {
		if category.direction == draft.DirectionUnknown {
			unsupported = append(unsupported, category.abbr+" (missing direction)")
			continue
		}
		item := documentary.Category{ID: category.statID, Label: category.abbr,
			Direction: string(category.direction), Component: string(category.stat)}
		if category.ratio != nil {
			item.Component = ""
			item.Numerator = string(category.ratio.numerator)
			item.Denominator = string(category.ratio.denominator)
			item.Scale = category.ratio.scale
		}
		result = append(result, item)
	}
	slices.Sort(unsupported)
	return result, unsupported
}

func documentaryStandingRows(rows []sqlcdb.YahooTeamSummary, start, end time.Time) []documentary.Standing {
	result := make([]documentary.Standing, 0, len(rows))
	for _, row := range rows {
		if !row.StandingsCapturedAt.Valid || !row.StandingsRank.Valid || !row.Date.Valid ||
			row.Date.Time.Before(start) || row.Date.Time.After(end) {
			continue
		}
		result = append(result, documentary.Standing{Date: row.Date.Time, TeamID: row.TeamID, Rank: row.StandingsRank.Int32})
		result[len(result)-1].SourceKey = fmt.Sprintf("league:%d/team:%d/date:%s", row.LeagueID, row.TeamID,
			row.Date.Time.Format(time.DateOnly))
	}
	return result
}

func documentaryMoves(rows []sqlcdb.ListYahooSeasonTransactionPlayersRow, start, end time.Time) []documentary.Move {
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

func documentaryProductionRows(leagueID int32, rows []sqlcdb.ListYahooLeagueRosterDailyProductionRow,
	moves []documentary.Move,
) []documentary.DailyProduction {
	ambiguous := ambiguousMoveDays(moves)
	result := make([]documentary.DailyProduction, 0, len(rows))
	for _, row := range rows {
		if row.SelectedPosition != draft.SlotBench && slices.Contains(inactiveRosterSlots, row.SelectedPosition) {
			continue
		}
		key := fmt.Sprintf("%s/%d", row.Date.Time.Format(time.DateOnly), row.YahooPlayerID)
		sources := documentaryProductionSources(leagueID, row)
		sources = append(sources, ambiguous[key]...)
		result = append(result, documentary.DailyProduction{Date: row.Date.Time, TeamID: row.TeamID,
			PlayerID: row.YahooPlayerID, Slot: row.SelectedPosition,
			Active: row.SelectedPosition != draft.SlotBench, RosterAmbiguous: len(ambiguous[key]) > 0,
			Components: documentaryProductionComponents(row), SourceKeys: sources})
	}
	return result
}

func ambiguousMoveDays(moves []documentary.Move) map[string][]string {
	result := make(map[string][]string)
	for _, move := range moves {
		date := move.Date.Format(time.DateOnly)
		key := fmt.Sprintf("%s/%d", date, move.PlayerID)
		result[key] = append(result[key], move.Key)
	}
	return result
}

func documentaryProductionComponents(row sqlcdb.ListYahooLeagueRosterDailyProductionRow) map[string]float64 {
	return map[string]float64{
		string(projection.StatGamesPlayed): float64(row.SkaterGames + row.GoalieGames),
		string(projection.StatGoals):       float64(row.Goals), string(projection.StatAssists): float64(row.Assists),
		string(projection.StatPoints): float64(row.Points), string(projection.StatPlusMinus): float64(row.PlusMinus),
		string(projection.StatPenaltyMinutes):  float64(row.PenaltyMinutes),
		string(projection.StatPowerPlayPoints): float64(row.PowerPlayPoints),
		string(projection.StatShotsOnGoal):     float64(row.ShotsOnGoal), string(projection.StatHits): float64(row.Hits),
		string(projection.StatBlockedShots): float64(row.BlockedShots),
		string(projection.StatFaceoffsWon):  float64(row.FaceoffsWon), string(projection.StatFaceoffsLost): float64(row.FaceoffsLost),
		string(projection.StatWins): float64(row.Wins), string(projection.StatShutouts): float64(row.Shutouts),
		string(projection.StatGoalsAgainst): float64(row.GoalsAgainst),
		string(projection.StatShotsAgainst): float64(row.ShotsAgainst), string(projection.StatSaves): float64(row.Saves),
		string(projection.StatTOISeconds): float64(row.GoalieTOISeconds),
	}
}

func documentaryProductionSources(leagueID int32, row sqlcdb.ListYahooLeagueRosterDailyProductionRow) []string {
	sources := []string{fmt.Sprintf("league:%d/team:%d/date:%s/player:%d", leagueID, row.TeamID,
		row.Date.Time.Format(time.DateOnly), row.YahooPlayerID)}
	for _, gameID := range row.GameIds {
		sources = append(sources, fmt.Sprintf("game:%d", gameID))
	}
	return sources
}

func dateValue(value time.Time) pgtype.Date {
	return pgtype.Date{Time: value, Valid: true}
}
