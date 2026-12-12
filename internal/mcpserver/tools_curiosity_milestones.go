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
	milestonesToolName         = "get_milestone_games"
	playerMilestonesToolName   = "get_player_milestones"
	upcomingMilestonesToolName = "get_upcoming_milestones"

	milestoneOrderArg = "order"
	// maxUnverifiableListed caps the unverifiable players one answer lists;
	// the header counts them all.
	maxUnverifiableListed = 20
	// seasonListSeparator joins an unverifiable player's failing seasons.
	seasonListSeparator = "|"

	milestoneStatsDoc = "goals, assists, points, games (skaters, steps of 100); goalie_wins (steps of 50), " +
		"goalie_shutouts (steps of 10), goalie_games (steps of 100)"
	milestonesDefinition = "milestone: the game in which a player's career total of the stat in the game type, " +
		"summed over box scores in date order, first reached the value. A player whose box scores do not add up to " +
		"his season totals (any season) is unverifiable: listed apart, never ranked. Games played reconcile poorly " +
		"before the 1980s. Ties share a rank."
	upcomingDefinition = "upcoming: verified players the NHL lists as active whose career total " +
		"is within margin of the next multiple of the stat's step; ranked by what remains."
)

var (
	milestoneValueParam  = intArg{name: "value", min: minimumPositiveInteger, max: maxExactJSONInteger}
	milestoneMarginParam = intArg{name: "margin", min: minimumPositiveInteger, max: maxExactJSONInteger}
	milestonePlayerParam = intArg{name: playerIDArg, min: minimumPositiveInteger, max: maxExactJSONInteger}
)

// milestoneOptions are the game type and stat arguments.
func milestoneOptions() []mcp.ToolOption {
	return []mcp.ToolOption{
		mcp.WithString(curiosityGameTypeArg, mcp.Description(curiosityGameTypeDoc)),
		mcp.WithString(curiosityStatArg, mcp.Required(), mcp.Description(milestoneStatsDoc)),
	}
}

func milestonesTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(milestonesToolName,
		"Who reached a career milestone (e.g. 500 goals, 1000 points, 400 goalie wins) and in which game, ranked "+
			"earliest, fastest (fewest games), youngest or oldest, with the game, opponent, games played and age; "+
			"lists the players whose box scores cannot be verified against their season totals apart.",
		milestoneOptions(),
		[]mcp.ToolOption{
			mcp.WithNumber(milestoneValueParam.name, mcp.Required(), mcp.Description("The milestone, a multiple of the stat's step")),
			mcp.WithString(milestoneOrderArg, mcp.Description("earliest (default), fastest, youngest or oldest")),
		},
		pageOptions()),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			q, page, errResult := milestoneQuery(req)
			if errResult != nil {
				return nil, errResult, nil
			}
			answer, err := reader.Milestones(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := milestonesAnswer(q, answer, page)
			return a, nil, err
		})}
}

func milestoneQuery(req mcp.CallToolRequest) (curiosity.MilestoneQuery, curiosityPage, *mcp.CallToolResult) {
	var q curiosity.MilestoneQuery
	var errResult *mcp.CallToolResult
	if q.GameType, errResult = readGameType(req); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	stat, errResult := readLowerString(req, curiosityStatArg)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	value, errResult := requireInt[int32](req, milestoneValueParam)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	order, errResult := readLowerString(req, milestoneOrderArg)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	page, errResult := readPage(req)
	q.Stat, q.Value, q.Order, q.Limit = curiosity.MilestoneStat(stat), int(value), curiosity.MilestoneOrder(order), page.storeLimit()
	return q, page, errResult
}

type milestoneRow struct {
	Rank        int    `json:"rank"`
	PlayerID    int64  `json:"player_id"`
	Player      string `json:"player"`
	Value       int    `json:"value"`
	GameID      int64  `json:"game_id"`
	Date        string `json:"date"`
	Season      int    `json:"season"`
	Team        string `json:"team"`
	Opponent    string `json:"opponent"`
	InGame      int    `json:"in_game"`
	Total       int    `json:"total_after"`
	GamesPlayed int    `json:"games_played"`
	Age         string `json:"age"`
}

func newMilestoneRow(m curiosity.Milestone) milestoneRow {
	return milestoneRow{Rank: m.Rank, PlayerID: m.PlayerID, Player: m.Name, Value: m.Value, GameID: m.GameID,
		Date: optionalDateText(m.Date), Season: m.Season, Team: m.Team, Opponent: m.Opponent, InGame: m.InGame,
		Total: m.Total, GamesPlayed: m.GamesPlayed, Age: ageText(m)}
}

// ageText is "23y 145d", empty without a birth date.
func ageText(m curiosity.Milestone) string {
	if m.AgeDays < 0 {
		return ""
	}
	return fmt.Sprintf("%dy %dd", m.AgeYears, m.AgeRemainderDays)
}

type unverifiableRow struct {
	PlayerID int64  `json:"player_id"`
	Player   string `json:"player"`
	Reason   string `json:"reason"`
	Seasons  string `json:"failing_seasons"`
}

func unverifiableRows(list []curiosity.Unverifiable) []unverifiableRow {
	list = list[:min(len(list), maxUnverifiableListed)]
	rows := make([]unverifiableRow, len(list))
	for i, u := range list {
		rows[i] = unverifiableRow{PlayerID: u.PlayerID, Player: u.Name, Reason: u.Reason,
			Seasons: joinSeasons(u.Seasons)}
	}
	return rows
}

func milestonesAnswer(q curiosity.MilestoneQuery, answer curiosity.MilestoneAnswer, page curiosityPage) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("milestones", answer.Version)
	a.header.add("game_type", q.GameType)
	a.header.add(curiosityStatArg, q.Stat)
	a.header.add(milestoneValueParam.name, q.Value)
	a.header.add(milestoneOrderArg, cmp.Or(q.Order, curiosity.OrderEarliest))
	a.header.add("cutoff", dateOrNone(answer.Cutoff))
	listed := window(answer.Milestones, page)
	addPage(&a.header, answer.Page, page, len(listed))
	a.header.add("no_birth_date", answer.NoBirthDate)
	a.header.add("unverifiable_total", answer.UnverifiableTotal)
	a.note("%s", milestonesDefinition)
	rows := make([]milestoneRow, len(listed))
	for i, m := range listed {
		rows[i] = newMilestoneRow(m)
	}
	if err := a.section("milestone games", rows); err != nil {
		return nil, err
	}
	return a, a.section(fmt.Sprintf("unverifiable players (first %d)", maxUnverifiableListed),
		unverifiableRows(answer.Unverifiable))
}

func playerMilestonesTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(playerMilestonesToolName,
		"Every career milestone of one player for a stat (e.g. his 100th, 200th... goal) with the game, opponent, "+
			"games played and age, and whether his box scores reconcile with his season totals.",
		milestoneOptions(),
		[]mcp.ToolOption{mcp.WithNumber(milestonePlayerParam.name, mcp.Required(), mcp.Description("NHL player ID"))}),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			var q curiosity.PlayerMilestoneQuery
			var errResult *mcp.CallToolResult
			if q.GameType, errResult = readGameType(req); errResult != nil {
				return nil, errResult, nil
			}
			stat, errResult := readLowerString(req, curiosityStatArg)
			if errResult != nil {
				return nil, errResult, nil
			}
			if q.PlayerID, errResult = requireInt[int64](req, milestonePlayerParam); errResult != nil {
				return nil, errResult, nil
			}
			q.Stat = curiosity.MilestoneStat(stat)
			answer, err := reader.PlayerMilestones(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := playerMilestonesAnswer(q, answer)
			return a, nil, err
		})}
}

func playerMilestonesAnswer(q curiosity.PlayerMilestoneQuery, answer curiosity.PlayerMilestoneAnswer) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("player_milestones", answer.Version)
	a.header.add("game_type", q.GameType)
	a.header.add(curiosityStatArg, q.Stat)
	a.header.add(playerIDArg, answer.PlayerID)
	a.header.add("player", answer.Name)
	a.header.add("cutoff", dateOrNone(answer.Cutoff))
	a.header.add("verified", answer.Verified)
	a.note("%s", milestonesDefinition)
	if u := answer.Unverifiable; u != nil {
		a.note("warning: unverifiable (%s) in seasons %s: the milestones may sit in the wrong game",
			u.Reason, joinSeasons(u.Seasons))
	}
	rows := make([]milestoneRow, len(answer.Milestones))
	for i, m := range answer.Milestones {
		rows[i] = newMilestoneRow(m)
	}
	return a, a.section("milestones", rows)
}

// joinSeasons joins season IDs with seasonListSeparator.
func joinSeasons(seasons []int) string {
	parts := make([]string, len(seasons))
	for i, s := range seasons {
		parts[i] = strconv.Itoa(s)
	}
	return strings.Join(parts, seasonListSeparator)
}

func upcomingMilestonesTool(reader CuriosityReader) server.ServerTool {
	return server.ServerTool{Tool: newCuriosityTool(upcomingMilestonesToolName,
		"Active players closest to their next career milestone of a stat (e.g. within 10 goals of the next "+
			"multiple of 100), with their total, the milestone, what remains and their last game.",
		milestoneOptions(),
		[]mcp.ToolOption{mcp.WithNumber(milestoneMarginParam.name, mcp.Required(),
			mcp.Description("Largest number remaining, 1 to the stat's step"))},
		pageOptions()),
		Handler: curiosityHandler(func(ctx context.Context, req mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error) {
			q, page, errResult := upcomingQuery(req)
			if errResult != nil {
				return nil, errResult, nil
			}
			answer, err := reader.UpcomingMilestones(ctx, q)
			if err != nil {
				return nil, nil, err
			}
			a, err := upcomingAnswer(q, answer, page)
			return a, nil, err
		})}
}

func upcomingQuery(req mcp.CallToolRequest) (curiosity.UpcomingQuery, curiosityPage, *mcp.CallToolResult) {
	var q curiosity.UpcomingQuery
	var errResult *mcp.CallToolResult
	if q.GameType, errResult = readGameType(req); errResult != nil {
		return q, curiosityPage{}, errResult
	}
	stat, errResult := readLowerString(req, curiosityStatArg)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	margin, errResult := requireInt[int32](req, milestoneMarginParam)
	if errResult != nil {
		return q, curiosityPage{}, errResult
	}
	page, errResult := readPage(req)
	q.Stat, q.Margin, q.Limit = curiosity.MilestoneStat(stat), int(margin), page.storeLimit()
	return q, page, errResult
}

type upcomingRow struct {
	Rank         int    `json:"rank"`
	PlayerID     int64  `json:"player_id"`
	Player       string `json:"player"`
	Total        int    `json:"total"`
	Next         int    `json:"next"`
	Remaining    int    `json:"remaining"`
	GamesPlayed  int    `json:"games_played"`
	LastGameDate string `json:"last_game_date"`
}

func upcomingAnswer(q curiosity.UpcomingQuery, answer curiosity.UpcomingAnswer, page curiosityPage) (*curiosityAnswer, error) {
	a := newCuriosityAnswer("upcoming_milestones", answer.Version)
	a.header.add("game_type", q.GameType)
	a.header.add(curiosityStatArg, q.Stat)
	a.header.add(milestoneMarginParam.name, q.Margin)
	a.header.add("cutoff", dateOrNone(answer.Cutoff))
	listed := window(answer.Players, page)
	addPage(&a.header, answer.Page, page, len(listed))
	a.header.add("unverifiable_total", answer.UnverifiableTotal)
	a.note("%s", upcomingDefinition)
	rows := make([]upcomingRow, len(listed))
	for i, p := range listed {
		rows[i] = upcomingRow{Rank: p.Rank, PlayerID: p.PlayerID, Player: p.Name, Total: p.Total, Next: p.Next,
			Remaining: p.Remaining, GamesPlayed: p.GamesPlayed, LastGameDate: optionalDateText(p.LastGameDate)}
	}
	if err := a.section("players", rows); err != nil {
		return nil, err
	}
	return a, a.section(fmt.Sprintf("unverifiable players (first %d)", maxUnverifiableListed),
		unverifiableRows(answer.Unverifiable))
}
