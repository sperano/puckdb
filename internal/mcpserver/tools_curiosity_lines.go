package mcpserver

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/curiosity"
)

const (
	teamFirstShotsToolName   = "get_team_first_shot_goals"
	playerFirstShotsToolName = "get_player_first_shots"
	statLinesToolName        = "find_stat_line_games"

	goalsOnlyArg     = "goals_only"
	conditionsArg    = "conditions"
	decisionArg      = "decision"
	beforeGameIDName = "before_game_id"
	// teamFirstShotExamples is how many first-shot goals one team lists as
	// example games (the store keeps curiosity.FirstShotGamesPerTeam).
	teamFirstShotExamples = 3
	// statPairSeparator separates the stats of a stat line cell.
	statPairSeparator = ";"

	teamFirstShotsDefinition = "first shot: a team's earliest shot on goal or goal of a game, timed play only " +
		"(period, clock, feed order, event ID); a first-shot goal is one that went in. Only games whose " +
		"play-by-play shots equal the header's shots on goal for both teams count (from 1997-98). " +
		"rate = first_shot_goals / games; ties share a rank."
	playerFirstShotsDefinition = "first career shot: the player's earliest shot on goal or goal in his first games " +
		"of the game type, for players who debuted in the season range; every game up to it must have complete " +
		"play-by-play shots. Listed earliest first."
	statLinesDefinition = "stat line: one player's box-score row in one game meeting every condition; a season " +
		"counts only if every stat named was recorded then (others unsupported, out of the denominator). " +
		"rarity = matches / eligible player-games. A shutout is a lone goalie's game without a goal against. Latest first."
)

var (
	beforeGameIDParam = intArg{name: beforeGameIDName, min: minimumPositiveInteger, max: maxExactJSONInteger}
	// conditionPattern reads "stat>=value" or "stat<=value".
	conditionPattern = regexp.MustCompile(`^\s*([a-z_]+)\s*(>=|<=)\s*([+-]?[0-9]+)\s*$`)
)

func teamFirstShotsTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(teamFirstShotsToolName,
		"How often teams scored on their first shot of a game over a season range, ranked by first-shot goals, with "+
			"the denominator, rate, example games and how many games also opened with a goal by either team. "+
			"Play by play holds shots from 1997-98; earlier seasons and playoffs without play by play are unsupported.",
		scopeOptions(),
		[]mcp.ToolOption{mcp.WithNumber(teamIDParam.name, mcp.Description("Only this team (NHL team ID)"))},
		pageOptions()),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			var q curiosity.FirstShotQuery
			var errResult *mcp.CallToolResult
			if q.Scope, errResult = readScope(req); errResult != nil {
				return nil, errResult, nil
			}
			if q.TeamID, _, errResult = optionalFilter[int64](req, teamIDParam); errResult != nil {
				return nil, errResult, nil
			}
			page, errResult := readPage(req)
			if errResult != nil {
				return nil, errResult, nil
			}
			q.Limit = page.storeLimit()
			answer, err := reader.FirstShots(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := teamFirstShotsAnswer(q, answer, page)
			return a, nil, err
		})}
}

type teamFirstShotRow struct {
	Rank          int    `json:"rank"`
	TeamID        int64  `json:"team_id"`
	Team          string `json:"team"`
	Games         int    `json:"games"`
	Goals         int    `json:"first_shot_goals"`
	Rate          string `json:"rate"`
	OtherExamples int    `json:"unlisted_goal_games"`
}

type shotRow struct {
	TeamID     int64  `json:"team_id"`
	GameID     int64  `json:"game_id"`
	Date       string `json:"date"`
	Team       string `json:"team"`
	OpponentID int64  `json:"opponent_id"`
	Opponent   string `json:"opponent"`
	Period     int    `json:"period"`
	Clock      string `json:"clock"`
	ShooterID  int64  `json:"shooter_id"`
	Goal       bool   `json:"goal"`
}

func newShotRow(e curiosity.ShotEvent) shotRow {
	return shotRow{TeamID: e.TeamID, GameID: e.GameID, Date: optionalDateText(e.Date), Team: e.Team,
		OpponentID: e.OpponentID, Opponent: e.Opponent, Period: e.Period, Clock: e.Clock,
		ShooterID: e.ShooterID, Goal: e.Goal}
}

func teamFirstShotsAnswer(q curiosity.FirstShotQuery, answer curiosity.FirstShotAnswer, page curiosityPage) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("team_first_shots", answer.Version)
	a.addScope(q.Scope)
	addCoverage(&a.header, answer.Coverage)
	a.header.add("game_first_shot_goals", answer.GameFirstShotGoals)
	listed := window(answer.Teams, page)
	addPage(&a.header, answer.Page, page, len(listed))
	a.note("%s", teamFirstShotsDefinition)
	rows := make([]teamFirstShotRow, len(listed))
	var examples []shotRow
	for i, t := range listed {
		shown := t.SourceGames[:min(len(t.SourceGames), teamFirstShotExamples)]
		rows[i] = teamFirstShotRow{Rank: t.Rank, TeamID: t.TeamID, Team: t.Team, Games: t.Games, Goals: t.Goals,
			Rate: rateText(t.Rate), OtherExamples: t.Goals - len(shown)}
		for _, e := range shown {
			examples = append(examples, newShotRow(e))
		}
	}
	if err := a.section("teams", rows); err != nil {
		return nil, err
	}
	return a, a.section("example first-shot goals (earliest first)", examples)
}

func playerFirstShotsTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(playerFirstShotsToolName,
		"First career NHL shots of the players who debuted in a season range (who scored on their first shot), "+
			"with the debut, games played up to the shot and the shot's game, period and clock; counts debuts, "+
			"eligible players, goals and exclusions (before_coverage before 1997-98, shots_incomplete, no_shot_yet).",
		scopeOptions(),
		[]mcp.ToolOption{mcp.WithBoolean(goalsOnlyArg, mcp.Description("List only the players whose first shot was a goal"))},
		pageOptions()),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			var q curiosity.PlayerFirstShotQuery
			var errResult *mcp.CallToolResult
			if q.Scope, errResult = readScope(req); errResult != nil {
				return nil, errResult, nil
			}
			if q.GoalsOnly, errResult = optionalBool(req, goalsOnlyArg); errResult != nil {
				return nil, errResult, nil
			}
			page, errResult := readPage(req)
			if errResult != nil {
				return nil, errResult, nil
			}
			q.Limit = page.storeLimit()
			answer, err := reader.PlayerFirstShots(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := playerFirstShotsAnswer(q, answer, page)
			return a, nil, err
		})}
}

type playerFirstShotRow struct {
	PlayerID    int64  `json:"player_id"`
	Player      string `json:"player"`
	DebutGameID int64  `json:"debut_game_id"`
	DebutDate   string `json:"debut_date"`
	GamesPlayed int    `json:"games_to_first_shot"`
	shotRow
}

func playerFirstShotsAnswer(q curiosity.PlayerFirstShotQuery, answer curiosity.PlayerFirstShotAnswer, page curiosityPage) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("player_first_shots", answer.Version)
	a.addScope(q.Scope)
	a.header.add("latest_debut", dateOrNone(answer.Cutoff))
	a.header.add("debuts", answer.Debuts)
	a.header.add("eligible_players", answer.Eligible)
	a.header.add("first_shot_goals", answer.Goals)
	a.header.add("excluded", exclusionsText(answer.Excluded))
	listed := window(answer.Players, page)
	addPage(&a.header, answer.Page, page, len(listed))
	a.note("%s", playerFirstShotsDefinition)
	rows := make([]playerFirstShotRow, len(listed))
	for i, p := range listed {
		rows[i] = playerFirstShotRow{PlayerID: p.PlayerID, Player: p.Name, DebutGameID: p.DebutGameID,
			DebutDate: optionalDateText(p.DebutDate), GamesPlayed: p.GamesPlayed, shotRow: newShotRow(p.Shot)}
	}
	return a, a.section("first shots", rows)
}

func statLinesTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(statLinesToolName,
		"Games in which one player's box-score line met every condition (e.g. \"goals>=5\", or "+
			"\"points>=4\" and \"hits>=10\"), latest first, with the rarity among eligible player-games and the "+
			"seasons that did not record a stat. Use before_game_id for \"first since\": the latest match before that game.",
		scopeOptions(),
		[]mcp.ToolOption{
			mcp.WithArray(conditionsArg, mcp.Required(), mcp.WithStringItems(), mcp.Description(fmt.Sprintf(
				"1 to %d conditions \"stat>=value\" or \"stat<=value\", all skater or all goalie stats. Skater: %s. Goalie: %s.",
				curiosity.MaxStatConditions, strings.Join(curiosity.StatNames(curiosity.RoleSkater), ", "),
				strings.Join(curiosity.StatNames(curiosity.RoleGoalie), ", ")))),
			mcp.WithString(curiosityPositionArg, mcp.Description(fmt.Sprintf(
				"Skater position: one of %s (F = any forward)", strings.Join(curiosity.Positions, ", ")))),
			mcp.WithNumber(teamIDParam.name, mcp.Description("Only the player's team (NHL team ID)")),
			mcp.WithNumber(opponentIDParam.name, mcp.Description("Only games against this team (NHL team ID)")),
			mcp.WithString(curiosityOutcomeArg, mcp.Description("The player's team's result: win, loss or tie")),
			mcp.WithString(decisionArg, mcp.Description(fmt.Sprintf(
				"Goalie decision (goalie stats only): one of %s", strings.Join(curiosity.GoalieDecisions, ", ")))),
			mcp.WithNumber(beforeGameIDName, mcp.Description("Only games before this game ID (date, then ID)")),
		},
		pageOptions()),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			q, page, errResult := statLineQuery(req)
			if errResult != nil {
				return nil, errResult, nil
			}
			answer, err := reader.StatLines(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := statLinesAnswer(q, answer, page)
			return a, nil, err
		})}
}

func statLineQuery(req mcp.CallToolRequest) (curiosity.StatLineQuery, curiosityPage, *mcp.CallToolResult) {
	var q curiosity.StatLineQuery
	var errResult *mcp.CallToolResult
	if q.Scope, errResult = readScope(req); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.Conditions, errResult = readConditions(req); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.Position, errResult = readUpperString(req, curiosityPositionArg); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.TeamID, _, errResult = optionalFilter[int64](req, teamIDParam); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.OpponentID, _, errResult = optionalFilter[int64](req, opponentIDParam); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	outcome, errResult := readLowerString(req, curiosityOutcomeArg)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.Decision, errResult = readUpperString(req, decisionArg); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.BeforeGameID, _, errResult = optionalFilter[int64](req, beforeGameIDParam); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	page, errResult := readPage(req)
	q.Outcome, q.Limit = curiosity.Result(outcome), page.storeLimit()
	return q, page, errResult
}

// readConditions reads the required conditions array of "stat>=value"
// strings; stats and value bounds are checked by internal/curiosity.
func readConditions(req mcp.CallToolRequest) ([]curiosity.StatCondition, *mcp.CallToolResult) {
	raw, present := argument(req, conditionsArg)
	if !present {
		return nil, mcp.NewToolResultError(conditionsArg + " is required")
	}
	items, isArray := raw.([]any)
	if !isArray {
		return nil, mcp.NewToolResultError(fmt.Sprintf("invalid %s %s: want an array of strings", conditionsArg, formatRaw(raw)))
	}
	conditions := make([]curiosity.StatCondition, len(items))
	for i, item := range items {
		text, isString := item.(string)
		match := conditionPattern.FindStringSubmatch(strings.ToLower(text))
		if !isString || match == nil {
			return nil, mcp.NewToolResultError(fmt.Sprintf(
				"invalid %s[%d] %s: want \"stat>=value\" or \"stat<=value\"", conditionsArg, i, formatRaw(item)))
		}
		value, err := strconv.Atoi(match[3])
		if err != nil {
			return nil, mcp.NewToolResultError(fmt.Sprintf("invalid %s[%d] %s: value out of range", conditionsArg, i, formatRaw(item)))
		}
		conditions[i] = curiosity.StatCondition{Stat: match[1], Op: curiosity.Comparison(match[2]), Value: value}
	}
	return conditions, nil
}

type statLineRow struct {
	PlayerID int64  `json:"player_id"`
	Player   string `json:"player"`
	Position string `json:"position"`
	GameID   int64  `json:"game_id"`
	Date     string `json:"date"`
	Season   int    `json:"season"`
	Team     string `json:"team"`
	Opponent string `json:"opponent"`
	Result   string `json:"result"`
	Score    string `json:"score"`
	Decision string `json:"decision"`
	Line     string `json:"line"`
}

func statLinesAnswer(q curiosity.StatLineQuery, answer curiosity.StatLineAnswer, page curiosityPage) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("stat_lines", answer.Version)
	a.addScope(q.Scope)
	addStatLineFilters(&a.header, q)
	a.header.add("cutoff", dateOrNone(answer.Cutoff))
	a.header.add("searched_seasons", searchedText(answer.SearchedFrom, answer.SearchedTo))
	a.header.add("unsupported_seasons", seasonRanges(answer.UnsupportedSeasons))
	a.header.add("eligible_player_games", answer.EligibleRows)
	a.header.add("matches", answer.Matches)
	a.header.add("rarity", rateText(answer.Rarity))
	listed := window(answer.Lines, page)
	addPage(&a.header, answer.Page, page, len(listed))
	a.note("%s", statLinesDefinition)
	rows := make([]statLineRow, len(listed))
	for i, l := range listed {
		rows[i] = statLineRow{PlayerID: l.PlayerID, Player: l.Name, Position: l.Position, GameID: l.GameID,
			Date: optionalDateText(l.Date), Season: l.Season, Team: l.Team, Opponent: l.Opponent, Result: string(l.Result),
			Score: scoreText(l.TeamScore, l.OppScore), Decision: l.Decision, Line: statLineText(l.Stats)}
	}
	return a, a.section("games", rows)
}

// addStatLineFilters writes the conditions searched and every filter set.
func addStatLineFilters(h *metadataHeader, q curiosity.StatLineQuery) {
	conditions := make([]string, len(q.Conditions))
	for i, c := range q.Conditions {
		conditions[i] = fmt.Sprintf("%s%s%d", c.Stat, c.Op, c.Value)
	}
	h.add(conditionsArg, strings.Join(conditions, statPairSeparator))
	for _, filter := range []struct {
		name  string
		value any
		set   bool
	}{
		{curiosityPositionArg, q.Position, q.Position != ""},
		{teamIDParam.name, q.TeamID, q.TeamID != 0},
		{opponentIDParam.name, q.OpponentID, q.OpponentID != 0},
		{curiosityOutcomeArg, q.Outcome, q.Outcome != ""},
		{decisionArg, q.Decision, q.Decision != ""},
		{beforeGameIDName, q.BeforeGameID, q.BeforeGameID != 0},
	} {
		if filter.set {
			h.add(filter.name, filter.value)
		}
	}
}

// searchedText is the searched season range, or none.
func searchedText(from, to int) string {
	if from == 0 {
		return noneValue
	}
	return fmt.Sprintf("%d-%d", from, to)
}

// statLineText writes a line's stats as "stat=value;..." in display order.
func statLineText(stats map[string]int) string {
	var parts []string
	for _, role := range []curiosity.Role{curiosity.RoleSkater, curiosity.RoleGoalie} {
		for _, name := range curiosity.StatNames(role) {
			if value, ok := stats[name]; ok {
				parts = append(parts, fmt.Sprintf("%s=%d", name, value))
			}
		}
	}
	return strings.Join(parts, statPairSeparator)
}
