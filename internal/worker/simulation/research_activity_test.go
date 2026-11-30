package simulation

import (
	"fmt"
	"slices"

	"github.com/sperano/puckdb/internal/fixtures/metricsfixtures"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/metrics"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// emptyStandingsResult is standings_as_of's answer with no snapshot
// before the suites' sim date.
const emptyStandingsResult = `{"as_of":"games before 2024-11-15","teams":[]}`

func researchInput(s *ManageRosterTestSuite) ManageRosterInput {
	in := s.validInput()
	in.PoolConfig.ResearchTools = true
	return in
}

func (s *ManageRosterTestSuite) runTurn(in ManageRosterInput) ManageRosterResult {
	future, err := s.env.ExecuteActivity(s.acts.ManageRoster, in)
	require.NoError(s.T(), err)
	var got ManageRosterResult
	require.NoError(s.T(), future.Get(&got))
	return got
}

// Research calls are recorded in sim_agent_tool_calls like the action
// tools, and research-only rounds take none of the action rounds: after
// more research rounds than MaxDailyToolRounds, an add still lands.
func (s *ManageRosterTestSuite) TestResearchRoundsDoNotTakeActionRounds() {
	t := s.T()
	const researchRounds = MaxDailyToolRounds + 1
	for i := 0; i < researchRounds; i++ {
		s.llm.responses = append(s.llm.responses, dailyToolResponse(ToolStandingsAsOf, `{}`, ""))
	}
	s.llm.responses = append(s.llm.responses,
		dailyToolResponse(ToolAddPlayer, `{"player_id":8480039,"reason":"hot"}`, ""),
		finalTextResponse("done"))

	got := s.runTurn(researchInput(s))
	assert.Equal(t, 1, got.ActionsApplied)

	calls := s.queries.insertToolCallCalls
	require.Len(t, calls, researchRounds+1)
	for i, c := range calls[:researchRounds] {
		assert.Equal(t, ToolStandingsAsOf, c.ToolName)
		assert.Equal(t, int32(i), c.RoundIndex)
		assert.Equal(t, string(ToolCallOutcomeAccepted), c.Outcome)
		assert.Equal(t, emptyStandingsResult, c.Result)
		assert.False(t, c.AppliedTransactionID.Valid, "research applies no transaction")
	}
	add := calls[researchRounds]
	assert.Equal(t, ToolAddPlayer, add.ToolName)
	assert.Equal(t, string(ToolCallOutcomeAccepted), add.Outcome)
}

// With research, the rounds holding an action stay capped at
// MaxDailyToolRounds: the next one is refused and applies nothing.
func (s *ManageRosterTestSuite) TestActionRoundsStayCappedWithResearch() {
	t := s.T()
	in := researchInput(s)
	// A model of its own, so no other test's failures share the series.
	in.AgentConfig.Model = "action-budget-metric-test"
	validation := func() float64 {
		return metricsfixtures.SimLLMFailureCount(t, in.AgentConfig.Provider, in.AgentConfig.Model, metrics.SimFailureValidation)
	}
	toolUse := func() float64 {
		return metricsfixtures.SimLLMFailureCount(t, in.AgentConfig.Provider, in.AgentConfig.Model, metrics.SimFailureToolUseFailure)
	}
	validationBefore, toolUseBefore := validation(), toolUse()
	for i := 0; i <= MaxDailyToolRounds; i++ {
		s.llm.responses = append(s.llm.responses,
			dailyToolResponse(ToolUpdateNotes, fmt.Sprintf(`{"notes":"n%d"}`, i), ""))
	}
	s.llm.responses = append(s.llm.responses, finalTextResponse("done"))

	s.runTurn(in)

	assert.Equal(t, validationBefore+1, validation(), "the draft's reason for the same refusal")
	assert.Equal(t, toolUseBefore, toolUse())
	calls := s.queries.insertToolCallCalls
	require.Len(t, calls, MaxDailyToolRounds+1)
	for _, c := range calls[:MaxDailyToolRounds] {
		assert.Equal(t, string(ToolCallOutcomeAccepted), c.Outcome)
	}
	last := calls[MaxDailyToolRounds]
	assert.Equal(t, string(ToolCallOutcomeValidationRejected), last.Outcome)
	assert.Equal(t, "action round budget used: actions are accepted in at most 5 rounds of a turn", last.FailureReason.String)
	require.Len(t, s.queries.updateAgentNotesCalls, 1)
	assert.Equal(t, fmt.Sprintf("n%d", MaxDailyToolRounds-1), s.queries.updateAgentNotesCalls[0].Notes, "the refused call's notes are not kept")
}

// Past MaxResearchCallsPerTurn, a research call is refused without a
// query; the turn goes on.
func (s *ManageRosterTestSuite) TestResearchCallsCappedPerTurn() {
	t := s.T()
	calls := make([]llm.ToolCall, MaxResearchCallsPerTurn+1)
	for i := range calls {
		calls[i] = makeToolCall(fmt.Sprintf("r%d", i), ToolStandingsAsOf, `{}`)
	}
	s.llm.responses = []*llm.Response{dailyMultiToolResponse("", calls...), finalTextResponse("done")}

	s.runTurn(researchInput(s))

	rows := s.queries.insertToolCallCalls
	require.Len(t, rows, MaxResearchCallsPerTurn+1)
	assert.Equal(t, string(ToolCallOutcomeAccepted), rows[MaxResearchCallsPerTurn-1].Outcome)
	assert.Equal(t, string(ToolCallOutcomeValidationRejected), rows[MaxResearchCallsPerTurn].Outcome)
	assert.Equal(t, "error: research budget used: at most 8 research calls per turn; act or reply now", rows[MaxResearchCallsPerTurn].Result)
	assert.Len(t, s.research.calls, MaxResearchCallsPerTurn, "one standings query per admitted call")
}

// Once the research budget is spent, the next requests offer no research
// tool, so the loop's remaining rounds go to actions: an add lands in the
// round after the budget ran out.
func (s *ManageRosterTestSuite) TestSpentResearchBudgetWithholdsTheResearchTools() {
	t := s.T()
	calls := make([]llm.ToolCall, MaxResearchCallsPerTurn)
	for i := range calls {
		calls[i] = makeToolCall(fmt.Sprintf("r%d", i), ToolStandingsAsOf, `{}`)
	}
	s.llm.responses = []*llm.Response{
		dailyToolResponse(ToolStandingsAsOf, `{}`, ""),
		dailyMultiToolResponse("", calls[1:]...),
		dailyToolResponse(ToolAddPlayer, `{"player_id":8480039,"reason":"hot"}`, ""),
		finalTextResponse("done"),
	}
	in := researchInput(s)

	got := s.runTurn(in)
	assert.Equal(t, 1, got.ActionsApplied)

	base := toolNames(DailyTools())
	offered := s.llm.toolNames
	require.Len(t, offered, 4)
	assert.Equal(t, append(slices.Clone(base), researchToolNames...), offered[0])
	assert.Equal(t, offered[0], offered[1], "budget not spent yet")
	assert.Equal(t, base, offered[2], "the 8th call spent the budget")
	assert.Equal(t, base, offered[3])
}

// free_agents sees the turn's working state: a player added earlier in
// the turn is gone.
func (s *ManageRosterTestSuite) TestFreeAgentsFollowTheTurn() {
	t := s.T()
	s.research.players = []sqlcdb.Player{
		researchPlayer(8480039, "Nathan", "MacKinnon", sqlcdb.PlayerPositionC),
		researchPlayer(8479318, "Auston", "Matthews", sqlcdb.PlayerPositionC),
	}
	s.llm.responses = []*llm.Response{
		dailyToolResponse(ToolAddPlayer, `{"player_id":8480039,"reason":"hot"}`, ""),
		dailyToolResponse(ToolFreeAgents, `{"position":"C"}`, ""),
		finalTextResponse("done"),
	}

	s.runTurn(researchInput(s))

	rows := s.queries.insertToolCallCalls
	require.Len(t, rows, 2)
	assert.Equal(t, string(ToolCallOutcomeAccepted), rows[1].Outcome)
	assert.Contains(t, rows[1].Result, `"total_matches":1`)
	assert.Contains(t, rows[1].Result, `"id":8479318`)
	assert.NotContains(t, rows[1].Result, `"id":8480039`)
}

// Without the pool flag a research call is a parse error: the tool is
// not offered, and nothing is queried.
func (s *ManageRosterTestSuite) TestResearchToolRefusedWithoutTheFlag() {
	t := s.T()
	s.llm.responses = []*llm.Response{dailyToolResponse(ToolStandingsAsOf, `{}`, ""), finalTextResponse("done")}

	s.runTurn(s.validInput())

	rows := s.queries.insertToolCallCalls
	require.Len(t, rows, 1)
	assert.Equal(t, string(ToolCallOutcomeParseError), rows[0].Outcome)
	assert.Empty(t, s.research.calls)
}

// A draft turn may research before it picks; the call is recorded, and a
// player's status says whether draft_player would take them.
func (s *DraftPickTestSuite) TestDraftResearchBeforeThePick() {
	t := s.T()
	s.research.search = []sqlcdb.SearchSimResearchPlayersRow{{PlayerID: 8478402, FirstName: "Connor", LastName: "McDavid"}}
	s.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{makeToolCall("s1", ToolSearchPlayer, `{"name":"mcdavid"}`)}},
		draftPlayerToolCall(8478402, "best player"),
		finalTextResponse("done"),
	}
	in := s.validInput()
	in.PoolConfig.ResearchTools = true

	future, err := s.env.ExecuteActivity(s.acts.DraftPick, in)
	require.NoError(t, err)
	var got DraftPickResult
	require.NoError(t, future.Get(&got))
	assert.Equal(t, int64(8478402), got.PlayerID)
	assert.False(t, got.UsedFallback)

	rows := s.queries.insertToolCallCalls
	require.Len(t, rows, 2)
	assert.Equal(t, ToolSearchPlayer, rows[0].ToolName)
	assert.Equal(t, string(ToolCallOutcomeAccepted), rows[0].Outcome)
	assert.JSONEq(t, `{"as_of":"games before 2024-10-08","players":[{"id":8478402,"name":"Connor McDavid",
		"position":"","team_id":0,"last_game":"","status":"available"}]}`, rows[0].Result)
	assert.Equal(t, ToolDraftPlayer, rows[1].ToolName)
	assert.Equal(t, int32(1), rows[1].RoundIndex)
}

// The fallback's synthetic call sits one past the last possible round,
// which research extends.
func (s *DraftPickTestSuite) TestDraftFallbackRoundFollowsTheResearchCap() {
	t := s.T()
	s.llm.responses = []*llm.Response{finalTextResponse("no pick")}
	in := s.validInput()
	in.PoolConfig.ResearchTools = true
	in.RankedSkaters = []SkaterDraftCandidate{{PlayerID: 8478402, Position: "C"}}

	future, err := s.env.ExecuteActivity(s.acts.DraftPick, in)
	require.NoError(t, err)
	var got DraftPickResult
	require.NoError(t, future.Get(&got))
	require.True(t, got.UsedFallback)
	rows := s.queries.insertToolCallCalls
	require.Len(t, rows, 1)
	assert.Equal(t, int32(MaxDraftToolRounds+MaxResearchCallsPerTurn), rows[0].RoundIndex)
}

// A draft turn withholds the research tools the same way once its budget
// is spent.
func (s *DraftPickTestSuite) TestDraftSpentResearchBudgetWithholdsTheResearchTools() {
	t := s.T()
	calls := make([]llm.ToolCall, MaxResearchCallsPerTurn)
	for i := range calls {
		calls[i] = makeToolCall(fmt.Sprintf("r%d", i), ToolStandingsAsOf, `{}`)
	}
	s.llm.responses = []*llm.Response{
		{ToolCalls: calls},
		draftPlayerToolCall(8478402, "best player"),
		finalTextResponse("done"),
	}
	in := s.validInput()
	in.PoolConfig.ResearchTools = true

	future, err := s.env.ExecuteActivity(s.acts.DraftPick, in)
	require.NoError(t, err)
	var got DraftPickResult
	require.NoError(t, future.Get(&got))
	assert.Equal(t, int64(8478402), got.PlayerID)

	base := toolNames(DraftTools())
	offered := s.llm.toolNames
	require.Len(t, offered, 3)
	assert.Equal(t, append(slices.Clone(base), toolNames(researchTools(false))...), offered[0])
	assert.Equal(t, base, offered[1], "the round's 8 calls spent the budget")
	assert.Equal(t, base, offered[2])
}
