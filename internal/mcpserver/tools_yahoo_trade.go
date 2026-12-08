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
	"github.com/rs/zerolog/log"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/trade"
	"github.com/sperano/puckdb/internal/tradecompare"
)

const (
	tradeToolName = "get_yahoo_trade_evaluation"
	// maxTradePlayers bounds each player list of a trade.
	maxTradePlayers = 10
	// maxTradeOutputBytes bounds the result: a trade's players, categories
	// and sensitivity variants stay far below it.
	maxTradeOutputBytes = 64 * 1024
)

// Arguments of the trade tool.
var (
	otherTeamIDParam    = intArg{name: "other_team_id", min: minimumPositiveInteger, max: math.MaxInt32}
	tradeSendParam      = intArg{name: "send_player_ids", min: minimumPositiveInteger, max: math.MaxInt32}
	tradeReceiveParam   = intArg{name: "receive_player_ids", min: minimumPositiveInteger, max: math.MaxInt32}
	tradeDropParam      = intArg{name: "drop_player_ids", min: minimumPositiveInteger, max: math.MaxInt32}
	tradeOtherDropParam = intArg{name: "other_drop_player_ids", min: minimumPositiveInteger, max: math.MaxInt32}
	horizonDaysParam    = intArg{name: "horizon_days", min: 1, max: tradecompare.MaxHorizonDays}
)

// TradeComparer evaluates a proposed trade; *tradecompare.Service
// satisfies it.
type TradeComparer interface {
	Compare(ctx context.Context, req tradecompare.Request) (tradecompare.Report, error)
}

// tradeClock is the comparison's current time; a variable so tests pin it.
var tradeClock = time.Now

func yahooTradeTool(q yahooQueries, guard leagueGuard, trades TradeComparer) server.ServerTool {
	playerList := func(p intArg, description string, required bool) mcp.ToolOption {
		opts := []mcp.PropertyOption{mcp.WithNumberItems(), mcp.MaxItems(maxTradePlayers),
			mcp.Description(fmt.Sprintf("%s (Yahoo player IDs, at most %d)", description, maxTradePlayers))}
		if required {
			opts = append(opts, mcp.Required())
		}
		return mcp.WithArray(p.name, opts...)
	}
	return server.ServerTool{
		Tool: mcp.NewTool(tradeToolName,
			mcp.WithDescription("Evaluate a proposed trade between two teams of one Yahoo fantasy league: both teams' rosters "+
				"before and after it processes, each scoring category's total over the horizon without and with the trade "+
				"(forecast draws from the season's preseason projection and games so far; mean, P10-P90 and the share of draws "+
				"the trade improves or worsens it), the weighted value change, the free agents that would fill a seat it "+
				"opens, and how the answer changes over other horizons and without those replacements. Recommendations only: "+
				"nothing is proposed or submitted to Yahoo. Prints a '# key=value' header (status: legal, unknown = depends "+
				"on unstated rules or data, infeasible = breaks a rule, blocked = league rules unusable), '## warnings' (stale "+
				"rosters, games or schedules and players without a forecast: read them before advising), the trade, its "+
				"problems, one section per team, '## sensitivity' and assumptions. An infeasible trade lists its problems "+
				"(a player not on the roster, missing drops) and is not evaluated."),
			mcp.WithNumber(leagueIDArg, mcp.Required(), mcp.Description("Yahoo league ID (use get_yahoo_leagues to find IDs)")),
			mcp.WithNumber(yahooTeamIDParam.name, mcp.Required(), mcp.Description("Yahoo team ID of the first team")),
			mcp.WithNumber(otherTeamIDParam.name, mcp.Required(), mcp.Description("Yahoo team ID of the trade partner")),
			playerList(tradeSendParam, "Players the first team sends", false),
			playerList(tradeReceiveParam, "Players the first team receives from the partner", false),
			playerList(tradeDropParam, "Players the first team drops to make room", false),
			playerList(tradeOtherDropParam, "Players the partner drops to make room", false),
			mcp.WithNumber(horizonDaysParam.name, mcp.Description(fmt.Sprintf(
				"Fantasy days evaluated from today, 1 to %d (default %d)", tradecompare.MaxHorizonDays, tradecompare.DefaultHorizonDays)),
				mcp.Min(float64(horizonDaysParam.min)), mcp.Max(float64(horizonDaysParam.max)), mcp.MultipleOf(minimumPositiveInteger)),
		),
		Handler: guard.scoped(func(ctx context.Context, req mcp.CallToolRequest, leagueID int32) (*mcp.CallToolResult, error) {
			return tradeResult(ctx, q, trades, req, leagueID)
		}),
	}
}

func tradeResult(ctx context.Context, q yahooQueries, trades TradeComparer, req mcp.CallToolRequest, leagueID int32) (*mcp.CallToolResult, error) {
	league, err := loadLeague(ctx, q, leagueID)
	if errors.Is(err, errLeagueNotImported) {
		return unknownLeagueResult(leagueID), nil
	}
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	request, errResult := tradeRequestOf(req, league)
	if errResult != nil {
		return errResult, nil
	}
	var names [2]string
	for i, team := range request.Teams {
		row, err := q.GetYahooTeam(ctx, sqlcdb.GetYahooTeamParams{LeagueID: leagueID, ID: int32(team.TeamID)})
		if errors.Is(err, pgx.ErrNoRows) {
			return mcp.NewToolResultError(fmt.Sprintf("team %d not found in league %d (use get_yahoo_teams_by_league)", team.TeamID, leagueID)), nil
		}
		if err != nil {
			return nil, fmt.Errorf("load team %d of league %d: %w", team.TeamID, leagueID, err)
		}
		names[i] = row.Name
	}
	report, err := trades.Compare(ctx, request)
	if err != nil {
		return compareErrorResult(err, leagueID), nil
	}
	text := tradeText(report, names)
	if len(text) > maxTradeOutputBytes {
		return mcp.NewToolResultError(fmt.Sprintf("trade evaluation result is %d bytes; maximum is %d: trade fewer players",
			len(text), maxTradeOutputBytes)), nil
	}
	return mcp.NewToolResultText(text), nil
}

// tradeCallerErrors are the comparison errors whose text is meant for the
// caller: the request, the trade, the league's rules, a team's roster or
// the projection are unusable, or the call was cancelled.
var tradeCallerErrors = []error{
	tradecompare.ErrInvalidRequest, tradecompare.ErrNoProjection, trade.ErrInvalidTrade, draft.ErrNoRules,
	planner.ErrNoRoster,
	context.Canceled, context.DeadlineExceeded,
}

// tradeInternalErrorText answers any other comparison error, whose text
// (a database error, say) stays in the server's log.
const tradeInternalErrorText = "the trade evaluation failed on the server; try again later"

func compareErrorResult(err error, leagueID int32) *mcp.CallToolResult {
	for _, callerErr := range tradeCallerErrors {
		if errors.Is(err, callerErr) {
			return mcp.NewToolResultError(err.Error())
		}
	}
	log.Error().Err(err).Str("tool", tradeToolName).Int32("league_id", leagueID).Msg("trade evaluation failed")
	return mcp.NewToolResultError(tradeInternalErrorText)
}

// tradeRequestOf reads the arguments besides league_id.
func tradeRequestOf(req mcp.CallToolRequest, league sqlcdb.YahooLeague) (tradecompare.Request, *mcp.CallToolResult) {
	request := tradecompare.Request{Season: int(league.Season), LeagueID: int(league.ID), Now: tradeClock(),
		HorizonDays: tradecompare.DefaultHorizonDays}
	for i, p := range []intArg{yahooTeamIDParam, otherTeamIDParam} {
		id, errResult := requireInt[int32](req, p)
		if errResult != nil {
			return request, errResult
		}
		request.Teams[i].TeamID = int(id)
	}
	for _, list := range []struct {
		arg intArg
		dst *[]int
	}{
		{tradeSendParam, &request.Teams[0].Sends}, {tradeReceiveParam, &request.Teams[1].Sends},
		{tradeDropParam, &request.Teams[0].Drops}, {tradeOtherDropParam, &request.Teams[1].Drops},
	} {
		ids, errResult := optionalIntSlice[int32](req, list.arg)
		if errResult != nil {
			return request, errResult
		}
		if len(ids) > maxTradePlayers {
			return request, mcp.NewToolResultError(fmt.Sprintf("%s lists %d players; at most %d", list.arg.name, len(ids), maxTradePlayers))
		}
		for _, id := range ids {
			*list.dst = append(*list.dst, int(id))
		}
	}
	if len(request.Teams[0].Sends)+len(request.Teams[1].Sends) == 0 {
		return request, mcp.NewToolResultError(fmt.Sprintf("name the traded players in %s or %s", tradeSendParam.name, tradeReceiveParam.name))
	}
	days, given, errResult := optionalInt[int32](req, horizonDaysParam)
	if errResult != nil {
		return request, errResult
	}
	if given {
		request.HorizonDays = int(days)
	}
	return request, nil
}
