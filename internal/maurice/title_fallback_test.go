package maurice

import (
	"context"
	"errors"
	"testing"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const emptyTitleWarning = "conversation title generation returned no text; keeping the first-message title"

// wantTitleBudget is the summary request's token budget, thinking included:
// stated apart from titleMaxTokens so a return to a budget too small for
// thinking fails the test.
const wantTitleBudget = 1024

const longFirstMessage = "Which defensemen had the most power play points in the 2023-24 regular season?"

// storedTitle reads a conversation's stored title ("" when none).
func storedTitle(t *testing.T, db DB, convID string) string {
	t.Helper()
	conv, err := db.GetConversation(context.Background(), testUser, convID)
	require.NoError(t, err)
	if conv.Title == nil {
		return ""
	}
	return *conv.Title
}

// A new conversation carries its first-message title while the first turn
// still runs, and the summary title replaces it once the answer is in.
func TestStartChat_FallbackTitleOnStartThenSummary(t *testing.T) {
	db := committedTestDB(t)
	blocker := newBlockingLLM()
	svc := NewService(blocker, newMockMCP(), db, testConfig)

	ref, err := svc.StartChat(context.Background(), ask(longFirstMessage))
	require.NoError(t, err)
	<-blocker.entered
	assert.Equal(t, "Which defensemen had the most power play points in the…", storedTitle(t, db, ref.ConversationID))

	close(blocker.release)
	<-db.committed
	<-db.titled
	assert.Equal(t, "title", storedTitle(t, db, ref.ConversationID), "the summary title replaces the fallback")
	require.NoError(t, svc.Close())
}

// A summary that fails, or ends with no text (the model spent its budget
// thinking), leaves the first-message title rather than none.
func TestChat_SummaryWithoutTitleKeepsFallback(t *testing.T) {
	for _, tc := range []struct {
		name         string
		resp         *llm.Response
		err          error
		warning      string
		finishReason string
	}{
		{"failed", nil, errors.New("title model down"), "failed to generate conversation title", ""},
		{"no text", &llm.Response{FinishReason: llm.FinishReasonMaxTokens}, nil, emptyTitleWarning, llm.FinishReasonMaxTokens},
		{"only quotes", &llm.Response{Content: "\"\""}, nil, emptyTitleWarning, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logged := captureLog(t)
			db := newTestDB(t)
			llmMock := &mockLLMClient{
				responses: []*llm.Response{{Content: "answer"}, tc.resp},
				errors:    []error{nil, tc.err},
			}
			svc := NewService(llmMock, newMockMCP(), db, testConfig)
			resp, err := svc.Chat(context.Background(), ask("who leads in goals?"))
			require.NoError(t, err)
			require.NoError(t, svc.Close())

			require.Len(t, db.titleRecords(), 1, "the summary call is still recorded")
			assert.Equal(t, "who leads in goals?", storedTitle(t, db, resp.ConversationID))

			warnings := linesWithMessage(logged(), tc.warning)
			require.Len(t, warnings, 1)
			assert.Equal(t, "warn", warnings[0]["level"])
			assert.Equal(t, resp.ConversationID, warnings[0]["conversation"])
			if tc.finishReason != "" {
				assert.Equal(t, tc.finishReason, warnings[0]["finish_reason"])
			}
		})
	}
}

// The summary request leaves room for thinking and runs at the configured
// final-answer effort (none when it is empty), not the tool loop's.
func TestChat_SummaryRequestBudget(t *testing.T) {
	for _, tc := range []struct {
		name        string
		finalEffort string
	}{
		{"high final-answer effort", llm.EffortHigh},
		{"no final-answer effort", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "answer"}, {Content: "Goal Leaders"}}}
			cfg := testConfig
			cfg.Effort = llm.EffortMedium
			cfg.FinalAnswerEffort = tc.finalEffort
			svc := NewService(llmMock, newMockMCP(), db, cfg)
			_, err := svc.Chat(context.Background(), ask("who leads in goals?"))
			require.NoError(t, err)
			require.NoError(t, svc.Close())

			require.Len(t, llmMock.requests, 2)
			assert.Equal(t, llm.EffortMedium, llmMock.requests[0].Effort, "the tool loop round")
			title := llmMock.requests[1]
			assert.Equal(t, wantTitleBudget, title.MaxTokens)
			assert.Equal(t, tc.finalEffort, title.Effort)
		})
	}
}

// Only a new conversation gets a start title: a prompt to an existing one
// must not rename it.
func TestBeginTurnParams_TitleOnlyForNewConversation(t *testing.T) {
	svc := NewService(&mockLLMClient{}, newMockMCP(), newTestDB(t), testConfig).(*service)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })

	params, err := svc.beginTurnParams(ask("  who leads\nin goals?"))
	require.NoError(t, err)
	assert.Equal(t, "who leads in goals?", params.Title)

	params, err = svc.beginTurnParams(askIn("conv-1", "and assists?"))
	require.NoError(t, err)
	assert.Empty(t, params.Title)
}
