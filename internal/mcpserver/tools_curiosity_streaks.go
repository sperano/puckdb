package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/curiosity"
)

const (
	comebacksToolName     = "get_comebacks"
	teamStreaksToolName   = "get_team_streaks"
	playerStreaksToolName = "get_player_streaks"

	comebackEnteringPeriodArg = "entering_period"
	includeOpenArg            = "include_open"
	// teamIDSeparator joins a streak's clubs in one CSV cell.
	teamIDSeparator = "|"

	comebacksDefinition = "comeback: a team trailed by at least min_deficit after a timed goal " +
		"(or entering entering_period) and still won (outcome=win, decision REG/OT/SO) or took a standings point " +
		"(outcome=point); running score from play-by-play goal events, which must add up to the final score. " +
		"Ranked by deficit, then the earlier deficit; ties share a rank."
	teamStreaksDefinition = "team streak: consecutive final games of one team in one season and game type, each " +
		"a win (wins), a standings point (points; a win or tie, or in the regular season an OT loss from 1999-2000 " +
		"and a shootout loss; no playoff loss earns one), " +
		"a regulation loss (regulation_losses) or no win (winless). Active streaks reach the team's last game of " +
		"a season still open: their length is a lower bound."
	playerStreaksDefinition = "player streak: consecutive games a skater appeared in (box-score row) in one season " +
		"and game type, each with at least one point/goal/assist; a missed club game neither extends nor ends it. " +
		"Censored: a club game in or next to it has no box score. Active: reaches his last game of an open season. " +
		"Only streaks of 2+ games are stored."
)

var (
	comebackDeficitParam = intArg{name: "min_deficit", min: minimumPositiveInteger, max: curiosity.MaxComebackDeficit}
	comebackPeriodParam  = intArg{name: comebackEnteringPeriodArg, min: minimumPositiveInteger, max: maxExactJSONInteger}
)

func comebacksTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(comebacksToolName,
		"Historical comebacks: games a team won (or took a point from) after trailing by min_deficit or more, "+
			"with the game, deficit and its period/clock. Coverage from play-by-play goals: every regular season, "+
			"playoffs mostly unsupported (no play by play). Answers state cutoff, excluded games by reason and unsupported seasons.",
		scopeOptions(),
		[]mcp.ToolOption{
			mcp.WithNumber(comebackDeficitParam.name, mcp.Required(), mcp.Description(fmt.Sprintf(
				"Smallest deficit overcome, 1 to %d", curiosity.MaxComebackDeficit))),
			mcp.WithNumber(comebackEnteringPeriodArg, mcp.Description(
				"Measure the deficit entering this period (2 = after the 1st, 3 = after the 2nd, 4 = entering overtime) "+
					"instead of the largest deficit of the game")),
			mcp.WithString(curiosityOutcomeArg, mcp.Description("win (default) or point")),
			mcp.WithNumber(teamIDParam.name, mcp.Description("Only this team's comebacks (NHL team ID)")),
		},
		pageOptions()),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			q, page, errResult := comebackQuery(req)
			if errResult != nil {
				return nil, errResult, nil
			}
			answer, err := reader.Comebacks(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := comebacksAnswer(q, answer, page)
			return a, nil, err
		})}
}

func comebackQuery(req mcp.CallToolRequest) (curiosity.ComebackQuery, curiosityPage, *mcp.CallToolResult) {
	var q curiosity.ComebackQuery
	var errResult *mcp.CallToolResult
	if q.Scope, errResult = readScope(req); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	deficit, errResult := requireInt[int32](req, comebackDeficitParam)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	period, _, errResult := optionalInt[int32](req, comebackPeriodParam)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	outcome, errResult := readLowerString(req, curiosityOutcomeArg)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.TeamID, _, errResult = optionalFilter[int64](req, teamIDParam); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	page, errResult := readPage(req)
	q.MinDeficit, q.EnteringPeriod, q.Outcome, q.Limit = int(deficit), int(period), curiosity.ComebackOutcome(outcome), page.storeLimit()
	return q, page, errResult
}

type comebackRow struct {
	Rank          int    `json:"rank"`
	GameID        int64  `json:"game_id"`
	Date          string `json:"date"`
	Season        int    `json:"season"`
	TeamID        int64  `json:"team_id"`
	Team          string `json:"team"`
	OpponentID    int64  `json:"opponent_id"`
	Opponent      string `json:"opponent"`
	Deficit       int    `json:"deficit"`
	DeficitPeriod int    `json:"deficit_period"`
	DeficitClock  string `json:"deficit_clock"`
	Result        string `json:"result"`
	Decision      string `json:"decision"`
	Score         string `json:"score"`
}

func comebacksAnswer(q curiosity.ComebackQuery, answer curiosity.ComebackAnswer, page curiosityPage) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("comebacks", answer.Version)
	a.addScope(q.Scope)
	a.header.add("min_deficit", q.MinDeficit)
	a.header.add(curiosityOutcomeArg, cmp.Or(q.Outcome, curiosity.ComebackWin))
	if q.EnteringPeriod != 0 {
		a.header.add(comebackEnteringPeriodArg, q.EnteringPeriod)
	}
	addCoverage(&a.header, answer.Coverage)
	listed := window(answer.Comebacks, page)
	addPage(&a.header, answer.Page, page, len(listed))
	a.note("%s", comebacksDefinition)
	rows := make([]comebackRow, len(listed))
	for i, c := range listed {
		rows[i] = comebackRow{Rank: c.Rank, GameID: c.GameID, Date: optionalDateText(c.Date), Season: c.Season,
			TeamID: c.TeamID, Team: c.Team, OpponentID: c.OpponentID, Opponent: c.Opponent,
			Deficit: c.Deficit, DeficitPeriod: c.DeficitPeriod, DeficitClock: c.DeficitClock,
			Result: string(c.Result), Decision: string(c.Decision), Score: scoreText(c.TeamScore, c.OpponentScore)}
	}
	return a, a.section("comebacks", rows)
}

func teamStreaksTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(teamStreaksToolName,
		"Longest team streaks (wins, points, regulation_losses, winless) within single seasons, with first and last "+
			"games. Streaks still running at the cutoff are left out (counted) unless include_open.",
		scopeOptions(),
		[]mcp.ToolOption{
			mcp.WithString(curiosityKindArg, mcp.Required(), mcp.Description("wins, points, regulation_losses or winless")),
			mcp.WithNumber(teamIDParam.name, mcp.Description("Only this team's streaks (NHL team ID)")),
			mcp.WithBoolean(includeOpenArg, mcp.Description("Also list active streaks (length a lower bound)")),
		},
		pageOptions()),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			q, page, errResult := teamStreakQuery(req)
			if errResult != nil {
				return nil, errResult, nil
			}
			answer, err := reader.TeamStreaks(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := teamStreaksAnswer(q, answer, page)
			return a, nil, err
		})}
}

func teamStreakQuery(req mcp.CallToolRequest) (curiosity.TeamStreakQuery, curiosityPage, *mcp.CallToolResult) {
	var q curiosity.TeamStreakQuery
	var errResult *mcp.CallToolResult
	if q.Scope, errResult = readScope(req); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	kind, errResult := readLowerString(req, curiosityKindArg)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.TeamID, _, errResult = optionalFilter[int64](req, teamIDParam); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.IncludeActive, errResult = optionalBool(req, includeOpenArg); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	page, errResult := readPage(req)
	q.Kind, q.Limit = curiosity.TeamStreakKind(kind), page.storeLimit()
	return q, page, errResult
}

type teamStreakRow struct {
	Rank        int    `json:"rank"`
	TeamID      int64  `json:"team_id"`
	Team        string `json:"team"`
	Season      int    `json:"season"`
	Games       int    `json:"games"`
	StartDate   string `json:"start_date"`
	EndDate     string `json:"end_date"`
	StartGameID int64  `json:"start_game_id"`
	EndGameID   int64  `json:"end_game_id"`
	Active      bool   `json:"active"`
}

func teamStreaksAnswer(q curiosity.TeamStreakQuery, answer curiosity.TeamStreakAnswer, page curiosityPage) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("team_streaks", answer.Version)
	a.addScope(q.Scope)
	a.header.add(curiosityKindArg, q.Kind)
	addCoverage(&a.header, answer.Coverage)
	listed := window(answer.Streaks, page)
	addPage(&a.header, answer.Page, page, len(listed))
	a.header.add("active_left_out", answer.ActiveLeftOut)
	a.note("%s", teamStreaksDefinition)
	rows := make([]teamStreakRow, len(listed))
	for i, s := range listed {
		rows[i] = teamStreakRow{Rank: s.Rank, TeamID: s.TeamID, Team: s.Team, Season: s.Season, Games: s.Games,
			StartDate: optionalDateText(s.StartDate), EndDate: optionalDateText(s.EndDate),
			StartGameID: s.StartGameID, EndGameID: s.EndGameID, Active: s.Active}
	}
	return a, a.section("streaks", rows)
}

func playerStreaksTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(playerStreaksToolName,
		"Longest skater point, goal or assist streaks within single seasons, from stored builds refreshed after imports, "+
			"with first and last games and the stat total. Reports seasons not built or built before the latest import "+
			"(stale) instead of reading them as no streak. Censored and active streaks are left out (counted) unless include_open.",
		scopeOptions(),
		[]mcp.ToolOption{
			mcp.WithString(curiosityKindArg, mcp.Required(), mcp.Description("points, goals or assists")),
			mcp.WithNumber(playerIDParam.name, mcp.Description("Only this player's streaks (NHL player ID)")),
			mcp.WithString(curiosityPositionArg, mcp.Description(fmt.Sprintf(
				"Position at the streak's first game: one of %s (F = any forward)", strings.Join(curiosity.Positions, ", ")))),
			mcp.WithNumber(teamIDParam.name, mcp.Description("Only streaks with this club (NHL team ID)")),
			mcp.WithBoolean(includeOpenArg, mcp.Description("Also list censored and active streaks")),
		},
		pageOptions()),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			q, page, errResult := playerStreakQuery(req)
			if errResult != nil {
				return nil, errResult, nil
			}
			answer, err := reader.PlayerStreaks(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := playerStreaksAnswer(q, answer, page)
			return a, nil, err
		})}
}

func playerStreakQuery(req mcp.CallToolRequest) (curiosity.PlayerStreakQuery, curiosityPage, *mcp.CallToolResult) {
	var q curiosity.PlayerStreakQuery
	var errResult *mcp.CallToolResult
	if q.Scope, errResult = readScope(req); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	kind, errResult := readLowerString(req, curiosityKindArg)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.PlayerID, _, errResult = optionalFilter[int64](req, playerIDParam); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.Position, errResult = readUpperString(req, curiosityPositionArg); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.TeamID, _, errResult = optionalFilter[int64](req, teamIDParam); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	if q.IncludeOpen, errResult = optionalBool(req, includeOpenArg); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	page, errResult := readPage(req)
	q.Kind, q.Limit = curiosity.StreakKind(kind), page.storeLimit()
	return q, page, errResult
}

type playerStreakRow struct {
	Rank        int    `json:"rank"`
	PlayerID    int64  `json:"player_id"`
	Player      string `json:"player"`
	Position    string `json:"position"`
	Season      int    `json:"season"`
	Games       int    `json:"games"`
	StatTotal   int    `json:"stat_total"`
	StartDate   string `json:"start_date"`
	EndDate     string `json:"end_date"`
	StartGameID int64  `json:"start_game_id"`
	EndGameID   int64  `json:"end_game_id"`
	TeamIDs     string `json:"team_ids"`
	Censored    bool   `json:"censored"`
	Active      bool   `json:"active"`
}

func playerStreaksAnswer(q curiosity.PlayerStreakQuery, answer curiosity.PlayerStreakAnswer, page curiosityPage) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("player_streaks", answer.Version)
	a.addScope(q.Scope)
	a.header.add(curiosityKindArg, q.Kind)
	addCoverage(&a.header, answer.Coverage)
	a.header.add("unbuilt_seasons", seasonRanges(answer.Unbuilt))
	a.header.add("stale_seasons", seasonRanges(answer.Stale))
	listed := window(answer.Streaks, page)
	addPage(&a.header, answer.Page, page, len(listed))
	a.header.add("open_left_out", answer.OpenLeftOut)
	a.note("%s", playerStreaksDefinition)
	if len(answer.Unbuilt) > 0 {
		a.note("warning: no streak build of seasons %s: they are not counted, which does not mean no streak",
			seasonRanges(answer.Unbuilt))
	}
	if len(answer.Stale) > 0 {
		a.note("warning: the streaks of seasons %s were built before the latest import and may be out of date",
			seasonRanges(answer.Stale))
	}
	rows := make([]playerStreakRow, len(listed))
	for i, s := range listed {
		rows[i] = playerStreakRow{Rank: s.Rank, PlayerID: s.PlayerID, Player: s.Name, Position: s.Position,
			Season: s.Season, Games: s.Games, StatTotal: s.StatTotal,
			StartDate: optionalDateText(s.StartDate), EndDate: optionalDateText(s.EndDate),
			StartGameID: s.StartGameID, EndGameID: s.EndGameID, TeamIDs: joinTeamIDs(s.TeamIDs),
			Censored: s.Censored, Active: s.Active}
	}
	return a, a.section("streaks", rows)
}

// joinTeamIDs joins team IDs with teamIDSeparator.
func joinTeamIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, teamIDSeparator)
}
