package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/chemistry"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	playerChemistryToolName = "explore_teammate_chemistry"
	chemistryAsOfArg        = "as_of"
	chemistryFloatDecimals  = 2
)

var chemistryLimitParam = intArg{name: "limit", min: 1, max: chemistry.MaxLimit}

type ChemistryExplorer interface {
	Explore(context.Context, chemistry.Request) (chemistry.Result, error)
}

func registerChemistryTools(srv *server.MCPServer, explorer ChemistryExplorer, names playerNameQueries) {
	srv.AddTools(playerChemistryTool(explorer, names))
}

func playerChemistryTool(explorer ChemistryExplorer, names playerNameQueries) server.ServerTool {
	return server.ServerTool{Tool: mcp.NewTool(playerChemistryToolName,
		mcp.WithDescription("Descriptive even-strength teammate network for one player-season through an as-of date. Returns visualization-ready Graphviz plus together, player-apart and teammate-apart time, goal and shot-attempt rates; coverage, zone starts, common opposition, low-sample flags and approximate uncertainty. Raw splits are associations, not causal teammate effects."),
		mcp.WithNumber(playerIDArg, mcp.Required(), mcp.Description("NHL player ID")),
		mcp.WithNumber(seasonParam.name, mcp.Required(), mcp.Description("Season ID, e.g. 20252026")),
		mcp.WithString(chemistryAsOfArg, mcp.Required(), mcp.Description("Data cutoff date, YYYY-MM-DD")),
		mcp.WithNumber(chemistryLimitParam.name, mcp.Description(fmt.Sprintf("Network edges to return, default %d, maximum %d", chemistry.DefaultLimit, chemistry.MaxLimit))),
	), Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		search, errResult := chemistryRequest(req)
		if errResult != nil {
			return errResult, nil
		}
		result, err := explorer.Explore(ctx, search)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		nameRows, err := names.ListPlayerNamesByIDs(ctx, chemistryPlayerIDs(result))
		if err != nil {
			return mcp.NewToolResultError("player names: " + err.Error()), nil
		}
		text, err := chemistryText(result, nameRows)
		if err != nil {
			return nil, err
		}
		return mcp.NewToolResultText(text), nil
	}}
}

func chemistryRequest(req mcp.CallToolRequest) (chemistry.Request, *mcp.CallToolResult) {
	var result chemistry.Request
	playerID, errResult := requireInt[int64](req, playerIDParam)
	if errResult != nil {
		return result, errResult
	}
	season, errResult := requireInt[int32](req, seasonParam)
	if errResult != nil {
		return result, errResult
	}
	asOf, errResult := requireNamedDate(req, chemistryAsOfArg)
	if errResult != nil {
		return result, errResult
	}
	limit, given, errResult := optionalInt[int32](req, chemistryLimitParam)
	if errResult != nil {
		return result, errResult
	}
	if !given {
		limit = chemistry.DefaultLimit
	}
	return chemistry.Request{PlayerID: playerID, Season: int(season), AsOf: asOf.Time, Limit: int(limit)}, nil
}

func chemistryPlayerIDs(result chemistry.Result) []int64 {
	ids := []int64{result.PlayerID}
	for _, edge := range result.Edges {
		ids = append(ids, edge.TeammateID)
		if edge.TopOpponentID != 0 {
			ids = append(ids, edge.TopOpponentID)
		}
	}
	return ids
}

type chemistryEdgeRow struct {
	TeammateID                 int64  `json:"teammate_id"`
	Teammate                   string `json:"teammate"`
	Games                      int    `json:"games_together"`
	Sample                     string `json:"sample"`
	TogetherSeconds            int    `json:"together_seconds"`
	PlayerApartSeconds         int    `json:"player_apart_seconds"`
	TeammateApartSeconds       int    `json:"teammate_apart_seconds"`
	TogetherRateSeconds        int    `json:"together_rate_seconds"`
	PlayerApartRateSeconds     int    `json:"player_apart_rate_seconds"`
	TogetherGF                 int    `json:"together_goals_for"`
	TogetherGA                 int    `json:"together_goals_against"`
	TogetherGF60               string `json:"together_goals_for_per_60"`
	TogetherGA60               string `json:"together_goals_against_per_60"`
	PlayerApartGF              int    `json:"player_apart_goals_for"`
	PlayerApartGA              int    `json:"player_apart_goals_against"`
	PlayerApartGF60            string `json:"player_apart_goals_for_per_60"`
	PlayerApartGA60            string `json:"player_apart_goals_against_per_60"`
	TogetherAttemptsFor        int    `json:"together_attempts_for"`
	TogetherAttemptsAgainst    int    `json:"together_attempts_against"`
	PlayerApartAttemptsFor     int    `json:"player_apart_attempts_for"`
	PlayerApartAttemptsAgainst int    `json:"player_apart_attempts_against"`
	SharedTOIShare             string `json:"shared_toi_share"`
	HomeTOIShare               string `json:"home_toi_share"`
	OffensiveStarts            int    `json:"offensive_zone_starts"`
	DefensiveStarts            int    `json:"defensive_zone_starts"`
	NeutralStarts              int    `json:"neutral_zone_starts"`
	TopOpponentID              int64  `json:"top_opponent_id"`
	TopOpponent                string `json:"top_opponent"`
	TopOpponentSeconds         int    `json:"top_opponent_seconds"`
	NetGoalRateDifference      string `json:"net_goal_rate_difference"`
	NetGoalRateLow95           string `json:"net_goal_rate_low_95"`
	NetGoalRateHigh95          string `json:"net_goal_rate_high_95"`
}

func chemistryText(result chemistry.Result, rows []sqlcdb.ListPlayerNamesByIDsRow) (string, error) {
	names := map[int64]string{}
	for _, row := range rows {
		names[row.ID] = strings.TrimSpace(row.FirstName + " " + row.LastName)
	}
	var header metadataHeader
	header.add("as_of", result.AsOf.Format(time.DateOnly))
	header.add("calculation_version", result.CalculationVersion)
	header.add("player_id", result.PlayerID)
	header.add("season", result.Season)
	header.add("strength", result.Strength)
	header.add("eligible_games", result.Coverage.EligibleGames)
	header.add("timeline_games", result.Coverage.TimelineGames)
	header.add("shift_covered_games", result.Coverage.ShiftCoveredGames)
	header.add("event_covered_games", result.Coverage.EventCoveredGames)
	header.add("shift_gap_games", result.Coverage.ShiftGapGames)
	header.add("event_gap_games", result.Coverage.EventGapGames)
	header.add("partial_coverage", result.Coverage.Partial)
	edges, err := csvSection("network edges and together/apart splits", chemistryRows(result, names))
	if err != nil {
		return "", err
	}
	return header.String() + "\n" + commentPrefix + result.Interpretation + "\n" + commentPrefix + result.Uncertainty +
		"\n" + chemistryGraph(result, names) + edges, nil
}

func chemistryRows(result chemistry.Result, names map[int64]string) []chemistryEdgeRow {
	rows := make([]chemistryEdgeRow, len(result.Edges))
	for i, edge := range result.Edges {
		rows[i] = chemistryEdgeRow{TeammateID: edge.TeammateID, Teammate: names[edge.TeammateID], Games: edge.GamesTogether,
			Sample: edge.Sample, TogetherSeconds: edge.Together.TOISeconds, PlayerApartSeconds: edge.PlayerApart.TOISeconds,
			TeammateApartSeconds: edge.TeammateApart.TOISeconds, TogetherRateSeconds: edge.Together.RateSeconds,
			PlayerApartRateSeconds: edge.PlayerApart.RateSeconds, TogetherGF: edge.Together.GoalsFor,
			TogetherGA: edge.Together.GoalsAgainst, TogetherGF60: chemistryFloat(edge.Together.GoalsForPer60),
			TogetherGA60: chemistryFloat(edge.Together.GoalsAgainstPer60), PlayerApartGF: edge.PlayerApart.GoalsFor,
			PlayerApartGA: edge.PlayerApart.GoalsAgainst, PlayerApartGF60: chemistryFloat(edge.PlayerApart.GoalsForPer60),
			PlayerApartGA60: chemistryFloat(edge.PlayerApart.GoalsAgainstPer60), TogetherAttemptsFor: edge.Together.ShotAttemptsFor,
			TogetherAttemptsAgainst: edge.Together.ShotAttemptsAgainst, PlayerApartAttemptsFor: edge.PlayerApart.ShotAttemptsFor,
			PlayerApartAttemptsAgainst: edge.PlayerApart.ShotAttemptsAgainst, SharedTOIShare: fixedFloat(edge.SharedTOIShare),
			HomeTOIShare: fixedFloat(edge.HomeTOIShare), OffensiveStarts: edge.OffensiveStarts,
			DefensiveStarts: edge.DefensiveStarts, NeutralStarts: edge.NeutralStarts, TopOpponentID: edge.TopOpponentID,
			TopOpponent: names[edge.TopOpponentID], TopOpponentSeconds: edge.TopOpponentSeconds,
			NetGoalRateDifference: chemistryFloat(edge.NetGoalRateDifference), NetGoalRateLow95: chemistryFloat(edge.NetGoalRateLow95),
			NetGoalRateHigh95: chemistryFloat(edge.NetGoalRateHigh95)}
	}
	return rows
}

func chemistryGraph(result chemistry.Result, names map[int64]string) string {
	anchor := graphLabel(result.PlayerID, names[result.PlayerID])
	var b strings.Builder
	b.WriteString(commentPrefix + "Graphviz teammate network\ngraph teammate_network {\n")
	for _, edge := range result.Edges {
		fmt.Fprintf(&b, "  %s -- %s [label=%s, weight=%s];\n", anchor,
			graphLabel(edge.TeammateID, names[edge.TeammateID]), strconv.Quote(fmt.Sprintf("%.1f min", float64(edge.Together.TOISeconds)/60)),
			fixedFloat(edge.SharedTOIShare))
	}
	b.WriteString("}\n")
	return b.String()
}

func graphLabel(id int64, name string) string {
	return strconv.Quote(strings.TrimSpace(fmt.Sprintf("%d %s", id, name)))
}

func chemistryFloat(value *float64) string {
	if value == nil {
		return ""
	}
	return fixedFloat(*value)
}

func fixedFloat(value float64) string {
	return strconv.FormatFloat(value, 'f', chemistryFloatDecimals, 64)
}
