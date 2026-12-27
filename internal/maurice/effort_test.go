package maurice

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/llm"
)

// requestEfforts lists the Effort of every request the mock received.
func requestEfforts(m *mockLLMClient) []string {
	efforts := make([]string, 0, len(m.requests))
	for _, req := range m.requests {
		efforts = append(efforts, req.Effort)
	}
	return efforts
}

// effortConfig is testConfig with distinct tool-loop and final-answer
// efforts, so each request shows which one it carries.
func effortConfig() ServiceConfig {
	cfg := testConfig
	cfg.Effort = llm.EffortMedium
	cfg.FinalAnswerEffort = llm.EffortLow
	return cfg
}

func TestChat_ToolLoopRequestsCarryEffort(t *testing.T) {
	mcpMock := newMockMCP()
	mcpMock.callResults["pg_read_query"] = "rows"
	llmMock := &mockLLMClient{responses: []*llm.Response{
		toolCallResponse("pg_read_query", "c1"),
		{Content: "Answer"},
		{Content: "Title"},
	}}
	svc := NewService(llmMock, mcpMock, newTestDB(t), effortConfig())
	_, err := svc.Chat(context.Background(), ask("q"))
	require.NoError(t, err)
	require.NoError(t, svc.Close())

	assert.Equal(t, []string{llm.EffortMedium, llm.EffortMedium, llm.EffortLow}, requestEfforts(llmMock),
		"both tool-loop rounds at the configured effort; the title call at the final-answer effort")
}

func TestChat_EmptyAnswerRetryCarriesFinalAnswerEffort(t *testing.T) {
	llmMock := &mockLLMClient{responses: []*llm.Response{
		{Content: "", FinishReason: "end_turn"},
		{Content: "Answer"},
		{Content: "Title"},
	}}
	svc := NewService(llmMock, newMockMCP(), newTestDB(t), effortConfig())
	resp, err := svc.Chat(context.Background(), ask("q"))
	require.NoError(t, err)
	require.NoError(t, svc.Close())

	assert.Equal(t, "Answer", resp.Content)
	assert.Equal(t, []string{llm.EffortMedium, llm.EffortLow, llm.EffortLow}, requestEfforts(llmMock))
	assert.Equal(t, emptyAnswerNudge, llmMock.requests[1].Messages[len(llmMock.requests[1].Messages)-1].Content)
}

func TestChat_ForcedFinalAnswerCarriesFinalAnswerEffort(t *testing.T) {
	db := newTestDB(t)
	llmMock := &mockLLMClient{responses: []*llm.Response{
		toolCallResponse("pg_read_query", "c1"),
		{Content: "Answer"},
		{Content: "Title"},
	}}
	cfg := effortConfig()
	cfg.MaxToolRounds = 1
	svc := NewService(llmMock, newMockMCP(), db, cfg)
	_, err := svc.Chat(context.Background(), ask("q"))
	require.NoError(t, err)
	require.NoError(t, svc.Close())

	assert.Equal(t, []CallKind{CallChatRound, CallForcedFinal}, callKinds(db.finishedTurns()[0].Calls))
	assert.Equal(t, []string{llm.EffortMedium, llm.EffortLow, llm.EffortLow}, requestEfforts(llmMock))
}

func TestModelEntry_RequestEffort(t *testing.T) {
	t.Parallel()
	adaptive := ModelEntry{ID: "a", Provider: llm.ProviderAnthropic, AdaptiveEffort: true}
	assert.Equal(t, llm.EffortXHigh, adaptive.RequestEffort(llm.EffortXHigh))
	assert.Empty(t, adaptive.RequestEffort(""))
	other := ModelEntry{ID: "b", Provider: llm.ProviderAnthropic}
	assert.Empty(t, other.RequestEffort(llm.EffortMedium), "a model without adaptive effort gets no setting")
}

func TestREPLModelService_PassesEffortsPerModel(t *testing.T) {
	models := []ModelEntry{
		{ID: "adaptive", Provider: llm.ProviderOllama, AdaptiveEffort: true},
		{ID: "plain", Provider: llm.ProviderOllama},
	}
	cfg := REPLConfig{DB: newTestDB(t), MCPClient: newMockMCP(), Effort: llm.EffortHigh, FinalAnswerEffort: llm.EffortLow}
	tests := []struct {
		entry               ModelEntry
		wantEffort, wantFin string
	}{
		{models[0], llm.EffortHigh, llm.EffortLow},
		{models[1], "", ""},
	}
	for _, tt := range tests {
		svc, ok := cfg.modelService(tt.entry).(*service)
		require.True(t, ok)
		assert.Equal(t, tt.wantEffort, svc.effort, tt.entry.ID)
		assert.Equal(t, tt.wantFin, svc.finalAnswerEffort, tt.entry.ID)
		require.NoError(t, svc.Close())
	}
}
