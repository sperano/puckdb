package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagealert"
	"github.com/sperano/puckdb/internal/usagechange"
)

const (
	playerUsageAlertsToolName = "get_player_usage_alerts"
	teamUsageAlertsToolName   = "get_team_usage_alerts"
	usageAlertCategoryArg     = "category"
	usageAlertExpiredArg      = "include_expired"
)

// UsageAlertReader reads the player change radar's precomputed alerts with
// their freshness (usagealert.PGStore); required with the nhl toolset.
type UsageAlertReader interface {
	Read(ctx context.Context, req usagealert.ReadRequest) (usagealert.ReadResult, error)
}

// usageAlertTool is one of the two alert tools: by players (with each
// alert's evidence games) or by team.
type usageAlertTool struct {
	reader UsageAlertReader
	names  playerNameQueries
	now    func() time.Time
}

// registerUsageAlertTools adds get_player_usage_alerts and
// get_team_usage_alerts; now dates alert expiry.
func registerUsageAlertTools(srv *server.MCPServer, reader UsageAlertReader, names playerNameQueries, now func() time.Time) {
	t := usageAlertTool{reader: reader, names: names, now: now}
	srv.AddTools(t.playerTool(), t.teamTool())
}

const usageAlertsDescription = " Alerts are precomputed after each import: a player's last %d games " +
	"(a goalie's club's) against up to %d games before them, flagged only when the difference is large, " +
	"beyond its 95%% interval (|z| >= %.0f) and sustained over most recent games. " +
	"category usage = how the club deploys him (minutes, power play, penalty kill, goalie starts); " +
	"production = shot rates, power-play points, shots against: outcome variance, not a role change. " +
	"The header states freshness (stale = data imported since, may be outdated), the cutoff and input coverage; " +
	"the players section lists each player's metrics by status, so say when a metric is missing (input not imported) " +
	"or insufficient rather than calling it stable. An alert expires %d days after its last recent game."

func usageAlertsCommonDescription() string {
	return fmt.Sprintf(usageAlertsDescription, usagechange.DefaultRecentGames, usagechange.DefaultBaselineGames,
		usagechange.DefaultMinZ, usagealert.AlertLifetimeDays)
}

func usageAlertCommonOptions() []mcp.ToolOption {
	return []mcp.ToolOption{
		mcp.WithNumber(seasonParam.name, mcp.Required(), mcp.Description("Season ID (e.g. 20262027)")),
		mcp.WithString(usageAlertCategoryArg, mcp.Enum(string(usagechange.CategoryUsage), string(usagechange.CategoryProduction)),
			mcp.Description("Only usage or only production alerts (default: both)")),
		mcp.WithBoolean(usageAlertExpiredArg, mcp.Description("Also list expired alerts, marked expired (default false)")),
	}
}

func (t usageAlertTool) playerTool() server.ServerTool {
	opts := append([]mcp.ToolOption{
		mcp.WithDescription(fmt.Sprintf("Player change radar: sustained changes in up to %d players' usage this season, "+
			"with the reason, uncertainty, regime break and the recent games behind each alert.", usagealert.MaxReadPlayers) +
			usageAlertsCommonDescription()),
		mcp.WithArray(playerFeatureIDsParam.name, mcp.Required(), mcp.WithNumberItems(),
			mcp.Description(fmt.Sprintf("NHL player IDs (use search_player), 1 to %d distinct", usagealert.MaxReadPlayers))),
	}, usageAlertCommonOptions()...)
	return server.ServerTool{
		Tool: mcp.NewTool(playerUsageAlertsToolName, opts...),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			read, errResult := t.request(req)
			if errResult != nil {
				return errResult, nil
			}
			ids, errResult := requireIntSlice[int64](req, playerFeatureIDsParam)
			if errResult != nil {
				return errResult, nil
			}
			slices.Sort(ids)
			read.PlayerIDs = slices.Compact(ids)
			if len(read.PlayerIDs) > usagealert.MaxReadPlayers {
				return mcp.NewToolResultError(fmt.Sprintf("%s: %d distinct IDs, want 1 to %d",
					playerFeatureIDsParam.name, len(read.PlayerIDs), usagealert.MaxReadPlayers)), nil
			}
			return t.answer(ctx, read, true)
		},
	}
}

func (t usageAlertTool) teamTool() server.ServerTool {
	opts := append([]mcp.ToolOption{
		mcp.WithDescription("Player change radar for one NHL team: every sustained usage change of its players this season " +
			"(skaters by the club of their latest game, goalies by their current club), with reasons and uncertainty; " +
			"use get_player_usage_alerts for an alert's games." + usageAlertsCommonDescription()),
		mcp.WithNumber(teamIDParam.name, mcp.Required(), mcp.Description("NHL team ID (use find_team)")),
	}, usageAlertCommonOptions()...)
	return server.ServerTool{
		Tool: mcp.NewTool(teamUsageAlertsToolName, opts...),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			read, errResult := t.request(req)
			if errResult != nil {
				return errResult, nil
			}
			if read.TeamID, errResult = requireInt[int64](req, teamIDParam); errResult != nil {
				return errResult, nil
			}
			return t.answer(ctx, read, false)
		},
	}
}

// request reads the arguments both tools share.
func (t usageAlertTool) request(req mcp.CallToolRequest) (usagealert.ReadRequest, *mcp.CallToolResult) {
	var read usagealert.ReadRequest
	season, errResult := requireInt[int32](req, seasonParam)
	if errResult != nil {
		return read, errResult
	}
	category, errResult := optionalString(req, usageAlertCategoryArg)
	if errResult != nil {
		return read, errResult
	}
	includeExpired, errResult := optionalBool(req, usageAlertExpiredArg)
	if errResult != nil {
		return read, errResult
	}
	cat := usagechange.Category(strings.ToLower(strings.TrimSpace(category)))
	if cat != "" && cat != usagechange.CategoryUsage && cat != usagechange.CategoryProduction {
		return read, mcp.NewToolResultError(fmt.Sprintf("%s: %q, want %s or %s", usageAlertCategoryArg, category,
			usagechange.CategoryUsage, usagechange.CategoryProduction))
	}
	read = usagealert.ReadRequest{Season: int(season), Category: cat, IncludeExpired: includeExpired, Today: t.now().UTC()}
	return read, nil
}

// answer reads the alerts and names their players; a refused request or a
// failed read is a tool error.
func (t usageAlertTool) answer(ctx context.Context, read usagealert.ReadRequest, withEvidence bool) (*mcp.CallToolResult, error) {
	result, err := t.reader.Read(ctx, read)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ids := alertPlayerIDs(result)
	var nameRows []sqlcdb.ListPlayerNamesByIDsRow
	if len(ids) > 0 {
		if nameRows, err = t.names.ListPlayerNamesByIDs(ctx, ids); err != nil {
			return mcp.NewToolResultError("player names: " + err.Error()), nil
		}
	}
	text, err := usageAlertsText(result, nameRows, withEvidence)
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultText(text), nil
}

// alertPlayerIDs lists the players the result names, sorted and distinct.
func alertPlayerIDs(r usagealert.ReadResult) []int64 {
	var ids []int64
	for _, p := range r.Snapshot.Players {
		ids = append(ids, p.PlayerID)
	}
	for _, a := range r.Snapshot.Alerts {
		ids = append(ids, a.PlayerID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}
