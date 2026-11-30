package simulation

import (
	"encoding/json"
	"testing"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var researchToolNames = []string{
	ToolSearchPlayer, ToolPlayerGameLog, ToolPlayerStatsToDate, ToolTeamSchedule,
	ToolStandingsAsOf, ToolFreeAgents, ToolPriorSeasonStats,
}

// The research tool names are pinned: transcripts and sim_agent_tool_calls
// rows carry them.
func TestResearchToolNamesArePinned(t *testing.T) {
	assert.Equal(t, []string{
		"search_player", "player_game_log", "player_stats_to_date", "team_schedule",
		"standings_as_of", "free_agents", "prior_season_stats",
	}, researchToolNames)
	assert.Equal(t, researchToolNames, toolNames(researchTools(true)))
	assert.Equal(t, []string{
		"search_player", "player_game_log", "player_stats_to_date", "team_schedule",
		"standings_as_of", "prior_season_stats",
	}, toolNames(researchTools(false)), "the draft has no free_agents")
}

func TestResearchToolSchemasAreObjects(t *testing.T) {
	for _, tool := range researchTools(true) {
		var schema map[string]any
		require.NoError(t, json.Unmarshal(tool.Function.Parameters, &schema), tool.Function.Name)
		assert.Equal(t, "object", schema["type"], tool.Function.Name)
		assert.NotNil(t, schema["properties"], tool.Function.Name)
		assert.NotNil(t, schema["required"], tool.Function.Name)
	}
}

// A pool without research tools keeps its prompts and tool lists byte for
// byte; one with them gets the phase's list followed by the research tools
// (the cache boundary moved to the last one) and researchRules after the
// prompt, in both phases.
func TestAgentToolsAndPromptsFollowTheResearchFlag(t *testing.T) {
	cfg := AgentConfig{Provider: "anthropic", Model: "claude-haiku-4-5", Strategy: "s"}
	agent, err := NewAgent(1, cfg, defaultProviderConfigs(), 5)
	require.NoError(t, err)

	for _, pool := range []PoolConfig{
		{LineupMode: LineupModeAgent},
		{LineupMode: LineupModeAutopilot},
		{LineupMode: LineupModeAutopilot, TurnCadence: TurnCadenceWeekly},
	} {
		off := pool
		on := pool
		on.ResearchTools = true
		baseDaily := DailyTools()
		basePrompt := BuildSystemPrompt(cfg, 5, LineupModeAgent, TurnCadenceDaily)
		if pool.Autopilot() {
			baseDaily = AutopilotDailyTools()
			basePrompt = BuildSystemPrompt(cfg, 5, LineupModeAutopilot, pool.TurnCadence)
		}

		assert.Equal(t, baseDaily, agent.DailyToolsFor(off), "%+v", pool)
		assert.Equal(t, DraftTools(), agent.DraftToolsFor(off), "%+v", pool)
		assert.Equal(t, basePrompt, systemMessage(t, agent, off, false))
		assert.Equal(t, basePrompt, systemMessage(t, agent, off, true))

		assert.Equal(t, append(toolNames(baseDaily), researchToolNames...), toolNames(agent.DailyToolsFor(on)))
		assert.Equal(t, append(toolNames(DraftTools()), toolNames(researchTools(false))...), toolNames(agent.DraftToolsFor(on)))
		assertOnlyLastCacheable(t, agent.DailyToolsFor(on))
		assertOnlyLastCacheable(t, agent.DraftToolsFor(on))
		assert.Equal(t, basePrompt+researchRules, systemMessage(t, agent, on, false))
		assert.Equal(t, basePrompt+researchRules, systemMessage(t, agent, on, true))
	}
	assertOnlyLastCacheable(t, agent.DailyToolsFor(PoolConfig{}))
	assert.Contains(t, researchRules, "at most 8 research calls per turn")
}

func systemMessage(t *testing.T, agent *Agent, pool PoolConfig, draft bool) string {
	t.Helper()
	var msgs []llm.Message
	var err error
	if draft {
		msgs, err = agent.DraftMessages(pool, DraftPromptInput{DraftInfo: DraftInfo{Round: 1, Pick: 1}})
	} else {
		msgs, err = agent.DailyMessages(pool, DailyPromptInput{Day: "2025-11-15"})
	}
	require.NoError(t, err)
	return msgs[0].Content
}

func assertOnlyLastCacheable(t *testing.T, tools []llm.Tool) {
	t.Helper()
	for i, tool := range tools {
		assert.Equal(t, i == len(tools)-1, tool.Cacheable, "tool %d %s", i, tool.Function.Name)
	}
}

// Research arguments decode strictly: an integer field refuses a
// fraction, an exponent, a string and an overflow, and an unknown field
// is refused; standings_as_of takes empty arguments.
func TestParseResearchActions(t *testing.T) {
	ok := []struct {
		name, args string
		want       Action
	}{
		{ToolSearchPlayer, `{"name":"mcd","limit":3}`, SearchPlayerArgs{Name: "mcd", Limit: ptr64(3)}},
		{ToolPlayerGameLog, `{"player_id":8478402}`, PlayerGameLogArgs{PlayerID: 8478402}},
		{ToolPlayerStatsToDate, `{"player_ids":[1,2],"recent_days":7}`, PlayerStatsToDateArgs{PlayerIDs: []int64{1, 2}, RecentDays: ptr64(7)}},
		{ToolTeamSchedule, `{"team_id":22,"past_games":0}`, TeamScheduleArgs{TeamID: 22, PastGames: ptr64(0)}},
		{ToolStandingsAsOf, `{}`, StandingsAsOfArgs{}},
		{ToolStandingsAsOf, ``, StandingsAsOfArgs{}},
		{ToolFreeAgents, `{"position":"G","sort_by":"gaa"}`, FreeAgentsArgs{Position: "G", SortBy: strPtr("gaa")}},
		{ToolPriorSeasonStats, `{"player_id":1,"seasons":2}`, PriorSeasonStatsArgs{PlayerID: 1, Seasons: ptr64(2)}},
	}
	for _, tc := range ok {
		got, err := ParseAction(callOf(tc.name, tc.args))
		require.NoError(t, err, "%s %s", tc.name, tc.args)
		assert.Equal(t, tc.want, got)
	}
	for _, args := range []string{
		`{"player_id":1.5}`, `{"player_id":1e3}`, `{"player_id":"8478402"}`,
		`{"player_id":99999999999999999999}`, `{"player_id":1,"season":2023}`,
	} {
		_, err := ParseAction(callOf(ToolPlayerGameLog, args))
		assert.Error(t, err, args)
	}
	_, err := ParseAction(callOf(ToolPlayerStatsToDate, `{"player_ids":[1.5]}`))
	assert.Error(t, err)
}

// Research calls go through RecoverAction like the action tools: a near
// miss of an offered name and lenient JSON are repaired, a research tool
// not offered is refused.
func TestRecoverResearchActions(t *testing.T) {
	tools := withResearchTools(DailyTools(), true)

	act, dist, err := RecoverAction(callOf("serch_player", `{"name":"mcd"}`), tools)
	require.NoError(t, err)
	assert.Equal(t, SearchPlayerArgs{Name: "mcd"}, act)
	assert.Equal(t, 1, dist)

	act, dist, err = RecoverAction(callOf(ToolTeamSchedule, `{team_id: 22,}`), tools)
	require.NoError(t, err)
	assert.Equal(t, TeamScheduleArgs{TeamID: 22}, act)
	assert.Equal(t, -1, dist)

	_, _, err = RecoverAction(callOf(ToolTeamSchedule, `{team_id: 22.5,}`), tools)
	require.Error(t, err, "lenient JSON stays strict on integers")

	_, _, err = RecoverAction(callOf(ToolSearchPlayer, `{"name":"mcd"}`), DailyTools())
	require.Error(t, err, "not offered without the pool flag")
	_, _, err = RecoverAction(callOf(ToolFreeAgents, `{"position":"C"}`), withResearchTools(DraftTools(), false))
	require.Error(t, err, "not offered in the draft")
}
