package simulation

import (
	"context"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// toolRecordingClient records the tool names of every request it
// forwards.
type toolRecordingClient struct {
	next  llm.Client
	tools [][]string
}

func (c *toolRecordingClient) Complete(ctx context.Context, req *llm.Request) (*llm.Response, error) {
	c.tools = append(c.tools, toolNames(req.Tools))
	return c.next.Complete(ctx, req)
}

// In an autopilot pool the daily turn is not offered set_lineup, and a
// set_lineup call anyway is refused like any tool outside the turn's
// list (recorded as a parse error): no lineup row, no slot change.
func (s *ManageRosterTestSuite) TestAutopilotPool_RefusesSetLineup() {
	t := s.T()
	recorder := &toolRecordingClient{next: s.llm}
	s.agents.AgentFactory = func(_ int32, cfg AgentConfig, _ map[llm.Provider]llm.ProviderConfig, _ int) (*Agent, error) {
		return fakeAgent(recorder, cfg), nil
	}
	in := s.validInput()
	in.PoolConfig.LineupMode = LineupModeAutopilot
	s.llm.responses = []*llm.Response{
		dailyToolResponse(ToolSetLineup, `{"moves":[{"player_id":8478402,"slot":"C"}]}`, ""),
		finalTextResponse("Tried to start McDavid."),
	}

	future, err := s.env.ExecuteActivity(s.acts.ManageRoster, in)
	require.NoError(t, err)
	var got ManageRosterResult
	require.NoError(t, future.Get(&got))

	assert.Equal(t, 0, got.ActionsApplied)
	assert.True(t, got.Passed)
	assert.Empty(t, s.queries.insertLineupSetCalls)
	assert.Empty(t, s.queries.updateRosterSlotCalls)
	require.Len(t, s.queries.insertToolCallCalls, 1)
	refused := s.queries.insertToolCallCalls[0]
	assert.Equal(t, string(ToolCallOutcomeParseError), refused.Outcome)
	assert.Contains(t, refused.FailureReason.String, ToolSetLineup)
	require.NotEmpty(t, recorder.tools)
	for _, offered := range recorder.tools {
		assert.Equal(t, []string{ToolAddPlayer, ToolClaimPlayer, ToolDropPlayer, ToolUpdateNotes}, offered)
	}
}
