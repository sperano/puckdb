package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	playerFeaturesToolName  = "get_player_features"
	playerFeaturesWindowArg = "window"
	// featureRateDecimals keeps a save percentage at .912 and tells 1.23
	// points per game from 1.18.
	featureRateDecimals = 3
	featureRateBits     = 64
)

// playerFeatureIDsParam bounds get_player_features' player IDs.
var playerFeatureIDsParam = intArg{name: "player_ids", min: minimumPositiveInteger, max: maxExactJSONInteger}

// PlayerFeatureReader reads precomputed player features with their
// freshness (playerfeature.PGStore); required with the nhl toolset.
type PlayerFeatureReader interface {
	Read(ctx context.Context, req playerfeature.ReadRequest) (playerfeature.ReadResult, error)
}

type playerNameQueries interface {
	ListPlayerNamesByIDs(ctx context.Context, ids []int64) ([]sqlcdb.ListPlayerNamesByIDsRow, error)
}

// registerPlayerFeatureTools adds get_player_features.
func registerPlayerFeatureTools(srv *server.MCPServer, features PlayerFeatureReader, names playerNameQueries) {
	srv.AddTools(playerFeaturesTool(features, names))
}

func playerFeaturesTool(features PlayerFeatureReader, names playerNameQueries) server.ServerTool {
	windows := make([]string, len(playerfeature.Windows()))
	for i, w := range playerfeature.Windows() {
		windows[i] = string(w)
	}
	return server.ServerTool{
		Tool: mcp.NewTool(playerFeaturesToolName,
			mcp.WithDescription("Precomputed regular-season totals and rates of up to "+
				fmt.Sprint(playerfeature.MaxReadPlayers)+" players in one call: the whole season and each player's "+
				"last 5/10/20 games played, skaters and goalies, up to the snapshot's cutoff date. "+
				"Prefer it to one season-totals or recent-form call per player. "+
				"The header states freshness (fresh; stale = an import changed the data since, values may be outdated; "+
				"unavailable = no snapshot, use the per-player tools), the cutoff and the box-score coverage; "+
				"say so when it is not fresh or coverage is incomplete. Empty rate = unknown (no games or time on ice), never zero."),
			mcp.WithNumber("season", mcp.Required(), mcp.Description("Season ID (e.g. 20262027)")),
			mcp.WithArray(playerFeatureIDsParam.name, mcp.Required(), mcp.WithNumberItems(),
				mcp.Description(fmt.Sprintf("NHL player IDs (use search_player), 1 to %d distinct", playerfeature.MaxReadPlayers))),
			mcp.WithString(playerFeaturesWindowArg,
				mcp.Description("One of "+strings.Join(windows, ", ")+" (default: every window)")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			read, errResult := playerFeaturesRequest(req)
			if errResult != nil {
				return errResult, nil
			}
			// Like toolResult, a read or query failure is a tool error.
			result, err := features.Read(ctx, read)
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			nameRows, err := names.ListPlayerNamesByIDs(ctx, read.PlayerIDs)
			if err != nil {
				return mcp.NewToolResultError("player names: " + err.Error()), nil
			}
			text, err := playerFeaturesText(result, nameRows)
			if err != nil {
				return nil, err
			}
			return mcp.NewToolResultText(text), nil
		},
	}
}

// playerFeaturesRequest reads get_player_features' arguments; the count of
// distinct players is checked before any read, so an oversized list never
// reaches it, while a repeated ID counts once.
func playerFeaturesRequest(req mcp.CallToolRequest) (playerfeature.ReadRequest, *mcp.CallToolResult) {
	var read playerfeature.ReadRequest
	season, errResult := requireInt[int32](req, seasonParam)
	if errResult != nil {
		return read, errResult
	}
	ids, errResult := requireIntSlice[int64](req, playerFeatureIDsParam)
	if errResult != nil {
		return read, errResult
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 || len(ids) > playerfeature.MaxReadPlayers {
		return read, mcp.NewToolResultError(fmt.Sprintf("%s: %d distinct IDs, want 1 to %d",
			playerFeatureIDsParam.name, len(ids), playerfeature.MaxReadPlayers))
	}
	window, errResult := optionalString(req, playerFeaturesWindowArg)
	if errResult != nil {
		return read, errResult
	}
	read = playerfeature.ReadRequest{Season: int(season), PlayerIDs: ids}
	if w := playerfeature.Window(strings.ToLower(strings.TrimSpace(window))); w != "" {
		read.Windows = []playerfeature.Window{w}
	}
	return read, nil
}

// playerFeaturesText is the header line, a note when the result is not
// fresh or its coverage incomplete, then, only when the season has a
// snapshot (fresh or stale), the skater and goalie CSV sections.
func playerFeaturesText(r playerfeature.ReadResult, nameRows []sqlcdb.ListPlayerNamesByIDsRow) (string, error) {
	var b strings.Builder
	b.WriteString(playerFeaturesHeader(r).String() + "\n")
	if note := playerFeaturesNote(r); note != "" {
		b.WriteString(commentPrefix + note + "\n")
	}
	if r.Freshness == playerfeature.FreshnessUnavailable {
		return b.String(), nil
	}
	names := make(map[int64]sqlcdb.ListPlayerNamesByIDsRow, len(nameRows))
	for _, n := range nameRows {
		names[n.ID] = n
	}
	skaters, err := csvSection("skaters", skaterFeatureRows(r.Snapshot.Skaters, names))
	if err != nil {
		return "", err
	}
	goalies, err := csvSection("goalies", goalieFeatureRows(r.Snapshot.Goalies, names))
	if err != nil {
		return "", err
	}
	b.WriteString(skaters)
	b.WriteString(goalies)
	return b.String(), nil
}

func playerFeaturesHeader(r playerfeature.ReadResult) metadataHeader {
	var h metadataHeader
	h.add("season", r.Season)
	h.add("freshness", r.Freshness)
	if !r.InputsChangedAt.IsZero() {
		h.add("inputs_changed_at", r.InputsChangedAt.UTC().Format(time.RFC3339))
	}
	if r.Freshness == playerfeature.FreshnessUnavailable {
		return h
	}
	s := r.Snapshot
	c := s.Coverage
	h.add("cutoff", s.Cutoff.Format(time.DateOnly))
	h.add("latest_game", optionalDateText(c.LatestGameDate))
	h.add("built_at", s.CreatedAt.UTC().Format(time.RFC3339))
	h.add("calculation_version", s.CalculationVersion)
	h.add("final_games", c.FinalGames)
	h.add("complete_games", c.CompleteGames)
	h.add("partial_games", c.PartialGames)
	h.add("missing_games", c.MissingGames)
	h.add("unfinished_games", c.UnfinishedGames)
	if len(r.MissingPlayers) > 0 {
		h.add("players_without_games", joinIDs(r.MissingPlayers))
	}
	return h
}

// playerFeaturesNote says what a reader must tell its user: no snapshot, a
// stale one, or games missing from the totals.
func playerFeaturesNote(r playerfeature.ReadResult) string {
	var notes []string
	switch r.Freshness {
	case playerfeature.FreshnessUnavailable:
		notes = append(notes, "No precomputed features for this season; use the per-player season and game log tools.")
	case playerfeature.FreshnessStale:
		notes = append(notes, "Stale: data was imported after this snapshot was built; values may be outdated until the next refresh.")
	}
	if c := r.Snapshot.Coverage; r.Freshness != playerfeature.FreshnessUnavailable && !c.Complete() {
		notes = append(notes, fmt.Sprintf("Incomplete: %d of %d final games lack some box-score rows; their players' totals leave those games out.",
			c.PartialGames+c.MissingGames, c.FinalGames))
	}
	return strings.Join(notes, " ")
}

func optionalDateText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.DateOnly)
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	return strings.Join(parts, ",")
}

// rate formats a rate at featureRateDecimals decimals without trailing
// zeros, or "" when it is unknown.
func rate(value float64, known bool) string {
	if !known {
		return ""
	}
	text := strconv.FormatFloat(value, 'f', featureRateDecimals, featureRateBits)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	if text == "-0" {
		return "0"
	}
	return text
}
