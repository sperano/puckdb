package mcpserver

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/news"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	unrosteredSkatersToolName = "get_unrostered_skaters"
	unrosteredGoaliesToolName = "get_unrostered_goalies"
	unrosteredRecentDaysArg   = "recent_days"
)

// unrosteredRecentDaysParam is the optional length of the recent_* window,
// bounded like get_recent_form's days.
var unrosteredRecentDaysParam = intArg{name: unrosteredRecentDaysArg, min: minimumPositiveInteger, max: maxRecentFormDays}

// unrosteredArgs are the shared parameters of the unrostered queries.
type unrosteredArgs struct {
	LeagueID   int32
	Season     int32
	Date       pgtype.Date
	RecentDays int32
	Limit      int32
}

// unrosteredSkaterRow and unrosteredGoalieRow are the query rows with the
// players' status columns.
type unrosteredSkaterRow struct {
	sqlcdb.GetUnrosteredSkatersRow
	playerStatus
}

type unrosteredGoalieRow struct {
	sqlcdb.GetUnrosteredGoaliesRow
	playerStatus
}

// unrosteredQuery runs one position group's query for a league and adds
// the status columns.
type unrosteredQuery func(ctx context.Context, q yahooQueries, league sqlcdb.YahooLeague, a unrosteredArgs) (*mcp.CallToolResult, error)

// unrosteredTool builds the waiver-wire tool for one position group; the
// skater and goalie variants differ only in name, wording, sort and query.
func unrosteredTool(name, players, sortedBy string, q yahooQueries, guard leagueGuard, query unrosteredQuery) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool(name,
			mcp.WithDescription("Get "+players+" not rostered in a fantasy league on a date (waiver wire). "+
				"The unprefixed columns are season-to-date regular-season totals through the date (inclusive); "+
				"the recent_* columns cover only the recent_days days ending at the date; "+
				"last_team_id is the NHL club of the last game counted. "+
				"Sorted by season-to-date "+sortedBy+". "+playerStatusDescription),
			mcp.WithNumber(leagueIDArg, mcp.Required(), mcp.Description("Yahoo league ID")),
			mcp.WithNumber("season", mcp.Required(), mcp.Description("Season ID (e.g. 20252026)")),
			mcp.WithString("date", mcp.Required(), mcp.Description("Reference date in YYYY-MM-DD format: the roster day, and the last day counted")),
			mcp.WithNumber(unrosteredRecentDaysArg, mcp.Description("Days in the recent_* window, ending at date (default 30)"),
				mcp.Min(minimumPositiveInteger), mcp.Max(maxRecentFormDays), mcp.MultipleOf(minimumPositiveInteger)),
			mcp.WithNumber("limit", mcp.Description("Max number of "+players+" to return (default 100)")),
		),
		Handler: guard.scoped(func(ctx context.Context, req mcp.CallToolRequest, leagueID int32) (*mcp.CallToolResult, error) {
			args, errResult := readUnrosteredArgs(req, leagueID)
			if errResult != nil {
				return errResult, nil
			}
			league, err := loadLeague(ctx, q, leagueID)
			if errors.Is(err, errLeagueNotImported) {
				return unknownLeagueResult(leagueID), nil
			}
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return query(ctx, q, league, args)
		}),
	}
}

// readUnrosteredArgs validates the arguments shared by the unrostered tools.
func readUnrosteredArgs(req mcp.CallToolRequest, leagueID int32) (unrosteredArgs, *mcp.CallToolResult) {
	season, errResult := requireInt[int32](req, seasonParam)
	if errResult != nil {
		return unrosteredArgs{}, errResult
	}
	d, errResult := requireDate(req)
	if errResult != nil {
		return unrosteredArgs{}, errResult
	}
	recentDays, errResult := intOrDefault(req, unrosteredRecentDaysParam, defaultRecentFormDays)
	if errResult != nil {
		return unrosteredArgs{}, errResult
	}
	limit, errResult := limitOrDefault(req, defaultResultLimit)
	if errResult != nil {
		return unrosteredArgs{}, errResult
	}
	return unrosteredArgs{LeagueID: leagueID, Season: season, Date: d, RecentDays: recentDays, Limit: limit}, nil
}

// unrosteredIdentity names an unrostered player by both IDs.
func unrosteredIdentity(nhlID int64, yahooID pgtype.Int8) news.Identity {
	return news.Identity{NHLPlayerID: nhlID, YahooPlayerID: int(yahooID.Int64)}
}

func unrosteredSkatersTool(q yahooQueries, guard leagueGuard) server.ServerTool {
	return unrosteredTool(unrosteredSkatersToolName, "skaters", "points", q, guard,
		func(ctx context.Context, q yahooQueries, league sqlcdb.YahooLeague, a unrosteredArgs) (*mcp.CallToolResult, error) {
			rows, err := q.GetUnrosteredSkaters(ctx, sqlcdb.GetUnrosteredSkatersParams{
				Season: a.Season, LeagueID: a.LeagueID, AsOf: a.Date, RecentDays: a.RecentDays, ResultLimit: a.Limit,
			})
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return toolResult(withStatuses(ctx, q, league.LeagueKey, rows,
				func(r sqlcdb.GetUnrosteredSkatersRow) news.Identity { return unrosteredIdentity(r.PlayerID, r.YahooID) },
				func(r sqlcdb.GetUnrosteredSkatersRow, s playerStatus) unrosteredSkaterRow {
					return unrosteredSkaterRow{GetUnrosteredSkatersRow: r, playerStatus: s}
				}))
		})
}

func unrosteredGoaliesTool(q yahooQueries, guard leagueGuard) server.ServerTool {
	return unrosteredTool(unrosteredGoaliesToolName, "goalies",
		"wins, then save percentage (appearances under five minutes are left out)", q, guard,
		func(ctx context.Context, q yahooQueries, league sqlcdb.YahooLeague, a unrosteredArgs) (*mcp.CallToolResult, error) {
			rows, err := q.GetUnrosteredGoalies(ctx, sqlcdb.GetUnrosteredGoaliesParams{
				Season: a.Season, LeagueID: a.LeagueID, AsOf: a.Date, RecentDays: a.RecentDays,
				MinToiSeconds: minGoalieAppearanceSeconds, ResultLimit: a.Limit,
			})
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return toolResult(withStatuses(ctx, q, league.LeagueKey, rows,
				func(r sqlcdb.GetUnrosteredGoaliesRow) news.Identity { return unrosteredIdentity(r.PlayerID, r.YahooID) },
				func(r sqlcdb.GetUnrosteredGoaliesRow, s playerStatus) unrosteredGoalieRow {
					return unrosteredGoalieRow{GetUnrosteredGoaliesRow: r, playerStatus: s}
				}))
		})
}
