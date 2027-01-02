package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	teamRecentResultsToolName = "get_team_recent_results"
	// defaultTeamRecentResults is the usual "last ten games" form line.
	defaultTeamRecentResults = 10
	// maxRegularSeasonGames is the longest regular season: 84 games from
	// 2026-27.
	maxRegularSeasonGames = 84
	// maxPlayoffGames is the longest playoff run: four best-of-seven series.
	maxPlayoffGames = 28
	// maxTeamRecentResults covers a whole regular season and playoffs.
	maxTeamRecentResults = maxRegularSeasonGames + maxPlayoffGames
)

var teamRecentResultsLimitParam = intArg{name: "limit", min: minimumPositiveInteger, max: maxTeamRecentResults}

type teamRecentResultsQueries interface {
	ListTeamRecentResults(context.Context, sqlcdb.ListTeamRecentResultsParams) ([]sqlcdb.ListTeamRecentResultsRow, error)
}

// comparisonQueries are the queries of compare_skaters,
// get_player_nhl_seasons and get_team_recent_results.
type comparisonQueries interface {
	compareSkatersQueries
	playerNHLSeasonsQueries
	teamRecentResultsQueries
}

// registerComparisonTools adds compare_skaters, get_player_nhl_seasons and
// get_team_recent_results.
func registerComparisonTools(srv *server.MCPServer, queries comparisonQueries) {
	srv.AddTools(compareSkatersTool(queries), playerNHLSeasonsTool(queries), teamRecentResultsTool(queries))
}

// teamRecentResultsTool lists a club's latest completed games, newest
// first; get_games_by_team_and_season lists a whole season oldest first,
// unplayed games included.
func teamRecentResultsTool(q teamRecentResultsQueries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool(teamRecentResultsToolName,
			mcp.WithDescription("A team's latest completed games of one season, most recent first: date, home/away, opponent, "+
				"goals for and against, result (W, L, or OTL = a regular-season loss in overtime or a shootout) and decided_in (REG, OT, SO). "+
				"Regular season and playoffs unless game_type picks one. CSV rows."),
			mcp.WithNumber(teamIDParam.name, mcp.Required(), mcp.Description("Team ID (use find_team to resolve abbreviations)")),
			mcp.WithNumber(seasonParam.name, mcp.Required(), mcp.Description("Season ID (e.g. 20262027)")),
			mcp.WithString(thresholdGameTypeArg, mcp.Description("regular_season or playoffs (default: both)")),
			mcp.WithNumber(teamRecentResultsLimitParam.name, mcp.Description(fmt.Sprintf("Max games (default %d, max %d)",
				defaultTeamRecentResults, maxTeamRecentResults))),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			params, errResult := parseTeamRecentResults(req)
			if errResult != nil {
				return errResult, nil
			}
			return toolResult(q.ListTeamRecentResults(ctx, params))
		},
	}
}

// parseTeamRecentResults validates every argument before any query runs.
func parseTeamRecentResults(req mcp.CallToolRequest) (sqlcdb.ListTeamRecentResultsParams, *mcp.CallToolResult) {
	var p sqlcdb.ListTeamRecentResultsParams
	var errResult *mcp.CallToolResult
	if p.TeamID, errResult = requireInt[int64](req, teamIDParam); errResult != nil {
		return p, errResult
	}
	if p.Season, errResult = requireInt[int32](req, seasonParam); errResult != nil {
		return p, errResult
	}
	if p.GameType, errResult = optionalRegularOrPlayoffs(req, thresholdGameTypeArg); errResult != nil {
		return p, errResult
	}
	p.ResultLimit, errResult = intOrDefault(req, teamRecentResultsLimitParam, defaultTeamRecentResults)
	return p, errResult
}

// optionalRegularOrPlayoffs reads an optional game type: absent or blank
// is NULL (both), anything else as regularOrPlayoffsGameType reads it.
func optionalRegularOrPlayoffs(req mcp.CallToolRequest, name string) (sqlcdb.NullGameType, *mcp.CallToolResult) {
	raw, errResult := optionalString(req, name)
	if errResult != nil || strings.TrimSpace(raw) == "" {
		return sqlcdb.NullGameType{}, errResult
	}
	gameType, errResult := regularOrPlayoffsGameType(req, name)
	if errResult != nil {
		return sqlcdb.NullGameType{}, errResult
	}
	return sqlcdb.NullGameType{GameType: gameType, Valid: true}, nil
}
