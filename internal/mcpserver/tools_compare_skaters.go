package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	compareSkatersToolName = "compare_skaters"
	compareSkatersSection  = "players"
	// maxComparedSkaters bounds one comparison: a fantasy roster's skaters.
	maxComparedSkaters = 20
	// headerListSeparator joins the IDs of a header list value, which must
	// hold no space.
	headerListSeparator = ","
)

// playerIDsParam bounds a list of NHL player IDs.
var playerIDsParam = intArg{name: "player_ids", min: minimumPositiveInteger, max: maxExactJSONInteger}

type compareSkatersQueries interface {
	CompareSkaters(context.Context, sqlcdb.CompareSkatersParams) ([]sqlcdb.CompareSkatersRow, error)
}

// compareSkatersRequest is a validated compare_skaters call.
type compareSkatersRequest struct {
	params sqlcdb.CompareSkatersParams
}

func compareSkatersTool(q compareSkatersQueries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool(compareSkatersToolName,
			mcp.WithDescription(fmt.Sprintf("Side-by-side box-score totals of up to %d skaters over one season, ", maxComparedSkaters)+
				"or the part of it between start_date and end_date (inclusive): GP, G, A, P, +/-, PIM, SOG, PPG, PPP, GWG, hits, blocks, "+
				"giveaways, takeaways, TOI per game (minutes) and faceoffs won/lost with the win share (from the play by play; a game without it adds none). "+
				"Prefer it to one season-totals call per player. Rows follow player_ids' order; last_team_id is the club of the player's last game in the window. "+
				"Returns a '# key=value' header (season, game_type, start_date/end_date when given, players_without_games: IDs with no game in the window) and CSV rows."),
			mcp.WithArray(playerIDsParam.name, mcp.Required(), mcp.WithNumberItems(),
				mcp.Description(fmt.Sprintf("NHL player IDs (use search_player), 1 to %d distinct", maxComparedSkaters))),
			mcp.WithNumber(seasonParam.name, mcp.Required(), mcp.Description("Season ID (e.g. 20262027)")),
			mcp.WithString(startDateArg, mcp.Description("First day counted (YYYY-MM-DD, default: the season's first game)")),
			mcp.WithString(endDateArg, mcp.Description("Last day counted (YYYY-MM-DD, default: the season's last game)")),
			mcp.WithString(thresholdGameTypeArg, mcp.Description("regular_season (default) or playoffs")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			r, errResult := parseCompareSkatersRequest(req)
			if errResult != nil {
				return errResult, nil
			}
			rows, err := q.CompareSkaters(ctx, r.params)
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			section, err := csvSection(compareSkatersSection, rows)
			if err != nil {
				return nil, err
			}
			return mcp.NewToolResultText(r.header(rows).String() + "\n" + section), nil
		},
	}
}

// parseCompareSkatersRequest validates every argument before any query runs.
func parseCompareSkatersRequest(req mcp.CallToolRequest) (compareSkatersRequest, *mcp.CallToolResult) {
	var r compareSkatersRequest
	var errResult *mcp.CallToolResult
	if r.params.PlayerIds, errResult = distinctPlayerIDs(req, maxComparedSkaters); errResult != nil {
		return r, errResult
	}
	if r.params.Season, errResult = requireInt[int32](req, seasonParam); errResult != nil {
		return r, errResult
	}
	if r.params.StartDate, errResult = optionalDate(req, startDateArg); errResult != nil {
		return r, errResult
	}
	if r.params.EndDate, errResult = optionalDate(req, endDateArg); errResult != nil {
		return r, errResult
	}
	if r.params.StartDate.Valid && r.params.EndDate.Valid && r.params.EndDate.Time.Before(r.params.StartDate.Time) {
		return r, mcp.NewToolResultError(fmt.Sprintf("%s %s is before %s %s",
			endDateArg, r.params.EndDate.Time.Format(time.DateOnly), startDateArg, r.params.StartDate.Time.Format(time.DateOnly)))
	}
	r.params.GameType, errResult = regularOrPlayoffsGameType(req, thresholdGameTypeArg)
	return r, errResult
}

// distinctPlayerIDs reads the required player_ids: 1 to limit distinct
// IDs, kept in the order given (a repeat is dropped), so rows can follow it.
func distinctPlayerIDs(req mcp.CallToolRequest, limit int) ([]int64, *mcp.CallToolResult) {
	ids, errResult := requireIntSlice[int64](req, playerIDsParam)
	if errResult != nil {
		return nil, errResult
	}
	seen := make(map[int64]bool, len(ids))
	distinct := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			distinct = append(distinct, id)
		}
	}
	if len(distinct) == 0 || len(distinct) > limit {
		return nil, mcp.NewToolResultError(fmt.Sprintf("%s: %d distinct IDs, want 1 to %d",
			playerIDsParam.name, len(distinct), limit))
	}
	return distinct, nil
}

// header states the window and the requested players with no game in it.
func (r compareSkatersRequest) header(rows []sqlcdb.CompareSkatersRow) metadataHeader {
	var h metadataHeader
	h.add(seasonParam.name, r.params.Season)
	h.add(thresholdGameTypeArg, r.params.GameType)
	addOptionalDate(&h, startDateArg, r.params.StartDate)
	addOptionalDate(&h, endDateArg, r.params.EndDate)
	found := make(map[int64]bool, len(rows))
	for _, row := range rows {
		found[row.PlayerID] = true
	}
	h.add("players_without_games", missingIDs(r.params.PlayerIds, found))
	return h
}

// addOptionalDate adds key=date when the date was given.
func addOptionalDate(h *metadataHeader, key string, day pgtype.Date) {
	if day.Valid {
		h.add(key, day.Time.Format(time.DateOnly))
	}
}

// missingIDs joins the IDs of requested that found lacks, in order; none
// is "none", so the header never holds an empty value.
func missingIDs(requested []int64, found map[int64]bool) string {
	var missing []string
	for _, id := range requested {
		if !found[id] {
			missing = append(missing, strconv.FormatInt(id, 10))
		}
	}
	if len(missing) == 0 {
		return noneValue
	}
	return strings.Join(missing, headerListSeparator)
}
