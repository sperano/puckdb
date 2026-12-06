package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	yahooSeasonTimelineToolName = "get_yahoo_season_timeline"
	timelineFromArg             = "from"
	timelineThroughArg          = "through"
	maxTimelineDays             = 370
	seasonYearMultiplier        = 10000
)

func yahooSeasonTimelineTool(q yahooQueries, guard leagueGuard) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool(yahooSeasonTimelineToolName,
			mcp.WithDescription("Reconstruct one Yahoo league's season as JSON from exact dated evidence. "+
				"Every day reports standings and roster captures as captured, partial, or missing; missing dates are never "+
				"backfilled. Transactions and NHL results link to their source keys. revised means only the corrected current "+
				"row survives. intraday_ambiguous means date-only rosters, equal timestamps, or absent transaction times do not "+
				"establish historical ordering."),
			mcp.WithNumber(leagueIDArg, mcp.Required(), mcp.Description("Yahoo league ID")),
			mcp.WithString(timelineFromArg, mcp.Description("First date, YYYY-MM-DD; defaults to the league start")),
			mcp.WithString(timelineThroughArg, mcp.Description("Last date, YYYY-MM-DD; defaults to the league end")),
		),
		Handler: guard.scoped(func(ctx context.Context, req mcp.CallToolRequest, leagueID int32) (*mcp.CallToolResult, error) {
			timeline, err := loadYahooSeasonTimeline(ctx, q, req, leagueID)
			if errors.Is(err, errLeagueNotImported) {
				return unknownLeagueResult(leagueID), nil
			}
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return ResultJSON(timeline)
		}),
	}
}

func loadYahooSeasonTimeline(ctx context.Context, q yahooQueries, req mcp.CallToolRequest, leagueID int32) (documentary.Timeline, error) {
	league, err := loadLeague(ctx, q, leagueID)
	if err != nil {
		return documentary.Timeline{}, err
	}
	from, errResult := optionalDate(req, timelineFromArg)
	if errResult != nil {
		return documentary.Timeline{}, errors.New(resultTextValue(errResult))
	}
	through, errResult := optionalDate(req, timelineThroughArg)
	if errResult != nil {
		return documentary.Timeline{}, errors.New(resultTextValue(errResult))
	}
	start, end, err := timelineRange(league, from, through)
	if err != nil {
		return documentary.Timeline{}, err
	}
	summaries, err := q.GetYahooTeamSummariesByLeague(ctx, leagueID)
	if err != nil {
		return documentary.Timeline{}, fmt.Errorf("load standings timeline of league %d: %w", leagueID, err)
	}
	rosters, err := q.GetYahooTeamRostersByLeague(ctx, leagueID)
	if err != nil {
		return documentary.Timeline{}, fmt.Errorf("load roster timeline of league %d: %w", leagueID, err)
	}
	transactions, err := q.GetYahooTransactionsByLeague(ctx, leagueID)
	if err != nil {
		return documentary.Timeline{}, fmt.Errorf("load transaction timeline of league %d: %w", leagueID, err)
	}
	games, err := q.GetGamesBySeason(ctx, fullSeasonID(league.Season))
	if err != nil {
		return documentary.Timeline{}, fmt.Errorf("load NHL result timeline of league %d: %w", leagueID, err)
	}
	return documentary.Build(documentary.Input{
		League: documentary.League{ID: league.ID, Season: fullSeasonID(league.Season), NumTeams: league.NumTeams,
			Start: start, End: end},
		Standings:    documentaryStandings(summaries),
		Rosters:      documentaryRosters(rosters),
		Transactions: documentaryTransactions(transactions),
		Games:        documentaryGames(games),
	})
}

func timelineRange(league sqlcdb.YahooLeague, from, through pgtype.Date) (time.Time, time.Time, error) {
	if !league.StartDate.Valid || !league.EndDate.Valid {
		return time.Time{}, time.Time{}, fmt.Errorf("league %d has no season date range", league.ID)
	}
	start, end := league.StartDate.Time, league.EndDate.Time
	if from.Valid {
		start = from.Time
	}
	if through.Valid {
		end = through.Time
	}
	if start.Before(league.StartDate.Time) || end.After(league.EndDate.Time) || end.Before(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid timeline range %s through %s: league range is %s through %s",
			start.Format(time.DateOnly), end.Format(time.DateOnly), league.StartDate.Time.Format(time.DateOnly),
			league.EndDate.Time.Format(time.DateOnly))
	}
	if days := int(end.Sub(start).Hours()/24) + 1; days > maxTimelineDays {
		return time.Time{}, time.Time{}, fmt.Errorf("timeline range has %d days; maximum is %d", days, maxTimelineDays)
	}
	return start, end, nil
}

func fullSeasonID(startYear int32) int32 {
	if startYear >= seasonYearMultiplier {
		return startYear
	}
	return startYear*seasonYearMultiplier + startYear + 1
}

func documentaryStandings(rows []sqlcdb.YahooTeamSummary) []documentary.Capture {
	result := make([]documentary.Capture, 0, len(rows))
	for _, row := range rows {
		if row.StandingsCapturedAt.Valid {
			result = append(result, documentary.Capture{Date: row.Date.Time, TeamID: row.TeamID,
				CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time})
		}
	}
	return result
}

func documentaryRosters(rows []sqlcdb.YahooTeamRoster) []documentary.Capture {
	result := make([]documentary.Capture, len(rows))
	for i, row := range rows {
		result[i] = documentary.Capture{Date: row.Date.Time, TeamID: row.TeamID,
			CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time}
	}
	return result
}

func documentaryTransactions(rows []sqlcdb.YahooTransaction) []documentary.Transaction {
	result := make([]documentary.Transaction, len(rows))
	for i, row := range rows {
		var at time.Time
		if row.Timestamp.Valid {
			at = time.Unix(row.Timestamp.Int64, 0)
		}
		result[i] = documentary.Transaction{Key: row.TransactionKey, Type: row.Type, At: at,
			CreatedAt: row.CreatedAt.Time}
	}
	return result
}

func documentaryGames(rows []sqlcdb.GetGamesBySeasonRow) []documentary.Game {
	result := make([]documentary.Game, 0, len(rows))
	for _, row := range rows {
		if row.GameType != sqlcdb.GameTypeRegularSeason {
			continue
		}
		result = append(result, documentary.Game{ID: row.ID, Date: row.GameDate.Time,
			Start: row.StartTimeUTC.Time, Final: row.GameState == sqlcdb.GameStateOFF || row.GameState == sqlcdb.GameStateFINAL,
			HomeScore: row.HomeTeamScore, AwayScore: row.AwayTeamScore,
			CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time})
	}
	return result
}

// resultTextValue extracts a validation error returned by the common MCP
// argument readers. They always return one text content block.
func resultTextValue(result *mcp.CallToolResult) string {
	if result == nil || len(result.Content) == 0 {
		return "invalid timeline argument"
	}
	if text, ok := mcp.AsTextContent(result.Content[0]); ok {
		return text.Text
	}
	return "invalid timeline argument"
}
