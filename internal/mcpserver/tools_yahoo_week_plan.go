package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/weekplan"
)

const (
	weekPlanToolName = "get_yahoo_weekly_plan"
	weekPlanFromArg  = "from"
	weekPlanToArg    = "to"
	carryGamesArg    = "carry_games"
	// maxWeekPlanOutputBytes bounds the result: a week of daily lineups for
	// the baseline and every ranked plan stays far below it.
	maxWeekPlanOutputBytes = 64 * 1024
)

// maxAddsParam bounds the adds of the largest plan.
var maxAddsParam = intArg{name: "max_adds", min: 0, max: planner.MaxSearchAdds}

// WeeklyPlanner ranks one team's weekly plans; *weekplan.Service satisfies
// it.
type WeeklyPlanner interface {
	Plan(ctx context.Context, req weekplan.Request) (weekplan.Report, error)
}

// weekPlanClock is the plan's current time; a variable so tests pin it.
var weekPlanClock = time.Now

func yahooWeekPlanTool(q yahooQueries, guard leagueGuard, plans WeeklyPlanner) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool(weekPlanToolName,
			mcp.WithDescription("Recommend add/drop and lineup plans for one Yahoo fantasy team over a window of the current "+
				"fantasy week (Monday to Sunday), to answer who to stream, add or drop and who to start. Recommendations "+
				"only: nothing is submitted to Yahoo. Values each start with the projection behind the league's draft "+
				"ranking, weighted per scoring category, and compares the no-move baseline with the best plan for each "+
				"number of adds (each add from the league's unrostered pool, with a drop while the roster is full), ranked "+
				"by value. Prints a '# key=value' header (window, roster date, adds used and remaining, projection and its "+
				"data cutoff, schedule coverage, status), then '## warnings' (every stale or missing input and uncertain "+
				"start: read them before recommending), '## baseline' and one '## plan N' per plan beating it (moves with "+
				"each added player's starts and each drop's cost, category deltas, each day's lineup by slot), then "+
				"assumptions and rule issues. status=blocked means the league's rules cannot be planned (unsupported "+
				"scoring, stand-in rules, unreadable waiver period): the blocking rules are listed and no plan is given."),
			mcp.WithNumber(leagueIDArg, mcp.Required(), mcp.Description("Yahoo league ID (use get_yahoo_leagues to find IDs)")),
			mcp.WithNumber(yahooTeamIDParam.name, mcp.Required(), mcp.Description("Yahoo team ID")),
			mcp.WithString(weekPlanFromArg, mcp.Description("First day, YYYY-MM-DD (default: today's fantasy day; never earlier)")),
			mcp.WithString(weekPlanToArg, mcp.Description("Last day, YYYY-MM-DD, in the same fantasy week (default: its Sunday)")),
			mcp.WithNumber(maxAddsParam.name, mcp.Description(fmt.Sprintf(
				"Most adds in a plan, 0 to %d (default %d; 0 gives the baseline only)", planner.MaxSearchAdds, planner.MaxSearchAdds)),
				mcp.Min(float64(maxAddsParam.min)), mcp.Max(float64(maxAddsParam.max)), mcp.MultipleOf(minimumPositiveInteger)),
			mcp.WithNumber(carryGamesArg, mcp.Description(fmt.Sprintf(
				"Club games after the window credited to the final roster, so a drop costs the player's future value, 0 to %d "+
					"(default %g, about one more week)", weekplan.MaxCarryGames, weekplan.DefaultCarryGames)),
				mcp.Min(0), mcp.Max(weekplan.MaxCarryGames)),
		),
		Handler: guard.scoped(func(ctx context.Context, req mcp.CallToolRequest, leagueID int32) (*mcp.CallToolResult, error) {
			return weekPlanResult(ctx, q, plans, req, leagueID)
		}),
	}
}

func weekPlanResult(ctx context.Context, q yahooQueries, plans WeeklyPlanner, req mcp.CallToolRequest, leagueID int32) (*mcp.CallToolResult, error) {
	league, err := loadLeague(ctx, q, leagueID)
	if errors.Is(err, errLeagueNotImported) {
		return unknownLeagueResult(leagueID), nil
	}
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	request, errResult := weekPlanRequestOf(req, league)
	if errResult != nil {
		return errResult, nil
	}
	team, err := q.GetYahooTeam(ctx, sqlcdb.GetYahooTeamParams{LeagueID: leagueID, ID: int32(request.TeamID)})
	if errors.Is(err, pgx.ErrNoRows) {
		return mcp.NewToolResultError(fmt.Sprintf("team %d not found in league %d (use get_yahoo_teams_by_league)", request.TeamID, leagueID)), nil
	}
	if err != nil {
		return nil, fmt.Errorf("load team %d of league %d: %w", request.TeamID, leagueID, err)
	}
	report, err := plans.Plan(ctx, request)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	text := weekPlanText(report, team.Name)
	if len(text) > maxWeekPlanOutputBytes {
		return mcp.NewToolResultError(fmt.Sprintf("weekly plan result is %d bytes; maximum is %d: shorten the window with %s or lower %s",
			len(text), maxWeekPlanOutputBytes, weekPlanToArg, maxAddsParam.name)), nil
	}
	return mcp.NewToolResultText(text), nil
}

// weekPlanRequestOf reads the arguments besides league_id.
func weekPlanRequestOf(req mcp.CallToolRequest, league sqlcdb.YahooLeague) (weekplan.Request, *mcp.CallToolResult) {
	request := weekplan.Request{
		Season: int(league.Season), LeagueID: int(league.ID), Now: weekPlanClock(),
		MaxAdds: planner.MaxSearchAdds, CarryGames: weekplan.DefaultCarryGames,
	}
	teamID, errResult := requireInt[int32](req, yahooTeamIDParam)
	if errResult != nil {
		return request, errResult
	}
	request.TeamID = int(teamID)
	for _, date := range []struct {
		name string
		dst  *time.Time
	}{{weekPlanFromArg, &request.From}, {weekPlanToArg, &request.To}} {
		value, errResult := optionalDate(req, date.name)
		if errResult != nil {
			return request, errResult
		}
		if value.Valid {
			*date.dst = value.Time
		}
	}
	maxAdds, given, errResult := optionalInt[int32](req, maxAddsParam)
	if errResult != nil {
		return request, errResult
	}
	if given {
		request.MaxAdds = int(maxAdds)
	}
	carry, errResult := optionalCarryGames(req)
	if errResult != nil {
		return request, errResult
	}
	if carry != nil {
		request.CarryGames = *carry
	}
	return request, nil
}

// optionalCarryGames reads carry_games: a finite number from 0 to
// weekplan.MaxCarryGames, nil when absent.
func optionalCarryGames(req mcp.CallToolRequest) (*float64, *mcp.CallToolResult) {
	raw, ok := argument(req, carryGamesArg)
	if !ok {
		return nil, nil
	}
	value, isNumber := numberValue(raw)
	if !isNumber || math.IsNaN(value) || value < 0 || value > weekplan.MaxCarryGames {
		return nil, mcp.NewToolResultError(fmt.Sprintf("%s must be a number from 0 to %d, got %s",
			carryGamesArg, weekplan.MaxCarryGames, formatRaw(raw)))
	}
	return &value, nil
}

// numberValue reads a JSON number argument (float64), or an integer a Go
// caller passed; a string is not a number.
func numberValue(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}
