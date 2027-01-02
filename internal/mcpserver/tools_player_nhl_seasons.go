package mcpserver

import (
	"context"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	playerNHLSeasonsToolName = "get_player_nhl_seasons"
	nhlSeasonsSkaterSection  = "skaters"
	nhlSeasonsGoalieSection  = "goalies"
	// maxNHLSeasonPlayers bounds one call: a century of seasons per player.
	maxNHLSeasonPlayers = 5
)

type playerNHLSeasonsQueries interface {
	ListPlayerNHLSkaterSeasons(context.Context, sqlcdb.ListPlayerNHLSkaterSeasonsParams) ([]sqlcdb.ListPlayerNHLSkaterSeasonsRow, error)
	ListPlayerNHLGoalieSeasons(context.Context, sqlcdb.ListPlayerNHLGoalieSeasonsParams) ([]sqlcdb.ListPlayerNHLGoalieSeasonsRow, error)
}

// playerNHLSeasonsRequest is a validated get_player_nhl_seasons call.
type playerNHLSeasonsRequest struct {
	playerIDs            []int64
	fromSeason, toSeason int32
	gameType             sqlcdb.GameType
}

func playerNHLSeasonsTool(q playerNHLSeasonsQueries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool(playerNHLSeasonsToolName,
			mcp.WithDescription(fmt.Sprintf("NHL-only season-by-season lines of up to %d players, one row per club stint ", maxNHLSeasonPlayers)+
				"(a traded player has one row per club, each with only that stint's stats), with the club's abbreviation; "+
				"unlike get_player_career_totals, no other league is listed. Skaters: GP, G, A, P, +/-, PIM, PPG, SHG, GWG, OTG, SOG, "+
				"shooting and faceoff win shares, TOI per game (minutes); goalies: GP, GS, W, L, OTL, SO, shots against, saves, GA, SV%, GAA, TOI (minutes). "+
				"Rows follow player_ids' order, then season, then the stint's first game (first_game_date, empty before box scores). "+
				"Returns a '# key=value' header (game_type, from_season, to_season, players_without_seasons) and a skaters and a goalies CSV section."),
			mcp.WithArray(playerIDsParam.name, mcp.Required(), mcp.WithNumberItems(),
				mcp.Description(fmt.Sprintf("NHL player IDs (use search_player), 1 to %d distinct", maxNHLSeasonPlayers))),
			mcp.WithNumber(thresholdFromSeasonParam.name, mcp.Description("First season ID listed, inclusive (e.g. 20182019; default the first NHL season)")),
			mcp.WithNumber(thresholdToSeasonParam.name, mcp.Description("Last season ID listed, inclusive (default the latest season)")),
			mcp.WithString(thresholdGameTypeArg, mcp.Description("regular_season (default) or playoffs")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			r, errResult := parsePlayerNHLSeasonsRequest(req)
			if errResult != nil {
				return errResult, nil
			}
			return r.run(ctx, q)
		},
	}
}

// parsePlayerNHLSeasonsRequest validates every argument before any query runs.
func parsePlayerNHLSeasonsRequest(req mcp.CallToolRequest) (playerNHLSeasonsRequest, *mcp.CallToolResult) {
	var r playerNHLSeasonsRequest
	var errResult *mcp.CallToolResult
	if r.playerIDs, errResult = distinctPlayerIDs(req, maxNHLSeasonPlayers); errResult != nil {
		return r, errResult
	}
	if r.fromSeason, errResult = intOrDefault(req, thresholdFromSeasonParam, firstNHLSeasonID); errResult != nil {
		return r, errResult
	}
	if r.toSeason, errResult = intOrDefault(req, thresholdToSeasonParam, lastSeasonID); errResult != nil {
		return r, errResult
	}
	if r.fromSeason > r.toSeason {
		return r, mcp.NewToolResultError(fmt.Sprintf("%s %d is after %s %d",
			thresholdFromSeasonParam.name, r.fromSeason, thresholdToSeasonParam.name, r.toSeason))
	}
	r.gameType, errResult = regularOrPlayoffsGameType(req, thresholdGameTypeArg)
	return r, errResult
}

// run reads both stint tables (a player is listed in the one of his
// position) and prints the header and both sections.
func (r playerNHLSeasonsRequest) run(ctx context.Context, q playerNHLSeasonsQueries) (*mcp.CallToolResult, error) {
	skaters, err := q.ListPlayerNHLSkaterSeasons(ctx, sqlcdb.ListPlayerNHLSkaterSeasonsParams{
		PlayerIds: r.playerIDs, GameType: r.gameType, FromSeason: r.fromSeason, ToSeason: r.toSeason,
	})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	goalies, err := q.ListPlayerNHLGoalieSeasons(ctx, sqlcdb.ListPlayerNHLGoalieSeasonsParams{
		PlayerIds: r.playerIDs, GameType: r.gameType, FromSeason: r.fromSeason, ToSeason: r.toSeason,
	})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	skaterSection, err := csvSection(nhlSeasonsSkaterSection, skaters)
	if err != nil {
		return nil, err
	}
	goalieSection, err := csvSection(nhlSeasonsGoalieSection, goalies)
	if err != nil {
		return nil, err
	}
	found := make(map[int64]bool, len(skaters)+len(goalies))
	for _, row := range skaters {
		found[row.PlayerID] = true
	}
	for _, row := range goalies {
		found[row.PlayerID] = true
	}
	var h metadataHeader
	h.add(thresholdGameTypeArg, r.gameType)
	h.add(thresholdFromSeasonParam.name, r.fromSeason)
	h.add(thresholdToSeasonParam.name, r.toSeason)
	h.add("players_without_seasons", missingIDs(r.playerIDs, found))
	return mcp.NewToolResultText(h.String() + "\n" + skaterSection + goalieSection), nil
}
