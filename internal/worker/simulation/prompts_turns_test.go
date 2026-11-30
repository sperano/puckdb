package simulation

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A weekly pool's system prompt carries the weekly block and says the
// state is shown at each weekly turn; a daily pool's prompts (both
// lineup modes) carry neither, and no placeholder leaks in any variant.
func TestBuildSystemPrompt_TurnCadenceBlock(t *testing.T) {
	weekly := BuildSystemPrompt(AgentConfig{}, 5, LineupModeAutopilot, TurnCadenceWeekly)
	assert.Contains(t, weekly, weeklyTurnRules)
	assert.Contains(t, weekly, "You will be shown the current game state at each of your weekly turns.")
	assert.Contains(t, weekly, "you get a turn on the pool's first day and then every 7 days")
	assert.Contains(t, weekly, "Your lineup is set automatically every day")
	assert.Contains(t, weekly, "a claim resolving after your last turn is never shown",
		"no turn follows the last one, so its outcome is never reported")

	daily := BuildSystemPrompt(AgentConfig{}, 5, LineupModeAutopilot, TurnCadenceDaily)
	assert.NotContains(t, daily, "Turns are weekly")
	assert.Contains(t, daily, "You will be shown the current game state each day.")
	assert.Equal(t, daily, BuildSystemPrompt(AgentConfig{}, 5, LineupModeAutopilot, ""))

	agentMode := BuildSystemPrompt(AgentConfig{}, 5, LineupModeAgent, TurnCadenceDaily)
	assert.NotContains(t, agentMode, "Turns are weekly")
	assert.Contains(t, agentMode, "You will be shown the current game state each day.")

	for _, p := range []string{weekly, daily, agentMode} {
		assert.NotContains(t, p, "{turn_rules}")
		assert.NotContains(t, p, "{turn_when}")
	}
	assert.Equal(t, weekly, BuildSystemPrompt(AgentConfig{}, 5, LineupModeAutopilot, TurnCadenceWeekly),
		"the weekly prompt is byte-stable")
}

// next_turn appears only when set (weekly pools); your_resolved_claims
// renders its rows, the drop player only when there is one.
func TestBuildDailyPrompt_TurnFields(t *testing.T) {
	daily, err := BuildDailyPrompt(DailyPromptInput{Day: "2024-10-08"})
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(daily), &got))
	assert.NotContains(t, got, "next_turn")
	assert.Contains(t, got, "your_resolved_claims")

	weekly, err := BuildDailyPrompt(DailyPromptInput{
		Day: "2024-10-08", NextTurn: "2024-10-15",
		ResolvedClaims: []ResolvedClaimRow{
			{Player: "A B", ID: 1, Status: "won", ResolvedOn: "2024-10-04", DropPlayer: "C D"},
			{Player: "E F", ID: 2, Status: "lost", ResolvedOn: "2024-10-06"},
		},
	})
	require.NoError(t, err)
	got = nil
	require.NoError(t, json.Unmarshal([]byte(weekly), &got))
	assert.Equal(t, "2024-10-15", got["next_turn"])
	assert.Equal(t, []any{
		map[string]any{"player": "A B", "id": float64(1), "status": "won", "resolved_on": "2024-10-04", "drop_player": "C D"},
		map[string]any{"player": "E F", "id": float64(2), "status": "lost", "resolved_on": "2024-10-06"},
	}, got["your_resolved_claims"])
}
