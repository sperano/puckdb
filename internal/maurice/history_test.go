package maurice

import (
	"context"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// toolRound returns an assistant message requesting n tool calls and their
// results, with call IDs prefix-1 … prefix-n.
func toolRound(prefix string, n int) []TurnMessage {
	calls := make([]llm.ToolCall, n)
	msgs := make([]TurnMessage, 0, n+1)
	for i := range n {
		calls[i] = llm.ToolCall{ID: fmt.Sprintf("%s-%d", prefix, i+1), Type: "function", Function: llm.ToolCallFunction{Name: "pg_read_query", Arguments: "{}"}}
	}
	msgs = append(msgs, TurnMessage{Role: "assistant", ToolCalls: calls})
	for _, c := range calls {
		msgs = append(msgs, TurnMessage{Role: "tool", Content: "rows " + c.ID, ToolCallID: c.ID})
	}
	return msgs
}

// Regression: the history cap fell inside a turn's tool results, the replay
// started on the next assistant tool round, and Anthropic refused every later
// prompt of the conversation. The replay now starts at the next turn's prompt.
func TestChat_AnthropicAcceptsHistoryCapInsideToolResults(t *testing.T) {
	server := httptest.NewServer(anthropicRules(t))
	t.Cleanup(server.Close)
	db := newTestDB(t)
	// q0, assistant(4 calls), 4 results, assistant(1 call), 1 result, a0, q1, a1.
	seed := []TurnMessage{{Role: "user", Content: "q0"}}
	seed = append(seed, toolRound("first", 4)...)
	seed = append(seed, toolRound("second", 1)...)
	seed = append(seed, TurnMessage{Role: "assistant", Content: "a0"}, TurnMessage{Role: "user", Content: "q1"}, TurnMessage{Role: "assistant", Content: "a1"})
	convID := seedConversation(t, db, seed...)
	// 12 messages with the prompt; keeping 10 drops q0 and the 4-call
	// assistant, then capHistory drops everything before q1.
	const maxHistory = 10

	client := llm.NewAnthropicClient(server.URL, "test-key", "test-model")
	cfg := testConfig
	cfg.MaxHistory = maxHistory
	svc := NewService(client, newMockMCP(), db, cfg)
	resp, err := svc.Chat(context.Background(), askIn(convID, "q2"))
	require.NoError(t, svc.Close())

	require.NoError(t, err)
	assert.Equal(t, "a1", resp.Content)
}

// The same shape through the mock client: the replay is exactly the last
// whole turn and the prompt.
func TestLoadHistory_CapInsideToolResultsStartsAtNextTurn(t *testing.T) {
	db := newTestDB(t)
	seed := []TurnMessage{{Role: "user", Content: "q0"}}
	seed = append(seed, toolRound("first", 4)...)
	seed = append(seed, toolRound("second", 1)...)
	seed = append(seed, TurnMessage{Role: "assistant", Content: "a0"}, TurnMessage{Role: "user", Content: "q1"}, TurnMessage{Role: "assistant", Content: "a1"})
	convID := seedConversation(t, db, seed...)
	const maxHistory = 10

	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "a2"}}}
	cfg := testConfig
	cfg.MaxHistory = maxHistory
	svc := NewService(llmMock, newMockMCP(), db, cfg)
	_, err := svc.Chat(context.Background(), askIn(convID, "q2"))
	require.NoError(t, err)

	sent := undated(t, llmMock.requests[0].Messages)
	require.Len(t, sent, 4)
	assert.Equal(t, "system", sent[0].Role)
	assert.Equal(t, []llm.Message{
		{Role: "user", Content: "q1"},
		{Role: "assistant", Content: "a1"},
		{Role: "user", Content: "q2", Cacheable: true},
	}, sent[1:])
}

// Whatever the cap, the kept history starts on a user message, is the
// newest whole turns that fit, and ends with the prompt, alone when no whole
// turn fits.
func TestCapHistory_StartsOnUserAtEveryCap(t *testing.T) {
	t.Parallel()
	var seed []TurnMessage
	seed = append(seed, TurnMessage{Role: "user", Content: "q0"})
	seed = append(seed, toolRound("first", 3)...)
	seed = append(seed, TurnMessage{Role: "assistant", Content: "a0"}, TurnMessage{Role: "user", Content: "q1"})
	seed = append(seed, toolRound("second", 2)...)
	seed = append(seed, TurnMessage{Role: "assistant", Content: "a1"})
	msgs := make([]*Message, 0, len(seed)+1)
	for _, m := range seed {
		msgs = append(msgs, &Message{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID, ToolCalls: m.ToolCalls})
	}
	prompt := &Message{Role: "user", Content: "q2"}
	msgs = append(msgs, prompt)
	// Turn starts: q0 at 0, q1 at 6, the prompt at 11 (12 messages).
	const q1Index, promptIndex = 6, 11

	for maxHistory := 1; maxHistory <= len(msgs)+1; maxHistory++ {
		got := capHistory(slices.Clone(msgs), maxHistory)
		var want []*Message
		switch {
		case maxHistory >= len(msgs):
			want = msgs
		case maxHistory >= len(msgs)-q1Index:
			want = msgs[q1Index:]
		default:
			want = msgs[promptIndex:]
		}
		assert.Equal(t, want, got, "maxHistory=%d", maxHistory)
		assert.Equal(t, "user", got[0].Role, "maxHistory=%d", maxHistory)
		assert.Same(t, prompt, got[len(got)-1], "maxHistory=%d", maxHistory)
	}
}

// datedHistoryDB serves the stored messages with fixed created_at times, in
// order, so a test controls the dates the history is replayed under.
type datedHistoryDB struct {
	DB
	createdAt []time.Time
}

func (d *datedHistoryDB) GetMessages(ctx context.Context, userID, convID string) ([]*Message, error) {
	msgs, err := d.DB.GetMessages(ctx, userID, convID)
	for i, m := range msgs {
		m.CreatedAt = d.createdAt[i]
	}
	return msgs, err
}

// Every user message of a request carries the time it was sent, here in
// the default UTC: the stored ones their created_at's, the current prompt
// now's. Assistant
// messages are left as stored.
func TestLoadHistory_DatesUserMessages(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db,
		TurnMessage{Role: "user", Content: "classement"},
		TurnMessage{Role: "assistant", Content: "table"},
	)
	// 2026-12-01 03:30 UTC is still November 30 in Montréal: without a user
	// zone, the default (UTC here) counts.
	montreal, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)
	dated := &datedHistoryDB{DB: db, createdAt: []time.Time{
		time.Date(2026, 11, 30, 22, 30, 0, 0, montreal),
		time.Date(2026, 11, 30, 22, 31, 0, 0, montreal),
	}}

	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
	svc := NewService(llmMock, newMockMCP(), dated, testConfig)
	svc.(*service).now = func() time.Time { return time.Date(2026, 12, 27, 5, 0, 0, 0, time.UTC) }
	_, err = svc.Chat(context.Background(), askIn(convID, "Et Boston?"))
	require.NoError(t, err)

	assert.Equal(t, []llm.Message{
		{Role: "user", Content: "[2026-12-01 03:30 UTC] classement"},
		{Role: "assistant", Content: "table"},
		{Role: "user", Content: "[2026-12-27 05:00 UTC] Et Boston?", Cacheable: true},
	}, llmMock.requests[0].Messages[1:])
}

// The prefix is never stored: the turn's prompt is committed as typed, so a
// replay dates it once.
func TestLoadHistory_StoresPromptWithoutDate(t *testing.T) {
	db := newTestDB(t)
	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
	svc := NewService(llmMock, newMockMCP(), db, testConfig)
	pinClock(svc)
	_, err := svc.Chat(context.Background(), ask("Et Boston?"))
	require.NoError(t, err)

	msgs := db.finishedTurns()[0].Messages
	require.NotEmpty(t, msgs)
	assert.Equal(t, TurnMessage{Role: "user", Content: "Et Boston?", CreatedAt: testPromptTime}, msgs[0])
}

// A turn sent before midnight UTC and finished after it keeps the date it was
// sent with: the prompt is stored under the instant its request dated it.
func TestLoadHistory_PromptStoredUnderItsSendTime(t *testing.T) {
	db := newTestDB(t)
	sentAt := time.Date(2026, 12, 26, 23, 59, 59, 0, time.UTC)
	afterMidnight := time.Date(2026, 12, 27, 0, 0, 30, 0, time.UTC)
	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
	svc := NewService(llmMock, newMockMCP(), db, testConfig)
	clock := []time.Time{sentAt}
	svc.(*service).now = func() time.Time {
		if len(clock) == 0 {
			return afterMidnight
		}
		now := clock[0]
		clock = clock[1:]
		return now
	}
	_, err := svc.Chat(context.Background(), ask("Et Boston?"))
	require.NoError(t, err)

	assert.Equal(t, "[2026-12-26 23:59 UTC] Et Boston?", llmMock.requests[0].Messages[1].Content)
	assert.Contains(t, llmMock.requests[0].Messages[0].Content,
		"Today's date is Saturday, December 26, 2026 (2026-12-26)", "the system prompt is dated at the send time too")
	prompt := db.finishedTurns()[0].Messages[0]
	assert.Equal(t, sentAt, prompt.CreatedAt, "stored under its send time, not the finish time")
}
