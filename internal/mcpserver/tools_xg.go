package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/xgpublish"
)

const (
	xgShotMapToolName = "get_xg_shot_map"
	xgQualityToolName = "get_xg_quality"
	xgGameTypeArg     = "game_type"
)

type XGReader interface {
	ReadShots(context.Context, xgpublish.ShotRequest) (xgpublish.ShotResult, error)
	ReadQuality(context.Context, xgpublish.QualityRequest) (xgpublish.QualityResult, error)
}

func registerXGTools(srv *server.MCPServer, reader XGReader) {
	srv.AddTools(xgShotMapTool(reader), xgQualityTool(reader))
}

func xgShotMapTool(reader XGReader) server.ServerTool {
	return server.ServerTool{Tool: mcp.NewTool(xgShotMapToolName,
		mcp.WithDescription("A bounded, precomputed shot map. Includes unscored attempts with exclusion reasons, model/feature versions, cutoff and coverage."),
		mcp.WithNumber("season", mcp.Required()), mcp.WithString(xgGameTypeArg), mcp.WithNumber("game_id"),
		mcp.WithNumber("player_id"), mcp.WithNumber("limit", mcp.Description(fmt.Sprintf("1 to %d; default 100", xgpublish.MaxReadShots)))),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			season, gameType, gameID, playerID, limit, errResult := xgArgs(req, xgpublish.MaxReadShots)
			if errResult != nil {
				return errResult, nil
			}
			result, err := reader.ReadShots(ctx, xgpublish.ShotRequest{Season: season, GameType: gameType, GameID: gameID, PlayerID: playerID, Limit: limit})
			return xgResult(result, err)
		}}
}

func xgQualityTool(reader XGReader) server.ServerTool {
	return server.ServerTool{Tool: mcp.NewTool(xgQualityToolName,
		mcp.WithDescription("Bounded precomputed game/team or per-game player xG: shot quality, finishing above expectation, and goalie goals saved above expected. Empty-net attempts never count against goalies."),
		mcp.WithNumber("season", mcp.Required()), mcp.WithString(xgGameTypeArg), mcp.WithNumber("game_id"), mcp.WithNumber("player_id"),
		mcp.WithNumber("limit", mcp.Description(fmt.Sprintf("1 to %d; default 100", xgpublish.MaxReadPlayers)))),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			season, gameType, gameID, playerID, limit, errResult := xgArgs(req, xgpublish.MaxReadPlayers)
			if errResult != nil {
				return errResult, nil
			}
			result, err := reader.ReadQuality(ctx, xgpublish.QualityRequest{Season: season, GameType: gameType, GameID: gameID, PlayerID: playerID, Limit: limit})
			return xgResult(result, err)
		}}
}

func xgArgs(req mcp.CallToolRequest, maxLimit int) (int32, string, int64, int64, int, *mcp.CallToolResult) {
	season, e := requireInt[int32](req, seasonParam)
	if e != nil {
		return 0, "", 0, 0, 0, e
	}
	gameID, _, e := optionalInt[int64](req, intArg{name: "game_id", min: minimumPositiveInteger, max: maxExactJSONInteger})
	if e != nil {
		return 0, "", 0, 0, 0, e
	}
	playerID, _, e := optionalInt[int64](req, intArg{name: "player_id", min: minimumPositiveInteger, max: maxExactJSONInteger})
	if e != nil {
		return 0, "", 0, 0, 0, e
	}
	limitValue, given, e := optionalInt[int32](req, intArg{name: "limit", min: 1, max: int64(maxLimit)})
	if e != nil {
		return 0, "", 0, 0, 0, e
	}
	if !given {
		limitValue = defaultResultLimit
	}
	limit := int(limitValue)
	gameType, e := optionalString(req, xgGameTypeArg)
	if e != nil {
		return 0, "", 0, 0, 0, e
	}
	gameType = strings.TrimSpace(strings.ToLower(gameType))
	if gameType == "" {
		gameType = "regular_season"
	}
	if gameType != "regular_season" && gameType != "playoffs" {
		return 0, "", 0, 0, 0, mcp.NewToolResultError("game_type must be regular_season or playoffs")
	}
	return season, gameType, gameID, playerID, limit, nil
}

func xgResult(value any, err error) (*mcp.CallToolResult, error) {
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, marshalErr := json.Marshal(value)
	if marshalErr != nil {
		return nil, marshalErr
	}
	return mcp.NewToolResultText(string(data)), nil
}
