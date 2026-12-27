package maurice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testUser owns the conversations of the service tests.
const testUser = "user-a"

// testConfig leaves every limit at its default.
var testConfig = ServiceConfig{Provider: "anthropic", Model: "test-model"}

// --- Tests ---

func TestModel_AnswersTheConfiguredModel(t *testing.T) {
	cfg := ServiceConfig{Provider: llm.ProviderAnthropic.String(), Model: "claude-sonnet-5-5"}
	svc := NewService(&mockLLMClient{}, newMockMCP(), newTestDB(t), cfg)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	assert.Equal(t, ModelInfo{Provider: "Anthropic", Model: "claude-sonnet-5-5"}, svc.Model())
}

func TestChat_SimpleQA(t *testing.T) {
	llmMock := &mockLLMClient{
		responses: []*llm.Response{
			{Content: "Wayne Gretzky holds the record with 894 goals."},
		},
	}
	svc := NewService(llmMock, newMockMCP(), newTestDB(t), testConfig)
	resp, err := svc.Chat(context.Background(), ask("Who has the most NHL goals?"))

	require.NoError(t, err)
	// Await the detached title generation so recorded LLM state is stable.
	require.NoError(t, svc.Close())

	assert.Equal(t, "Wayne Gretzky holds the record with 894 goals.", resp.Content)
	assert.NotEmpty(t, resp.ConversationID)
	assert.NotEmpty(t, resp.MessageID)
	assert.Empty(t, resp.ToolsUsed)
	// 1 main call + 1 title generation (awaited via Close).
	assert.Equal(t, 2, llmMock.callCount())

	// Verify system prompt was included in the first (main) request
	require.GreaterOrEqual(t, len(llmMock.requests), 1)
	assert.Equal(t, "system", llmMock.requests[0].Messages[0].Role)
	assert.Contains(t, llmMock.requests[0].Messages[0].Content, "Maurice")
}

func TestChat_WithToolCalls(t *testing.T) {
	llmMock := &mockLLMClient{
		responses: []*llm.Response{
			{
				ToolCalls: []llm.ToolCall{{
					ID:   "call_1",
					Type: "function",
					Function: llm.ToolCallFunction{
						Name:      "pg_read_query",
						Arguments: `{"sql":"SELECT name FROM players WHERE goals > 800"}`,
					},
				}},
			},
			{Content: "Based on the data, Wayne Gretzky has the most goals."},
		},
	}
	mcpMock := newMockMCP()
	mcpMock.callResults["pg_read_query"] = `[{"name":"Wayne Gretzky","goals":894}]`

	svc := NewService(llmMock, mcpMock, newTestDB(t), testConfig)
	resp, err := svc.Chat(context.Background(), ask("Who has the most goals?"))

	require.NoError(t, err)
	// Await the detached title generation so the call count is deterministic.
	require.NoError(t, svc.Close())

	assert.Equal(t, "Based on the data, Wayne Gretzky has the most goals.", resp.Content)
	assert.Equal(t, []string{"pg_read_query"}, resp.ToolsUsed)
	// 2 tool-loop rounds + 1 background title generation.
	assert.Equal(t, 3, llmMock.callCount())
}

func TestChat_ExistingConversation(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db, TurnMessage{Role: "user", Content: "q"}, TurnMessage{Role: "assistant", Content: "a"})
	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "Follow-up answer."}}}

	svc := NewService(llmMock, newMockMCP(), db, testConfig)
	resp, err := svc.Chat(context.Background(), askIn(convID, "Follow-up question"))

	require.NoError(t, err)
	require.NoError(t, svc.Close())
	assert.Equal(t, convID, resp.ConversationID)
	assert.Equal(t, "Follow-up answer.", resp.Content)
	assert.Equal(t, 1, llmMock.callCount(), "no title for an existing conversation")
}

func TestChat_LLMError(t *testing.T) {
	llmMock := &mockLLMClient{errors: []error{errors.New("model unavailable")}}
	svc := NewService(llmMock, newMockMCP(), newTestDB(t), testConfig)
	_, err := svc.Chat(context.Background(), ask("test"))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "model unavailable")
}

func TestChat_ToolCallError(t *testing.T) {
	llmMock := &mockLLMClient{
		responses: []*llm.Response{
			toolCallResponse("bad_tool", "call_1"),
			{Content: "Sorry, I couldn't fetch that data."},
		},
	}
	mcpMock := newMockMCP()
	mcpMock.callErrors["bad_tool"] = errors.New("tool not found")

	svc := NewService(llmMock, mcpMock, newTestDB(t), testConfig)
	resp, err := svc.Chat(context.Background(), ask("test"))

	require.NoError(t, err)
	assert.Contains(t, resp.Content, "Sorry")
	assert.Equal(t, []string{"bad_tool"}, resp.ToolsUsed)
}

func TestGetConversation(t *testing.T) {
	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "Answer"}}}
	svc := NewService(llmMock, newMockMCP(), newTestDB(t), testConfig)

	resp, err := svc.Chat(context.Background(), ask("Hello"))
	require.NoError(t, err)

	conv, msgs, err := svc.GetConversation(context.Background(), testUser, resp.ConversationID)
	require.NoError(t, err)
	assert.Equal(t, resp.ConversationID, conv.ID)
	require.Len(t, msgs, 2) // user + assistant
	assert.Equal(t, resp.MessageID, msgs[1].ID)
}

func TestListConversations(t *testing.T) {
	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "A1"}}}
	svc := NewService(llmMock, newMockMCP(), newTestDB(t), testConfig)
	_, err := svc.Chat(context.Background(), ask("Q1"))
	require.NoError(t, err)

	convs, err := svc.ListConversations(context.Background(), testUser, 10)
	require.NoError(t, err)
	assert.Len(t, convs, 1)
}

func TestDeleteConversation(t *testing.T) {
	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
	svc := NewService(llmMock, newMockMCP(), newTestDB(t), testConfig)
	resp, err := svc.Chat(context.Background(), ask("test"))
	require.NoError(t, err)

	require.NoError(t, svc.DeleteConversation(context.Background(), testUser, resp.ConversationID))

	_, _, err = svc.GetConversation(context.Background(), testUser, resp.ConversationID)
	require.ErrorIs(t, err, ErrConversationNotFound)
}

func TestNewService_DefaultValues(t *testing.T) {
	svc := NewService(&mockLLMClient{}, newMockMCP(), newTestDB(t), ServiceConfig{}).(*service)
	assert.Equal(t, DefaultMaxHistory, svc.maxHistory)
	assert.Equal(t, DefaultMaxTokens, svc.maxTokens)
	assert.Equal(t, DefaultMaxToolRounds, svc.maxToolRounds)
}

// --- Error paths ---

func TestChat_BeginTurnError(t *testing.T) {
	db := newTestDB(t)
	db.beginErr = errors.New("db down")

	svc := NewService(&mockLLMClient{}, newMockMCP(), db, testConfig)
	resp, err := svc.Chat(context.Background(), ask("hi"))

	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "begin turn")
}

// A failed commit returns the error and releases the turn (status-only
// failure), so the conversation is not blocked until the turn goes stale.
func TestChat_PersistTurnError_ReleasesConversation(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db, TurnMessage{Role: "user", Content: "q"})
	db.finishErrOnce = errors.New("disk full")

	svc := NewService(&mockLLMClient{}, newMockMCP(), db, testConfig)
	resp, err := svc.Chat(context.Background(), askIn(convID, "hi"))
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "persist turn")

	finished := db.finishedTurns()
	require.Len(t, finished, 2, "the failed commit is followed by a status-only release")
	assert.Equal(t, TurnFailed, finished[1].Status)
	assert.Equal(t, ErrorClassInternal, finished[1].ErrorClass)
	assert.Empty(t, finished[1].Messages)

	_, err = svc.Chat(context.Background(), askIn(convID, "again"))
	require.NoError(t, err, "the conversation must be free after a failed commit")
}

// testCommitTimeout stands in for turnPersistTimeout so a stuck commit times
// out quickly.
const testCommitTimeout = 10 * time.Millisecond

// A commit that times out has used up its deadline; the release still gets
// its own and frees the conversation.
func TestChat_TimedOutCommit_StillReleasesConversation(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db, TurnMessage{Role: "user", Content: "q"})
	db.finishBlockOnce = true
	svc := NewService(&mockLLMClient{}, newMockMCP(), db, testConfig)
	svc.(*service).persistTimeout = testCommitTimeout

	_, err := svc.Chat(context.Background(), askIn(convID, "hi"))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	svc.(*service).persistTimeout = turnPersistTimeout
	_, err = svc.Chat(context.Background(), askIn(convID, "again"))
	require.NoError(t, err, "the release must not reuse the expired commit deadline")
}

func TestChat_LoadHistoryError(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db, TurnMessage{Role: "user", Content: "q"})
	db.getMessagesErr = errors.New("redis lost")

	svc := NewService(&mockLLMClient{}, newMockMCP(), db, testConfig)
	pinClock(svc)
	resp, err := svc.Chat(context.Background(), askIn(convID, "hi"))

	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "load history")
	finished := db.finishedTurns()
	require.Len(t, finished, 1)
	assert.Equal(t, TurnFailed, finished[0].Status)
	assert.Equal(t, ErrorClassInternal, finished[0].ErrorClass)
	assert.Equal(t, []TurnMessage{{Role: "user", Content: "hi", CreatedAt: testPromptTime}}, finished[0].Messages,
		"the prompt is kept")
}

func TestChat_AllMCPDiscoveryFailsBeforeLLMCall(t *testing.T) {
	mcpMock := newMockMCP()
	mcpMock.listToolsErr = errors.New("mcp unreachable")
	llmMock := &mockLLMClient{}

	svc := NewService(llmMock, mcpMock, newTestDB(t), testConfig)
	resp, err := svc.Chat(context.Background(), ask("hi"))

	require.Error(t, err)
	assert.Nil(t, resp)
	assert.ErrorContains(t, err, "discover MCP tools")
	assert.ErrorContains(t, err, "mcp unreachable")
	assert.Zero(t, llmMock.callCount())
}

func TestChat_PartialMCPDiscoveryWarnsAndUsesHealthyTools(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db)
	mcpMock := newMockMCP()
	mcpMock.listTools = []mcpgo.Tool{mcpgo.NewTool("healthy")}
	mcpMock.listToolsErr = errors.New("fantasy server: offline")
	llmMock := &mockLLMClient{
		responses: []*llm.Response{{Content: "answer from healthy data"}},
	}

	svc := NewService(llmMock, mcpMock, db, testConfig)
	resp, err := svc.Chat(t.Context(), askIn(convID, "hi"))

	require.NoError(t, err)
	assert.Equal(t, "answer from healthy data", resp.Content)
	require.Len(t, resp.Warnings, 1)
	assert.Contains(t, resp.Warnings[0], "fantasy server: offline")
	require.Len(t, llmMock.requests, 1)
	require.Len(t, llmMock.requests[0].Tools, 1)
	assert.Equal(t, "healthy", llmMock.requests[0].Tools[0].Function.Name)
	require.NotEmpty(t, llmMock.requests[0].Messages)
	assert.Contains(t, llmMock.requests[0].Messages[0].Content, "Availability warning")
	assert.Contains(t, llmMock.requests[0].Messages[0].Content, "explicitly disclose")
}

func TestChat_PartialMCPDiscoveryWithNoAdvertisedToolsStillWarns(t *testing.T) {
	tests := []struct {
		name      string
		tools     []mcpgo.Tool
		allowList []string
	}{
		{name: "healthy server has no tools"},
		{
			name:      "healthy server tools are filtered",
			tools:     []mcpgo.Tool{mcpgo.NewTool("hidden")},
			allowList: []string{"allowed"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			convID := seedConversation(t, db)
			healthy := newMockMCP()
			healthy.listTools = tc.tools
			failed := newMockMCP()
			failed.listToolsErr = errors.New("offline")
			client := mcp.NewMultiClient(
				mcp.MultiClientOption{Name: "healthy", Client: healthy, Tools: tc.allowList},
				mcp.MultiClientOption{Name: "failed", Client: failed},
			)
			llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "limited answer"}}}
			svc := NewService(llmMock, client, db, testConfig)

			resp, err := svc.Chat(t.Context(), askIn(convID, "hi"))

			require.NoError(t, err)
			require.Len(t, resp.Warnings, 1)
			assert.Contains(t, resp.Warnings[0], "failed: offline")
			require.Len(t, llmMock.requests, 1)
			assert.Empty(t, llmMock.requests[0].Tools)
		})
	}
}

// Forced final-completion: if the LLM keeps requesting tools for all
// maxToolRounds without ever producing a text answer, Chat must make
// one final call without tools and use that text.
func TestChat_MaxToolRoundsExhausted_ForcesFinalCompletion(t *testing.T) {
	const maxRounds = 3
	// First maxRounds calls are tool requests; then forced-final returns text.
	llmMock := &mockLLMClient{
		responses: []*llm.Response{
			toolCallResponse("pg_read_query", "c1"),
			toolCallResponse("pg_read_query", "c2"),
			toolCallResponse("pg_read_query", "c3"),
			{Content: "Forced final answer."},
		},
	}
	db := newTestDB(t)
	cfg := testConfig
	cfg.MaxToolRounds = maxRounds
	svc := NewService(llmMock, newMockMCP(), db, cfg)
	resp, err := svc.Chat(context.Background(), ask("hi"))

	require.NoError(t, err)
	// Await the detached title generation so recorded requests are stable.
	require.NoError(t, svc.Close())

	assert.Equal(t, "Forced final answer.", resp.Content)
	// maxRounds tool-call rounds + 1 forced final + 1 title.
	assert.Equal(t, maxRounds+2, llmMock.callCount())
	// The forced-final request must NOT carry Tools (the whole point of
	// the forced-final branch is to coerce a text reply).
	finalReq := llmMock.requests[maxRounds]
	assert.Nil(t, finalReq.Tools, "forced-final request must omit Tools")

	calls := db.finishedTurns()[0].Calls
	require.Len(t, calls, maxRounds+1)
	forced := calls[maxRounds]
	assert.Equal(t, CallForcedFinal, forced.Kind)
	require.NotNil(t, forced.Round)
	assert.Equal(t, maxRounds, *forced.Round)
	assert.Nil(t, forced.ToolDefinitions)
}

func TestChat_MaxToolRoundsExhausted_ForcedFinalLLMError(t *testing.T) {
	const maxRounds = 2
	llmMock := &mockLLMClient{
		responses: []*llm.Response{
			toolCallResponse("pg_read_query", "c1"),
			toolCallResponse("pg_read_query", "c2"),
			nil, // final call, errors below
		},
		errors: []error{nil, nil, errors.New("model overloaded")},
	}
	cfg := testConfig
	cfg.MaxToolRounds = maxRounds
	svc := NewService(llmMock, newMockMCP(), newTestDB(t), cfg)
	resp, err := svc.Chat(context.Background(), ask("hi"))

	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "forced final")
}

func TestGetConversation_GetMessagesError(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db, TurnMessage{Role: "user", Content: "q"})
	db.getMessagesErr = errors.New("redis down")

	svc := NewService(&mockLLMClient{}, newMockMCP(), db, testConfig)
	gotConv, msgs, err := svc.GetConversation(context.Background(), testUser, convID)

	require.Error(t, err)
	assert.Nil(t, gotConv)
	assert.Nil(t, msgs)
	assert.Contains(t, err.Error(), "get messages")
}

func TestListConversations_ZeroLimitFallsBackToMaxHistory(t *testing.T) {
	db := newTestDB(t)
	const customMaxHistory = 7
	cfg := testConfig
	cfg.MaxHistory = customMaxHistory
	svc := NewService(&mockLLMClient{}, newMockMCP(), db, cfg)

	// Seed >customMaxHistory conversations so the cap matters.
	for range customMaxHistory + 5 {
		seedConversation(t, db, TurnMessage{Role: "user", Content: "q"})
	}

	got, err := svc.ListConversations(context.Background(), testUser, 0)
	require.NoError(t, err)
	assert.Len(t, got, customMaxHistory, "limit=0 must fall back to maxHistory")
}

func TestListConversations_DBError(t *testing.T) {
	db := newTestDB(t)
	db.listErr = errors.New("query failed")

	svc := NewService(&mockLLMClient{}, newMockMCP(), db, testConfig)
	got, err := svc.ListConversations(context.Background(), testUser, 5)

	require.Error(t, err)
	assert.Nil(t, got)
}

// --- loadHistory: truncation and leading-tool-skip branches ---

func TestLoadHistory_TruncatesToMaxHistory(t *testing.T) {
	db := newTestDB(t)
	// Seed many messages; only the last maxHistory should survive into
	// the LLM request.
	const seeded = 30
	const maxHistory = 5
	seed := make([]TurnMessage, seeded)
	for i := range seeded {
		seed[i] = TurnMessage{Role: "user", Content: fmt.Sprintf("m%d", i)}
	}
	convID := seedConversation(t, db, seed...)

	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
	cfg := testConfig
	cfg.MaxHistory = maxHistory
	svc := NewService(llmMock, newMockMCP(), db, cfg)
	_, err := svc.Chat(context.Background(), askIn(convID, "follow-up"))
	require.NoError(t, err)

	// system + the last maxHistory messages, the prompt among them.
	first := undated(t, llmMock.requests[0].Messages)
	require.Len(t, first, 1+maxHistory)
	assert.Equal(t, "m26", first[1].Content)
	assert.Equal(t, "follow-up", first[maxHistory].Content)
}

// capHistory drops every message before the first "user" message left by
// the maxHistory cap, here the tool result whose assistant was cut off.
func TestLoadHistory_SkipsLeadingToolAfterTruncation(t *testing.T) {
	db := newTestDB(t)
	const maxHistory = 3
	// [user, assistant, tool, user] + prompt; the last 3 start with the tool
	// result whose assistant was cut off.
	roles := []string{"user", "assistant", "tool", "user"} // oldest -> newest
	seed := make([]TurnMessage, len(roles))
	for i, r := range roles {
		seed[i] = TurnMessage{Role: r, Content: r + "-content"}
	}
	convID := seedConversation(t, db, seed...)

	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
	cfg := testConfig
	cfg.MaxHistory = maxHistory
	svc := NewService(llmMock, newMockMCP(), db, cfg)
	_, err := svc.Chat(context.Background(), askIn(convID, "follow-up"))
	require.NoError(t, err)

	first := undated(t, llmMock.requests[0].Messages)
	require.Len(t, first, 3)
	assert.Equal(t, "system", first[0].Role)
	assert.Equal(t, []llm.Message{{Role: "user", Content: "user-content"}, {Role: "user", Content: "follow-up", Cacheable: true}}, first[1:])
}

// --- logLLMResponse: covers all conditional branches ---

func TestLogLLMResponse_NilUsageAndEmptyFinishReason(t *testing.T) {
	// Function only writes to a logger — there's nothing to assert except
	// "no panic". The branches matter because each one toggles a different
	// key/value pair into the log event.
	logLLMResponse("conv-1", 0, &llm.Response{Model: "llama"})
	logLLMResponse("conv-1", 0, &llm.Response{
		Model:        "llama",
		FinishReason: "stop",
	})
	logLLMResponse("conv-1", 0, &llm.Response{
		Model: "llama",
		Usage: &llm.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
	})
	logLLMResponse("conv-1", 0, &llm.Response{
		Model:        "llama",
		FinishReason: "length",
		Usage:        &llm.Usage{PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150},
	})
}

// --- truncateLog: pure helper; pin both branches ---

func TestTruncateLog(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"shorter than max", "hi", 10, "hi"},
		{"exactly at max", "abcde", 5, "abcde"},
		{"longer than max", "abcdefghij", 5, "abcde..."},
		{"empty", "", 5, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, truncateLog(tc.in, tc.max))
		})
	}
}

// --- Atomic turn persistence ---

// A failure mid-turn (here, the LLM failing on the second round after a tool
// call) must leave nothing in the transcript — not the user message, not the
// partial tool result — so loadHistory on resume is not poisoned.
func TestChat_MidTurnFailure_LeavesTranscriptUntouched(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db, TurnMessage{Role: "user", Content: "q0"}, TurnMessage{Role: "assistant", Content: "a0"})
	llmMock := &mockLLMClient{
		responses: []*llm.Response{toolCallResponse("pg_read_query", "c1"), nil},
		errors:    []error{nil, errors.New("model crash mid-turn")},
	}

	svc := NewService(llmMock, newMockMCP(), db, testConfig)
	resp, err := svc.Chat(context.Background(), askIn(convID, "question"))
	require.NoError(t, svc.Close())

	require.Error(t, err)
	assert.Nil(t, resp)
	msgs, err := db.GetMessages(context.Background(), testUser, convID)
	require.NoError(t, err)
	assert.Len(t, msgs, 2, "mid-turn failure must not add to the transcript")
}

// A successful tool-using turn persists the whole turn — user, assistant
// tool_calls, tool result, final assistant — in order, in one commit.
func TestChat_SuccessfulTurn_PersistsWholeTurnInOrder(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db)
	llmMock := &mockLLMClient{
		responses: []*llm.Response{
			toolCallResponse("pg_read_query", "c1"),
			{Content: "final"},
		},
	}
	mcpMock := newMockMCP()
	mcpMock.callResults["pg_read_query"] = "rows"

	svc := NewService(llmMock, mcpMock, db, testConfig)
	_, err := svc.Chat(context.Background(), askIn(convID, "q"))
	require.NoError(t, err)
	require.NoError(t, svc.Close())

	msgs, err := db.GetMessages(context.Background(), testUser, convID)
	require.NoError(t, err)
	require.Len(t, msgs, 4)
	assert.Equal(t, "user", msgs[0].Role)
	assert.Equal(t, "assistant", msgs[1].Role)
	require.Len(t, msgs[1].ToolCalls, 1)
	assert.Equal(t, "tool", msgs[2].Role)
	assert.Equal(t, "c1", msgs[2].ToolCallID)
	assert.Equal(t, "rows", msgs[2].Content)
	assert.Equal(t, "assistant", msgs[3].Role)
	assert.Equal(t, "final", msgs[3].Content)
}

// Many concurrent Chats must not race or deadlock; title generation is bounded
// and Close drains cleanly. Run with -race to exercise the concurrency.
func TestChat_ConcurrentChats_BoundedAndClosable(t *testing.T) {
	db := newTestDB(t)
	svc := NewService(&mockLLMClient{}, newMockMCP(), db, testConfig)

	const n = 25
	// One user runs all n turns; the per-user cap is not under test here.
	svc.(*service).runner.maxUserTurns = n
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			_, err := svc.Chat(context.Background(), ask("q"))
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	require.NoError(t, svc.Close())

	convs, err := db.ListConversations(context.Background(), testUser, n*2)
	require.NoError(t, err)
	assert.Len(t, convs, n)
}

// --- loadHistory: blank assistant replies ---

// Turns before the empty-answer retry stored a succeeded reply with no text.
// loadHistory leaves it out, so the prompts around it are sent in a row and
// the request references only the stored messages it carries.
func TestLoadHistory_SkipsBlankAssistantReply(t *testing.T) {
	for _, tc := range []struct{ name, blank string }{{"empty", ""}, {"whitespace", "\n \t\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			convID := seedConversation(t, db, TurnMessage{Role: "user", Content: "q0"}, TurnMessage{Role: "assistant", Content: tc.blank})
			stored, err := db.GetMessages(context.Background(), testUser, convID)
			require.NoError(t, err)

			llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "a1"}}}
			svc := NewService(llmMock, newMockMCP(), db, testConfig)
			_, err = svc.Chat(context.Background(), askIn(convID, "q1"))
			require.NoError(t, err)

			sent := undated(t, llmMock.requests[0].Messages)
			require.Len(t, sent, 3)
			assert.Equal(t, "system", sent[0].Role)
			assert.Equal(t, llm.Message{Role: "user", Content: "q0"}, sent[1])
			assert.Equal(t, llm.Message{Role: "user", Content: "q1", Cacheable: true}, sent[2])
			inputs := db.finishedTurns()[0].Calls[0].Inputs
			assert.Equal(t, []MessageRef{{MessageID: stored[0].ID}, {TurnIndex: 0}}, inputs)
		})
	}
}

// An assistant message requesting tools without text is a valid tool round
// and stays, with its tool result.
func TestLoadHistory_KeepsToolCallsWithoutText(t *testing.T) {
	db := newTestDB(t)
	calls := []llm.ToolCall{{ID: "c1", Type: "function", Function: llm.ToolCallFunction{Name: "pg_read_query", Arguments: "{}"}}}
	convID := seedConversation(t, db,
		TurnMessage{Role: "user", Content: "q0"},
		TurnMessage{Role: "assistant", ToolCalls: calls},
		TurnMessage{Role: "tool", Content: "rows", ToolCallID: "c1"},
		TurnMessage{Role: "assistant", Content: "a0"},
	)

	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "a1"}}}
	svc := NewService(llmMock, newMockMCP(), db, testConfig)
	_, err := svc.Chat(context.Background(), askIn(convID, "q1"))
	require.NoError(t, err)

	sent := llmMock.requests[0].Messages
	require.Len(t, sent, 6)
	assert.Equal(t, "assistant", sent[2].Role)
	assert.Equal(t, calls, sent[2].ToolCalls)
	assert.Equal(t, llm.Message{Role: "tool", Content: "rows", ToolCallID: "c1"}, sent[3])
}

// A blank reply takes no place under the history cap: the slot goes to the
// next older message.
func TestLoadHistory_BlankAssistantReplyTakesNoHistorySlot(t *testing.T) {
	db := newTestDB(t)
	// Without the blank reply, the history and prompt fit the cap exactly;
	// counted, it would push q0 and a0 out.
	const maxHistory = 4
	convID := seedConversation(t, db,
		TurnMessage{Role: "user", Content: "q0"},
		TurnMessage{Role: "assistant", Content: "a0"},
		TurnMessage{Role: "user", Content: "q1"},
		TurnMessage{Role: "assistant"},
	)

	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "a2"}}}
	cfg := testConfig
	cfg.MaxHistory = maxHistory
	svc := NewService(llmMock, newMockMCP(), db, cfg)
	_, err := svc.Chat(context.Background(), askIn(convID, "q2"))
	require.NoError(t, err)

	sent := undated(t, llmMock.requests[0].Messages)
	require.Len(t, sent, 1+maxHistory)
	assert.Equal(t, []string{"q0", "a0", "q1", "q2"}, []string{sent[1].Content, sent[2].Content, sent[3].Content, sent[4].Content})
}

// anthropicRules answers like the Messages API: 400 for a message without
// content, a text block without non-whitespace text, a first message not
// from the user, or two messages of one role in a row; otherwise a text
// answer.
func anthropicRules(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"messages"`
		}
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
			return
		}
		for i, m := range req.Messages {
			invalid := len(m.Content) == 0 || (i == 0 && m.Role != "user") || (i > 0 && req.Messages[i-1].Role == m.Role)
			for _, b := range m.Content {
				invalid = invalid || (b.Type == "text" && strings.TrimSpace(b.Text) == "")
			}
			if invalid {
				http.Error(w, fmt.Sprintf(`{"error":{"message":"messages.%d: invalid"}}`, i), http.StatusBadRequest)
				return
			}
		}
		_, _ = w.Write([]byte(`{"id":"msg_1","model":"test-model","stop_reason":"end_turn","content":[{"type":"text","text":"a1"}]}`))
	}
}

// Regression: a conversation holding a blank stored reply between two
// prompts failed every later turn with provider_error, Anthropic refusing the
// assistant message without content.
func TestChat_AnthropicAcceptsHistoryWithBlankReply(t *testing.T) {
	server := httptest.NewServer(anthropicRules(t))
	t.Cleanup(server.Close)
	db := newTestDB(t)
	convID := seedConversation(t, db, TurnMessage{Role: "user", Content: "q0"}, TurnMessage{Role: "assistant"})

	client := llm.NewAnthropicClient(server.URL, "test-key", "test-model")
	svc := NewService(client, newMockMCP(), db, testConfig)
	resp, err := svc.Chat(context.Background(), askIn(convID, "q1"))
	require.NoError(t, svc.Close())

	require.NoError(t, err)
	assert.Equal(t, "a1", resp.Content)
}
