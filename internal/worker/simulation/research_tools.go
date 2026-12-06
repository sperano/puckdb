package simulation

import (
	"fmt"
	"strings"

	"github.com/sperano/puckdb/internal/llm"
)

// Research tool names (wiki puckdb/simulation.md > "Research tools"). Read
// only: none changes the pool. They are offered, after the phase's action
// tools, only in a pool created with researchTools: true. Each name is at
// edit distance > MaxToolNameEditDistance from every other tool name
// (TestToolNames_AreDistinctEnoughForFuzzyMatching).
const (
	ToolSearchPlayer      = "search_player"
	ToolPlayerGameLog     = "player_game_log"
	ToolPlayerStatsToDate = "player_stats_to_date"
	ToolTeamSchedule      = "team_schedule"
	ToolStandingsAsOf     = "standings_as_of"
	ToolFreeAgents        = "free_agents"
	ToolPriorSeasonStats  = "prior_season_stats"
)

// Research call budget: a turn of a pool with research tools may make at
// most MaxResearchCallsPerTurn research calls, on top of its usual action
// rounds. The agent loop's round cap grows by the same number, and the
// rounds holding an action call stay capped at the phase's usual cap
// (turnBudget), so research never eats into the action budget.
const MaxResearchCallsPerTurn = 8

// MaxResearchResultBytes caps one research result's JSON. Rows are dropped
// from the end until the result fits; the result then says how many.
const MaxResearchResultBytes = 8000

// Argument bounds and defaults, one set per argument.
const (
	minSearchNameRunes = 3
	maxSearchNameRunes = 50
	defaultSearchRows  = 10
	maxSearchRows      = 10
	// searchMaxNameMatches bounds the name matches one search ranks (each
	// costs a lookup of the player's latest game): a vaguer name is
	// refused, never truncated, so the most recently active always come
	// first.
	searchMaxNameMatches = 1000

	defaultGameLogGames = 10
	maxGameLogGames     = 20

	maxStatsPlayers   = 10
	defaultRecentDays = 14
	maxRecentDays     = 60

	defaultScheduleGames = 5
	maxScheduleGames     = 15

	defaultFreeAgentRows = 15
	maxFreeAgentRows     = 25
	maxFreeAgentOffset   = 500
	maxFreeAgentNameRune = 50

	defaultPriorSeasons = 3
	maxPriorSeasons     = 5
)

// Research argument structs. Optional integers are pointers so a missing
// field is told apart from 0, which may be out of bounds; the JSON decoder
// rejects a fraction, an exponent form, a string or an overflow for an
// integer field, and researchArgs.validate checks each bound before any
// narrowing.

type SearchPlayerArgs struct {
	Name  string `json:"name"`
	Limit *int64 `json:"limit,omitempty"`
}

type PlayerGameLogArgs struct {
	PlayerID int64  `json:"player_id"`
	Games    *int64 `json:"games,omitempty"`
}

type PlayerStatsToDateArgs struct {
	PlayerIDs  []int64 `json:"player_ids"`
	RecentDays *int64  `json:"recent_days,omitempty"`
}

type TeamScheduleArgs struct {
	TeamID    int64  `json:"team_id"`
	PastGames *int64 `json:"past_games,omitempty"`
	NextGames *int64 `json:"next_games,omitempty"`
}

type StandingsAsOfArgs struct{}

type FreeAgentsArgs struct {
	Position   string  `json:"position"`
	Name       *string `json:"name,omitempty"`
	SortBy     *string `json:"sort_by,omitempty"`
	Window     *string `json:"window,omitempty"`
	RecentDays *int64  `json:"recent_days,omitempty"`
	Limit      *int64  `json:"limit,omitempty"`
	Offset     *int64  `json:"offset,omitempty"`
}

type PriorSeasonStatsArgs struct {
	PlayerID int64  `json:"player_id"`
	Seasons  *int64 `json:"seasons,omitempty"`
}

func (SearchPlayerArgs) ToolName() string      { return ToolSearchPlayer }
func (PlayerGameLogArgs) ToolName() string     { return ToolPlayerGameLog }
func (PlayerStatsToDateArgs) ToolName() string { return ToolPlayerStatsToDate }
func (TeamScheduleArgs) ToolName() string      { return ToolTeamSchedule }
func (StandingsAsOfArgs) ToolName() string     { return ToolStandingsAsOf }
func (FreeAgentsArgs) ToolName() string        { return ToolFreeAgents }
func (PriorSeasonStatsArgs) ToolName() string  { return ToolPriorSeasonStats }

// researchAction marks the read-only research tools' arguments, so an
// executor tells them from the action tools with one type assertion.
type researchAction interface {
	Action
	research()
}

func (SearchPlayerArgs) research()      {}
func (PlayerGameLogArgs) research()     {}
func (PlayerStatsToDateArgs) research() {}
func (TeamScheduleArgs) research()      {}
func (StandingsAsOfArgs) research()     {}
func (FreeAgentsArgs) research()        {}
func (PriorSeasonStatsArgs) research()  {}

// asOfNote is the horizon sentence every research tool description ends
// with: the as-of date is the turn's, never an argument.
const asOfNote = "Only games before today's sim date are visible (today's games have not been played yet)."

var searchPlayerSchema = fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "name": {"type": "string", "minLength": %d, "maxLength": %d, "description": "Part of the player's name, e.g. \"mcdavid\" or \"connor mc\"."},
    "limit": {"type": "integer", "minimum": 1, "maximum": %d, "description": "Rows to return (default %d)."}
  },
  "required": ["name"]
}`, minSearchNameRunes, maxSearchNameRunes, maxSearchRows, defaultSearchRows)

var playerGameLogSchema = fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "player_id": {"type": "integer", "description": "NHL player ID."},
    "games": {"type": "integer", "minimum": 1, "maximum": %d, "description": "Most recent games to return (default %d)."}
  },
  "required": ["player_id"]
}`, maxGameLogGames, defaultGameLogGames)

var playerStatsToDateSchema = fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "player_ids": {"type": "array", "items": {"type": "integer"}, "minItems": 1, "maxItems": %d, "description": "NHL player IDs."},
    "recent_days": {"type": "integer", "minimum": 1, "maximum": %d, "description": "Length of the recent window, in days before today (default %d)."}
  },
  "required": ["player_ids"]
}`, maxStatsPlayers, maxRecentDays, defaultRecentDays)

var teamScheduleSchema = fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "team_id": {"type": "integer", "description": "NHL team ID (search_player and standings_as_of show them)."},
    "past_games": {"type": "integer", "minimum": 0, "maximum": %[1]d, "description": "Most recent played games, with scores (default %[2]d)."},
    "next_games": {"type": "integer", "minimum": 0, "maximum": %[1]d, "description": "Next scheduled games from today on, dates and opponents only (default %[2]d)."}
  },
  "required": ["team_id"]
}`, maxScheduleGames, defaultScheduleGames)

const standingsAsOfSchema = `{
  "type": "object",
  "properties": {},
  "required": []
}`

var freeAgentsSchema = fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "position": {"type": "string", "enum": ["C", "LW", "RW", "D", "F", "SKATER", "G"], "description": "F = any forward, SKATER = any skater."},
    "name": {"type": "string", "maxLength": %d, "description": "Optional part of the player's name."},
    "sort_by": {"type": "string", "enum": [%s], "description": "Skaters: points (default), goals, assists, ppp, sog, pim, plus_minus, games. Goalies: wins (default), gaa, save_pct, goals_against, games."},
    "window": {"type": "string", "enum": ["season", "recent"], "description": "Sort on season-to-date (default) or recent-window stats."},
    "recent_days": {"type": "integer", "minimum": 1, "maximum": %d, "description": "Length of the recent window, in days before today (default %d)."},
    "limit": {"type": "integer", "minimum": 1, "maximum": %d, "description": "Rows to return (default %d)."},
    "offset": {"type": "integer", "minimum": 0, "maximum": %d, "description": "Rows to skip, for paging (default 0)."}
  },
  "required": ["position"]
}`, maxFreeAgentNameRune, quotedList(allFreeAgentSorts()), maxRecentDays, defaultRecentDays,
	maxFreeAgentRows, defaultFreeAgentRows, maxFreeAgentOffset)

var priorSeasonStatsSchema = fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "player_id": {"type": "integer", "description": "NHL player ID."},
    "seasons": {"type": "integer", "minimum": 1, "maximum": %d, "description": "Seasons before the replayed one, newest first (default %d)."}
  },
  "required": ["player_id"]
}`, maxPriorSeasons, defaultPriorSeasons)

// quotedList renders names as a JSON string list body: "a", "b".
func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = `"` + n + `"`
	}
	return strings.Join(quoted, ", ")
}

// researchTools returns the research tool definitions in their
// cache-stable order. withFreeAgents is false in the draft, whose prompt
// already lists the available pool.
func researchTools(withFreeAgents bool) []llm.Tool {
	tools := []llm.Tool{
		makeTool(ToolSearchPlayer, "Find players by name: ID, position, current team, date of the last game, and whether you can get them. "+asOfNote, searchPlayerSchema),
		makeTool(ToolPlayerGameLog, "A player's games this season, newest first, with the box score of each. "+asOfNote, playerGameLogSchema),
		makeTool(ToolPlayerStatsToDate, "Season-to-date totals of up to 10 players, and the same over a recent window. "+asOfNote, playerStatsToDateSchema),
		makeTool(ToolTeamSchedule, "A team's recent results (scores) and its next scheduled games (dates and opponents, no results). "+asOfNote, teamScheduleSchema),
		makeTool(ToolStandingsAsOf, "NHL standings after the last day before today. "+asOfNote, standingsAsOfSchema),
	}
	if withFreeAgents {
		tools = append(tools, makeTool(ToolFreeAgents, "Search and sort every free agent you can add_player today, beyond the ones in your context. "+asOfNote, freeAgentsSchema))
	}
	return append(tools, makeTool(ToolPriorSeasonStats, "A player's regular-season totals of the seasons before this one.", priorSeasonStatsSchema))
}

// withResearchTools appends the research tools to a phase's tool list and
// moves the cache boundary to the new last tool. tools is not modified.
func withResearchTools(tools []llm.Tool, withFreeAgents bool) []llm.Tool {
	out := make([]llm.Tool, 0, len(tools)+len(researchTools(withFreeAgents)))
	for _, t := range tools {
		t.Cacheable = false
		out = append(out, t)
	}
	return markCacheBoundary(append(out, researchTools(withFreeAgents)...))
}

// IsResearchTool reports whether name is a research tool's (also read
// by the strategy lab report, internal/simreport).
func IsResearchTool(name string) bool {
	switch name {
	case ToolSearchPlayer, ToolPlayerGameLog, ToolPlayerStatsToDate, ToolTeamSchedule,
		ToolStandingsAsOf, ToolFreeAgents, ToolPriorSeasonStats:
		return true
	}
	return false
}

// parseResearchAction decodes a research tool call with unmarshal (strict
// or lenient); ok is false for a name that is no research tool.
// standings_as_of takes no argument, so empty arguments read as {}.
func parseResearchAction(call llm.ToolCall, unmarshal func(llm.ToolCall) (Action, error)) (Action, bool, error) {
	switch call.Function.Name {
	case ToolSearchPlayer, ToolPlayerGameLog, ToolPlayerStatsToDate, ToolTeamSchedule,
		ToolFreeAgents, ToolPriorSeasonStats:
		act, err := unmarshal(call)
		return act, true, err
	case ToolStandingsAsOf:
		if strings.TrimSpace(call.Function.Arguments) == "" {
			call.Function.Arguments = "{}"
		}
		act, err := unmarshal(call)
		return act, true, err
	default:
		return nil, false, nil
	}
}

// strictResearchArgs is ParseArgs for the research tools, boxed.
func strictResearchArgs(call llm.ToolCall) (Action, error) {
	switch call.Function.Name {
	case ToolSearchPlayer:
		return boxArgs(ParseArgs[SearchPlayerArgs](call))
	case ToolPlayerGameLog:
		return boxArgs(ParseArgs[PlayerGameLogArgs](call))
	case ToolPlayerStatsToDate:
		return boxArgs(ParseArgs[PlayerStatsToDateArgs](call))
	case ToolTeamSchedule:
		return boxArgs(ParseArgs[TeamScheduleArgs](call))
	case ToolStandingsAsOf:
		return boxArgs(ParseArgs[StandingsAsOfArgs](call))
	case ToolFreeAgents:
		return boxArgs(ParseArgs[FreeAgentsArgs](call))
	case ToolPriorSeasonStats:
		return boxArgs(ParseArgs[PriorSeasonStatsArgs](call))
	default:
		return nil, fmt.Errorf("simulation: unknown tool %q", call.Function.Name)
	}
}

// lenientResearchArgs is parseLenientAction for the research tools.
func lenientResearchArgs(call llm.ToolCall) (Action, error) {
	switch call.Function.Name {
	case ToolSearchPlayer:
		return parseLenientAction[SearchPlayerArgs](call, LenientUnmarshalJSON)
	case ToolPlayerGameLog:
		return parseLenientAction[PlayerGameLogArgs](call, LenientUnmarshalJSON)
	case ToolPlayerStatsToDate:
		return parseLenientAction[PlayerStatsToDateArgs](call, LenientUnmarshalJSON)
	case ToolTeamSchedule:
		return parseLenientAction[TeamScheduleArgs](call, LenientUnmarshalJSON)
	case ToolStandingsAsOf:
		return parseLenientAction[StandingsAsOfArgs](call, LenientUnmarshalJSON)
	case ToolFreeAgents:
		return parseLenientAction[FreeAgentsArgs](call, LenientUnmarshalJSON)
	case ToolPriorSeasonStats:
		return parseLenientAction[PriorSeasonStatsArgs](call, LenientUnmarshalJSON)
	default:
		return nil, fmt.Errorf("simulation: unknown tool %q (lenient)", call.Function.Name)
	}
}

// boxArgs boxes a parsed args struct as an Action.
func boxArgs[T Action](args T, err error) (Action, error) {
	if err != nil {
		return nil, err
	}
	return args, nil
}
