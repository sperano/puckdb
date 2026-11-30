package mcpserver

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// defaultBirthplaceLimit is get_players_by_birthplace's row cap when limit
// is absent or 0.
const defaultBirthplaceLimit = 200

func registerPlayerTools(srv *server.MCPServer, queries *sqlcdb.Queries) {
	srv.AddTools(playerTools(queries)...)
}

func playerTools(q *sqlcdb.Queries) []server.ServerTool {
	return []server.ServerTool{
		getPlayerTool(q),
		playersByTeamTool(q),
		playersByPositionTool(q),
		playersByBirthplaceTool(q),
		activePlayersTool(q),
		playerCareerTotalsTool(q),
		playerAwardsTool(q),
		awardsTool(q),
		playerRosterHistoryTool(q),
		playerThreeStarsTool(q),
		seasonRosterTool(q),
	}
}

func playersByTeamTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_players_by_team",
			mcp.WithDescription("Get all players currently assigned to a team."),
			mcp.WithNumber("team_id", mcp.Required(), mcp.Description("Team ID (use find_team to resolve abbreviations)")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			teamID, errResult := requireInt[int64](req, teamIDParam)
			if errResult != nil {
				return errResult, nil
			}
			return toolResult(q.GetPlayersByTeam(ctx, pgtype.Int8{Int64: teamID, Valid: true}))
		},
	}
}

func playersByPositionTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_players_by_position",
			mcp.WithDescription("Get all players who play a given position."),
			mcp.WithString("position", mcp.Required(), mcp.Description("Position code: C, LW, RW, F, D, or G")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			pos, err := req.RequireString("position")
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return toolResult(q.GetPlayersByPosition(ctx, sqlcdb.NullPlayerPosition{
				PlayerPosition: sqlcdb.PlayerPosition(pos),
				Valid:          true,
			}))
		},
	}
}

func playersByBirthplaceTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_players_by_birthplace",
			mcp.WithDescription("Get NHL players (across history) born in a given place, joined with their NHL regular-season career totals (games, goals, assists, points, PIM). Default sort is career_points DESC, so this answers both 'list players born in X' (use a large limit) and 'top N born in X' (use a small limit) in one tool. Goalies will appear at the bottom — for goalie-specific ranking, use a goalie-stat tool or sort client-side by a different column."),
			mcp.WithString("birth_country", mcp.Required(), mcp.Description("ISO 3166 alpha-3 country code, uppercase (e.g., CAN, USA, FRA, SWE, FIN, RUS, CZE).")),
			mcp.WithString("birth_city", mcp.Description("City name pattern, ILIKE match. Use SQL wildcards for fuzzy matching (e.g., 'Montr%al%' to cover 'Montréal' / 'Montreal-Nord'). Optional.")),
			mcp.WithString("birth_state_province", mcp.Description("State / province pattern, ILIKE match (e.g., 'Quebec', 'Ontario', 'MN'). Optional.")),
			mcp.WithNumber("limit", mcp.Description("Max rows to return. Defaults to 200 — pass a smaller number for top-N queries.")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			country, err := req.RequireString("birth_country")
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			limitN, given, errResult := optionalFilter[int32](req, limitParam)
			if errResult != nil {
				return errResult, nil
			}
			if !given {
				limitN = defaultBirthplaceLimit
			}
			params := sqlcdb.GetPlayersByBirthplaceParams{
				BirthCountry: country,
				LimitN:       limitN,
			}
			if city := req.GetString("birth_city", ""); city != "" {
				params.BirthCity = pgtype.Text{String: city, Valid: true}
			}
			if state := req.GetString("birth_state_province", ""); state != "" {
				params.BirthStateProvince = pgtype.Text{String: state, Valid: true}
			}
			return toolResult(q.GetPlayersByBirthplace(ctx, params))
		},
	}
}

func activePlayersTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_active_players",
			mcp.WithDescription("Get all currently active NHL players."),
		),
		Handler: func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return toolResult(q.GetActivePlayers(ctx))
		},
	}
}

func playerCareerTotalsTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_player_career_totals",
			mcp.WithDescription("Get a player's career season-by-season totals (goals, assists, points, +/-, PIM) across all leagues."),
			mcp.WithNumber(playerIDArg, mcp.Required(), mcp.Description("Player ID")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			playerID, errResult := requireInt[int64](req, playerIDParam)
			if errResult != nil {
				return errResult, nil
			}
			return toolResult(q.GetPlayerNHLSeasonTotals(ctx, playerID))
		},
	}
}

func playerAwardsTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_player_awards",
			mcp.WithDescription("Get all awards/trophies won by a player (Hart, Norris, Vezina, etc.)."),
			mcp.WithNumber(playerIDArg, mcp.Required(), mcp.Description("Player ID")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			playerID, errResult := requireInt[int64](req, playerIDParam)
			if errResult != nil {
				return errResult, nil
			}
			return toolResult(q.GetPlayerAwards(ctx, playerID))
		},
	}
}

// trophyArg is get_awards' trophy-name filter.
const trophyArg = "trophy"

// awardSeasonStartYearDivisor converts a season ID (startYear*10000 +
// endYear, e.g. 20252026) to the start year player_awards.season stores:
// the importer writes award.Seasons[].SeasonID.StartYear()
// (internal/worker/player/process_batch.go), a plain 4-digit year, unlike
// every other season-scoped table in this schema.
const awardSeasonStartYearDivisor = 10000

func awardsTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_awards",
			mcp.WithDescription("Get award/trophy winners by season or by trophy. Pass exactly one of season and trophy. "+
				"The season column of the result is the start year (e.g. 2025 for the 2025-2026 season), not the full season ID. "+
				"For one player's awards, use get_player_awards instead."),
			mcp.WithNumber(seasonParam.name, mcp.Description("Season ID (e.g. 20252026): every award given that season")),
			mcp.WithString(trophyArg, mcp.Description("Exact trophy name as it appears in results (e.g. 'Hart Memorial Trophy'): every season it was awarded")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			season, hasSeason, errResult := optionalInt[int32](req, seasonParam)
			if errResult != nil {
				return errResult, nil
			}
			trophy, errResult := optionalString(req, trophyArg)
			if errResult != nil {
				return errResult, nil
			}
			hasTrophy := trophy != ""
			if errResult := exactlyOne(seasonParam.name, hasSeason, trophyArg, hasTrophy); errResult != nil {
				return errResult, nil
			}
			if hasTrophy {
				return toolResult(q.GetAwardsByTrophy(ctx, trophy))
			}
			return toolResult(q.GetAwardsBySeason(ctx, season/awardSeasonStartYearDivisor))
		},
	}
}

func playerRosterHistoryTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_player_roster_history",
			mcp.WithDescription("Get a player's roster history — which teams they played for each season, with position, jersey number, and physical info. created_at/updated_at are when PuckDB stored the row, not when the player joined the team: date a team change from the player's game log (first game with the new club)."),
			mcp.WithNumber(playerIDArg, mcp.Required(), mcp.Description("Player ID")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			playerID, errResult := requireInt[int64](req, playerIDParam)
			if errResult != nil {
				return errResult, nil
			}
			return toolResult(q.GetSeasonRosterByPlayer(ctx, playerID))
		},
	}
}

func playerThreeStarsTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_player_three_stars",
			mcp.WithDescription("Get all three-star selections for a player (1st, 2nd, or 3rd star of the game)."),
			mcp.WithNumber(playerIDArg, mcp.Required(), mcp.Description("Player ID")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			playerID, errResult := requireInt[int64](req, playerIDParam)
			if errResult != nil {
				return errResult, nil
			}
			return toolResult(q.GetPlayerThreeStarSelections(ctx, playerID))
		},
	}
}

func seasonRosterTool(q *sqlcdb.Queries) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_season_roster",
			mcp.WithDescription("Get a team's roster for a season — each player with name, position, jersey number, shoots/catches, height, weight and birth info, ordered by position then last name. Use get_players_by_team for the current assignment only."),
			mcp.WithNumber("team_id", mcp.Required(), mcp.Description("Team ID (use find_team to resolve abbreviations)")),
			mcp.WithNumber("season", mcp.Required(), mcp.Description("Season ID (e.g. 20252026)")),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			teamID, errResult := requireInt[int64](req, teamIDParam)
			if errResult != nil {
				return errResult, nil
			}
			season, errResult := requireInt[int32](req, seasonParam)
			if errResult != nil {
				return errResult, nil
			}
			return toolResult(q.GetSeasonRosterByTeam(ctx, sqlcdb.GetSeasonRosterByTeamParams{
				Season: season,
				TeamID: teamID,
			}))
		},
	}
}
