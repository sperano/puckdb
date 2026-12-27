package maurice

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// BeginTurn gives a new conversation BeginTurnParams.Title, and leaves an
// existing conversation's title alone.
func contractBeginTurnTitlesNewConversation(t *testing.T, env contractEnv) {
	ctx := context.Background()
	user := env.newUser(t)
	params := turnParams(user, "", uuid.NewString(), "who leads in goals?")
	params.Title = "who leads in goals?"
	start, err := env.db.BeginTurn(ctx, params)
	require.NoError(t, err)
	conv, err := env.db.GetConversation(ctx, user, start.ConversationID)
	require.NoError(t, err)
	require.NotNil(t, conv.Title, "the title is set while the first turn still runs")
	assert.Equal(t, "who leads in goals?", *conv.Title)
	finishTurn(t, env.db, start, "who leads in goals?", TurnMessage{Role: "assistant", Content: "McDavid"})

	next := turnParams(user, start.ConversationID, uuid.NewString(), "and assists?")
	next.Title = "and assists?"
	_, err = env.db.BeginTurn(ctx, next)
	require.NoError(t, err)
	conv, err = env.db.GetConversation(ctx, user, start.ConversationID)
	require.NoError(t, err)
	require.NotNil(t, conv.Title)
	assert.Equal(t, "who leads in goals?", *conv.Title, "a later turn keeps the title")

	untitled := beginTurn(t, env.db, user, "", "")
	conv, err = env.db.GetConversation(ctx, user, untitled.ConversationID)
	require.NoError(t, err)
	assert.Nil(t, conv.Title, "an empty start title leaves the conversation untitled")
}

// A summary title replaces the start title; an empty one keeps it.
func contractRecordTitleReplacesStartTitle(t *testing.T, env contractEnv) {
	ctx := context.Background()
	user := env.newUser(t)
	params := turnParams(user, "", uuid.NewString(), "hello")
	params.Title = "hello"
	start, err := env.db.BeginTurn(ctx, params)
	require.NoError(t, err)
	ids := finishTurn(t, env.db, start, "hello", TurnMessage{Role: "assistant", Content: "hi"})
	call := titleCallRecord(ids)

	require.NoError(t, env.db.RecordTitle(ctx, TitleRecord{UserID: user, ConversationID: start.ConversationID, Call: call}))
	conv, err := env.db.GetConversation(ctx, user, start.ConversationID)
	require.NoError(t, err)
	require.NotNil(t, conv.Title)
	assert.Equal(t, "hello", *conv.Title, "an empty summary keeps the start title")

	require.NoError(t, env.db.RecordTitle(ctx, TitleRecord{UserID: user, ConversationID: start.ConversationID, Title: "Greetings", Call: call}))
	conv, err = env.db.GetConversation(ctx, user, start.ConversationID)
	require.NoError(t, err)
	require.NotNil(t, conv.Title)
	assert.Equal(t, "Greetings", *conv.Title)
}
