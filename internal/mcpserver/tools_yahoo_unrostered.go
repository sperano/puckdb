package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"time"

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
	// staleRosterDays is how many days before date the roster day may be
	// without being stale: rosters are imported a day late at best
	// (rosterFreshnessNote), so yesterday's roster is as fresh as it gets.
	staleRosterDays = 1
	hoursPerDay     = 24
)

// unrosteredRecentDaysParam is the optional length of the recent_* window,
// bounded like get_recent_form's days.
var unrosteredRecentDaysParam = intArg{name: unrosteredRecentDaysArg, min: minimumPositiveInteger, max: maxRecentFormDays}

// unrosteredArgs are the shared parameters of the unrostered queries.
type unrosteredArgs struct {
	LeagueID int32
	Season   int32
	Date     pgtype.Date
	// RosterDate is the league's latest imported roster day on or before
	// Date, whose rostered players are left out.
	RosterDate pgtype.Date
	// Coverage counts the league's teams and those with a roster imported
	// on RosterDate.
	Coverage   sqlcdb.GetYahooLeagueRosterDayCoverageRow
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
				rosterFreshnessNote+" So the players left out are those on the league's latest imported roster on or "+
				"before the date: a first '# roster_date=' line names that day, and '# warning:' lines follow when it is "+
				"before the date (moves since then are not reflected), stale, or imported for only some of the league's teams "+
				"(the other teams' players may be listed). A league with no roster imported on or "+
				"before the date is refused. "+
				"The unprefixed columns are season-to-date regular-season totals through the date (inclusive); "+
				"the recent_* columns cover only the recent_days days ending at the date; "+
				"last_team_id is the NHL club of the last game counted. "+
				"Sorted by season-to-date "+sortedBy+". "+playerStatusDescription),
			mcp.WithNumber(leagueIDArg, mcp.Required(), mcp.Description("Yahoo league ID")),
			mcp.WithNumber("season", mcp.Required(), mcp.Description("Season ID (e.g. 20252026)")),
			mcp.WithString("date", mcp.Required(), mcp.Description("Reference date in YYYY-MM-DD format: the last day counted, and the roster day (or the "+
				"latest imported roster day before it)")),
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
			if args.RosterDate, err = unrosteredRosterDate(ctx, q, leagueID, args.Date); err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			if args.Coverage, err = unrosteredRosterCoverage(ctx, q, leagueID, args.RosterDate); err != nil {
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

// unrosteredRosterDate is the league's latest imported roster day on or
// before date; a league with none by then is an error, since no player could
// be told apart from a free agent.
func unrosteredRosterDate(ctx context.Context, q yahooQueries, leagueID int32, date pgtype.Date) (pgtype.Date, error) {
	day, err := q.GetLatestYahooLeagueRosterDateOnOrBefore(ctx, sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams{
		LeagueID: leagueID, OnOrBefore: date,
	})
	if err != nil {
		return pgtype.Date{}, fmt.Errorf("load roster date of league %d on or before %s: %w", leagueID, formatDate(date), err)
	}
	if !day.Valid {
		return pgtype.Date{}, fmt.Errorf("league %d has no roster imported on or before %s, so rostered players "+
			"cannot be told from free agents; no list is given", leagueID, formatDate(date))
	}
	return day, nil
}

// unrosteredRosterCoverage counts the league's teams and those with a roster
// imported on rosterDate: the roster day is the latest day with any team's
// rows, so a day whose import stopped part way covers only some teams.
func unrosteredRosterCoverage(ctx context.Context, q yahooQueries, leagueID int32, rosterDate pgtype.Date) (sqlcdb.GetYahooLeagueRosterDayCoverageRow, error) {
	coverage, err := q.GetYahooLeagueRosterDayCoverage(ctx, sqlcdb.GetYahooLeagueRosterDayCoverageParams{
		LeagueID: leagueID, RosterDate: rosterDate,
	})
	if err != nil {
		return sqlcdb.GetYahooLeagueRosterDayCoverageRow{}, fmt.Errorf("count teams with a roster of league %d on %s: %w",
			leagueID, formatDate(rosterDate), err)
	}
	return coverage, nil
}

// unrosteredHeader names the roster day left out, with a warning when it
// covers only some of the league's teams, one when it is before date and a
// stronger one when it is stale.
func unrosteredHeader(a unrosteredArgs) string {
	header := fmt.Sprintf("# roster_date=%s date=%s\n", formatDate(a.RosterDate), formatDate(a.Date))
	if a.Coverage.RosteredTeams < a.Coverage.Teams {
		header += fmt.Sprintf("# warning: partial rosters: only %d of the league's %d teams have a roster imported for %s; "+
			"players of the other teams may be listed, so check them on Yahoo before recommending them\n",
			a.Coverage.RosteredTeams, a.Coverage.Teams, formatDate(a.RosterDate))
	}
	daysBefore := int(a.Date.Time.Sub(a.RosterDate.Time) / (hoursPerDay * time.Hour))
	if daysBefore == 0 {
		return header
	}
	header += fmt.Sprintf("# warning: no roster imported for %s; players on a team of the league on %s are left out, "+
		"so adds and drops made since then are not reflected\n", formatDate(a.Date), formatDate(a.RosterDate))
	if daysBefore > staleRosterDays {
		header += fmt.Sprintf("# warning: stale rosters: the latest imported roster is %d days before %s; players "+
			"listed may have been picked up since, so check them on Yahoo before recommending them\n",
			daysBefore, formatDate(a.Date))
	}
	return header
}

// unrosteredResult renders the rows under the roster header, or the error.
func unrosteredResult[T any](a unrosteredArgs, rows []T, err error) (*mcp.CallToolResult, error) {
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	text, err := csvText(rows)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(unrosteredHeader(a) + text), nil
}

// unrosteredIdentity names an unrostered player by both IDs.
func unrosteredIdentity(nhlID int64, yahooID pgtype.Int8) news.Identity {
	return news.Identity{NHLPlayerID: nhlID, YahooPlayerID: int(yahooID.Int64)}
}

func unrosteredSkatersTool(q yahooQueries, guard leagueGuard) server.ServerTool {
	return unrosteredTool(unrosteredSkatersToolName, "skaters", "points", q, guard,
		func(ctx context.Context, q yahooQueries, league sqlcdb.YahooLeague, a unrosteredArgs) (*mcp.CallToolResult, error) {
			rows, err := q.GetUnrosteredSkaters(ctx, sqlcdb.GetUnrosteredSkatersParams{
				Season: a.Season, LeagueID: a.LeagueID, AsOf: a.Date, RosterDate: a.RosterDate, RecentDays: a.RecentDays, ResultLimit: a.Limit,
			})
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			statusRows, err := withStatuses(ctx, q, league.LeagueKey, rows,
				func(r sqlcdb.GetUnrosteredSkatersRow) news.Identity { return unrosteredIdentity(r.PlayerID, r.YahooID) },
				func(r sqlcdb.GetUnrosteredSkatersRow, s playerStatus) unrosteredSkaterRow {
					return unrosteredSkaterRow{GetUnrosteredSkatersRow: r, playerStatus: s}
				})
			return unrosteredResult(a, statusRows, err)
		})
}

func unrosteredGoaliesTool(q yahooQueries, guard leagueGuard) server.ServerTool {
	return unrosteredTool(unrosteredGoaliesToolName, "goalies",
		"wins, then save percentage (appearances under five minutes are left out)", q, guard,
		func(ctx context.Context, q yahooQueries, league sqlcdb.YahooLeague, a unrosteredArgs) (*mcp.CallToolResult, error) {
			rows, err := q.GetUnrosteredGoalies(ctx, sqlcdb.GetUnrosteredGoaliesParams{
				Season: a.Season, LeagueID: a.LeagueID, AsOf: a.Date, RosterDate: a.RosterDate, RecentDays: a.RecentDays,
				MinToiSeconds: minGoalieAppearanceSeconds, ResultLimit: a.Limit,
			})
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			statusRows, err := withStatuses(ctx, q, league.LeagueKey, rows,
				func(r sqlcdb.GetUnrosteredGoaliesRow) news.Identity { return unrosteredIdentity(r.PlayerID, r.YahooID) },
				func(r sqlcdb.GetUnrosteredGoaliesRow, s playerStatus) unrosteredGoalieRow {
					return unrosteredGoalieRow{GetUnrosteredGoaliesRow: r, playerStatus: s}
				})
			return unrosteredResult(a, statusRows, err)
		})
}
