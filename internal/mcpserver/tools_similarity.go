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
	"github.com/sperano/puckdb/internal/similarity"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	playerSimilarityToolName = "explore_player_season_similarity"
	similaritySeasonsArg     = "candidate_seasons"
	similarityAsOfArg        = "as_of"
	similarityFloatDecimals  = 4
	similarityFloatBits      = 64
)

var similarityLimitParam = intArg{name: "limit", min: 1, max: similarity.MaxLimit}

type SimilarityExplorer interface {
	Explore(context.Context, similarity.Request, time.Time) (similarity.Result, error)
}

func registerSimilarityTools(srv *server.MCPServer, explorer SimilarityExplorer, names playerNameQueries) {
	srv.AddTools(playerSimilarityTool(explorer, names))
}

func playerSimilarityTool(explorer SimilarityExplorer, names playerNameQueries) server.ServerTool {
	return server.ServerTool{Tool: mcp.NewTool(playerSimilarityToolName,
		mcp.WithDescription("Bounded, reproducible player-season similarity explorer. Ranks only the same position cohort across at most five candidate seasons; reports each feature's distance contribution, games/exposure, feature overlap, censored career follow-up distributions, selection and survivorship bias, and uncertainty. Missing features are omitted, never treated as zero."),
		mcp.WithNumber(playerIDParam.name, mcp.Required(), mcp.Description("Anchor NHL player ID")),
		mcp.WithNumber(seasonParam.name, mcp.Required(), mcp.Description("Anchor season ID, e.g. 20242025")),
		mcp.WithArray(similaritySeasonsArg, mcp.Required(), mcp.WithNumberItems(), mcp.Description("One to five season IDs to search")),
		mcp.WithString(similarityAsOfArg, mcp.Required(), mcp.Description("Data cutoff date, YYYY-MM-DD")),
		mcp.WithNumber(similarityLimitParam.name, mcp.Description(fmt.Sprintf("Neighbors to return, default %d, maximum %d", similarity.DefaultLimit, similarity.MaxLimit))),
	), Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		search, asOf, errResult := similarityRequest(req)
		if errResult != nil {
			return errResult, nil
		}
		result, err := explorer.Explore(ctx, search, asOf)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		ids := similarityPlayerIDs(result)
		nameRows, err := names.ListPlayerNamesByIDs(ctx, ids)
		if err != nil {
			return mcp.NewToolResultError("player names: " + err.Error()), nil
		}
		text, err := similarityText(result, nameRows)
		if err != nil {
			return nil, err
		}
		return mcp.NewToolResultText(text), nil
	}}
}

func similarityRequest(req mcp.CallToolRequest) (similarity.Request, time.Time, *mcp.CallToolResult) {
	var result similarity.Request
	playerID, errResult := requireInt[int64](req, playerIDParam)
	if errResult != nil {
		return result, time.Time{}, errResult
	}
	season, errResult := requireInt[int32](req, seasonParam)
	if errResult != nil {
		return result, time.Time{}, errResult
	}
	seasons, errResult := requireIntSlice[int32](req, intArg{name: similaritySeasonsArg, min: firstNHLSeasonID, max: lastSeasonID})
	if errResult != nil {
		return result, time.Time{}, errResult
	}
	slices.Sort(seasons)
	seasons = slices.Compact(seasons)
	if len(seasons) == 0 || len(seasons) > similarity.MaxCandidateSeasons {
		return result, time.Time{}, mcp.NewToolResultError(fmt.Sprintf("%s: %d distinct seasons, want 1 to %d", similaritySeasonsArg, len(seasons), similarity.MaxCandidateSeasons))
	}
	asOf, errResult := requiredDate(req, similarityAsOfArg)
	if errResult != nil {
		return result, time.Time{}, errResult
	}
	limit, given, errResult := optionalInt[int32](req, similarityLimitParam)
	if errResult != nil {
		return result, time.Time{}, errResult
	}
	if !given {
		limit = similarity.DefaultLimit
	}
	result = similarity.Request{AnchorPlayerID: playerID, AnchorSeason: int(season), Limit: int(limit)}
	for _, candidate := range seasons {
		result.CandidateSeasons = append(result.CandidateSeasons, int(candidate))
	}
	return result, asOf, nil
}

func requiredDate(req mcp.CallToolRequest, name string) (time.Time, *mcp.CallToolResult) {
	value, errResult := optionalString(req, name)
	if errResult != nil {
		return time.Time{}, errResult
	}
	if value == "" {
		return time.Time{}, mcp.NewToolResultError(name + " is required")
	}
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return time.Time{}, mcp.NewToolResultError("invalid " + name + ": want YYYY-MM-DD")
	}
	return parsed.AddDate(0, 0, 1).Add(-time.Nanosecond), nil
}

func similarityPlayerIDs(result similarity.Result) []int64 {
	ids := []int64{result.Anchor.PlayerID}
	for _, neighbor := range result.Neighbors {
		ids = append(ids, neighbor.PlayerID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

type similarityNeighborRow struct {
	Rank     int    `json:"rank"`
	PlayerID int64  `json:"player_id"`
	Player   string `json:"player"`
	Season   int    `json:"season"`
	Position string `json:"position"`
	Distance string `json:"distance"`
	Games    int    `json:"games"`
	Exposure int    `json:"exposure"`
	Features int    `json:"features_used"`
}

type similarityContributionRow struct {
	Rank                  int    `json:"rank"`
	PlayerID              int64  `json:"player_id"`
	Feature               string `json:"feature"`
	Anchor                string `json:"anchor_normalized"`
	Candidate             string `json:"candidate_normalized"`
	Delta                 string `json:"delta"`
	Contribution          string `json:"distance_squared_contribution"`
	AnchorSampleGames     int    `json:"anchor_sample_games"`
	CandidateSampleGames  int    `json:"candidate_sample_games"`
	AnchorCoveredGames    int    `json:"anchor_covered_games"`
	CandidateCoveredGames int    `json:"candidate_covered_games"`
	AnchorCohortSize      int    `json:"anchor_cohort_size"`
	CandidateCohortSize   int    `json:"candidate_cohort_size"`
}

type similarityFollowupRow struct {
	Horizon       int `json:"horizon_seasons"`
	Observed      int `json:"observed"`
	Censored      int `json:"censored"`
	Unavailable   int `json:"unavailable"`
	GamesMin      int `json:"games_min"`
	GamesP25      int `json:"games_p25"`
	GamesMedian   int `json:"games_median"`
	GamesP75      int `json:"games_p75"`
	GamesMax      int `json:"games_max"`
	SeasonsMin    int `json:"seasons_min"`
	SeasonsP25    int `json:"seasons_p25"`
	SeasonsMedian int `json:"seasons_median"`
	SeasonsP75    int `json:"seasons_p75"`
	SeasonsMax    int `json:"seasons_max"`
}

func similarityText(result similarity.Result, names []sqlcdb.ListPlayerNamesByIDsRow) (string, error) {
	nameByID := map[int64]string{}
	for _, row := range names {
		nameByID[row.ID] = strings.TrimSpace(row.FirstName + " " + row.LastName)
	}
	var header metadataHeader
	header.add("as_of", result.AsOf.Format(time.DateOnly))
	header.add("calculation_version", result.CalculationVersion)
	header.add("feature_version", result.FeatureVersion)
	header.add("anchor_player_id", result.Anchor.PlayerID)
	header.add("anchor_season", result.Anchor.Season)
	header.add("anchor_position", result.Anchor.PositionGroup)
	header.add("anchor_games", result.Anchor.Games)
	header.add("anchor_exposure", result.Anchor.Exposure)
	header.add("candidate_rows", result.CandidateRows)
	header.add("eligible_rows", result.EligibleRows)
	sections, err := similaritySections(result, nameByID)
	if err != nil {
		return "", err
	}
	notes := []string{result.SelectionBias, result.SurvivorshipBias, result.Uncertainty}
	return header.String() + "\n" + commentPrefix + strings.Join(notes, "\n"+commentPrefix) + "\n" + sections, nil
}

func similaritySections(result similarity.Result, names map[int64]string) (string, error) {
	neighbors, err := csvSection("neighbors", similarityNeighborRows(result, names))
	if err != nil {
		return "", err
	}
	contributions, err := csvSection("feature contributions", similarityContributionRows(result))
	if err != nil {
		return "", err
	}
	followups, err := csvSection("cohort career follow-up distributions", similarityFollowupRows(result))
	return neighbors + contributions + followups, err
}

func similarityNeighborRows(result similarity.Result, names map[int64]string) []similarityNeighborRow {
	rows := make([]similarityNeighborRow, len(result.Neighbors))
	for i, neighbor := range result.Neighbors {
		rows[i] = similarityNeighborRow{Rank: neighbor.Rank, PlayerID: neighbor.PlayerID,
			Player: names[neighbor.PlayerID], Season: neighbor.Season, Position: string(neighbor.PositionGroup),
			Distance: similarityFloat(neighbor.Distance), Games: neighbor.Games, Exposure: neighbor.Exposure,
			Features: neighbor.FeaturesUsed}
	}
	return rows
}

func similarityContributionRows(result similarity.Result) []similarityContributionRow {
	var rows []similarityContributionRow
	for _, neighbor := range result.Neighbors {
		for _, contribution := range neighbor.Contributions {
			rows = append(rows, similarityContributionRow{Rank: neighbor.Rank, PlayerID: neighbor.PlayerID,
				Feature: string(contribution.Feature), Anchor: similarityFloat(contribution.AnchorNormalized),
				Candidate: similarityFloat(contribution.CandidateNormalized), Delta: similarityFloat(contribution.Delta),
				Contribution:      similarityFloat(contribution.DistanceSquaredContribution),
				AnchorSampleGames: contribution.AnchorSampleGames, CandidateSampleGames: contribution.CandidateSampleGames,
				AnchorCoveredGames: contribution.AnchorCoveredGames, CandidateCoveredGames: contribution.CandidateCoveredGames,
				AnchorCohortSize: contribution.AnchorCohortSize, CandidateCohortSize: contribution.CandidateCohortSize})
		}
	}
	return rows
}

func similarityFollowupRows(result similarity.Result) []similarityFollowupRow {
	rows := make([]similarityFollowupRow, len(result.Followups))
	for i, followup := range result.Followups {
		rows[i] = similarityFollowupRow{Horizon: followup.Horizon, Observed: followup.Observed,
			Censored: followup.Censored, Unavailable: followup.Unavailable,
			GamesMin: followup.Games.Minimum, GamesP25: followup.Games.P25, GamesMedian: followup.Games.Median,
			GamesP75: followup.Games.P75, GamesMax: followup.Games.Maximum,
			SeasonsMin: followup.Seasons.Minimum, SeasonsP25: followup.Seasons.P25,
			SeasonsMedian: followup.Seasons.Median, SeasonsP75: followup.Seasons.P75, SeasonsMax: followup.Seasons.Maximum}
	}
	return rows
}

func similarityFloat(value float64) string {
	return strconv.FormatFloat(value, 'f', similarityFloatDecimals, similarityFloatBits)
}
