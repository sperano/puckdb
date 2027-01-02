package maurice

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// surveyOffered reads whether turnID was offered a survey.
func surveyOffered(t *testing.T, db DB, userID, turnID string) bool {
	t.Helper()
	turn, err := db.GetTurn(context.Background(), userID, turnID, contractStaleAfter)
	require.NoError(t, err)
	return turn.SurveyOffered
}

// chatUntilEligible runs the succeeded turns of a new conversation that come
// before its first eligible one, checking none is offered a survey, and
// returns the conversation ID.
func chatUntilEligible(t *testing.T, db DB, userID string) string {
	t.Helper()
	conv := ""
	for i := 1; i < SurveyMinTurns; i++ {
		start := chat(t, db, userID, conv, "question", "answer")
		conv = start.ConversationID
		assert.False(t, surveyOffered(t, db, userID, start.TurnID), "succeeded turn %d", i)
	}
	return conv
}

// expireSurveyCooldown moves userID's offers back past SurveyCooldown.
func expireSurveyCooldown(t *testing.T, pool *pgxpool.Pool, userID string) {
	t.Helper()
	_, err := pool.Exec(context.Background(),
		`UPDATE maurice_turns SET survey_offered_at = survey_offered_at - make_interval(secs => $2)
		 WHERE user_id = $1 AND survey_offered_at IS NOT NULL`,
		userID, SurveyCooldown.Seconds()+1)
	require.NoError(t, err)
}

// The SurveyMinTurns-th succeeded turn is offered the survey; a failed turn
// neither counts nor is offered one, and a conversation gets one survey
// only, even once the cooldown is over.
func TestPg_SurveyOfferedAfterMinTurnsOncePerConversation(t *testing.T) {
	pool := openPgTestPool(t)
	db := NewPgDB(pool)
	user := newPgUser(t, pool)
	conv := chatUntilEligible(t, db, user)

	failed := beginTurn(t, db, user, conv, "doomed")
	_, err := db.FinishTurn(context.Background(), TurnRecord{
		TurnID: failed.TurnID, ConversationID: conv, Status: TurnFailed, ErrorClass: ErrorClassTimeout,
		Messages: []TurnMessage{{Role: "user", Content: "doomed"}},
	})
	require.NoError(t, err)
	assert.False(t, surveyOffered(t, db, user, failed.TurnID), "a failed turn")

	offered := chat(t, db, user, conv, "question", "answer")
	assert.True(t, surveyOffered(t, db, user, offered.TurnID), "succeeded turn %d", SurveyMinTurns)

	expireSurveyCooldown(t, pool, user)
	next := chat(t, db, user, conv, "question", "answer")
	assert.False(t, surveyOffered(t, db, user, next.TurnID), "the conversation already had its survey")
	assert.Equal(t, 1, pgCount(t, pool, `SELECT count(*) FROM maurice_turns WHERE conversation_id = $1 AND survey_offered_at IS NOT NULL`, conv))
}

// Within SurveyCooldown of a user's offer, their other conversations are
// offered none, another user's are; once it is over, the next eligible turn
// is.
func TestPg_SurveyCooldownIsPerUser(t *testing.T) {
	pool := openPgTestPool(t)
	db := NewPgDB(pool)
	user, other := newPgUser(t, pool), newPgUser(t, pool)

	first := chat(t, db, user, chatUntilEligible(t, db, user), "q", "a")
	require.True(t, surveyOffered(t, db, user, first.TurnID))

	conv := chatUntilEligible(t, db, user)
	cooling := chat(t, db, user, conv, "q", "a")
	assert.False(t, surveyOffered(t, db, user, cooling.TurnID), "within the cooldown")

	otherTurn := chat(t, db, other, chatUntilEligible(t, db, other), "q", "a")
	assert.True(t, surveyOffered(t, db, other, otherTurn.TurnID), "another user's cooldown is their own")

	expireSurveyCooldown(t, pool, user)
	after := chat(t, db, user, conv, "q", "a")
	assert.True(t, surveyOffered(t, db, user, after.TurnID), "after the cooldown")
}

// Two of a user's conversations reaching their eligible turn at once get one
// survey between them: the user's survey lock serializes the offers.
func TestPg_ConcurrentSurveyOffersRespectCooldown(t *testing.T) {
	pool := openPgTestPool(t)
	db := NewPgDB(pool)
	user := newPgUser(t, pool)
	const conversations = 4
	starts := make([]*TurnStart, conversations)
	for i := range starts {
		starts[i] = beginTurn(t, db, user, chatUntilEligible(t, db, user), "q")
	}
	var wg sync.WaitGroup
	errs := make([]error, conversations)
	for i, start := range starts {
		wg.Go(func() {
			_, errs[i] = db.FinishTurn(context.Background(), TurnRecord{
				TurnID: start.TurnID, ConversationID: start.ConversationID, Status: TurnSucceeded,
				Messages: []TurnMessage{{Role: "user", Content: "q"}, {Role: "assistant", Content: "a"}},
			})
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, 1, pgCount(t, pool, `SELECT count(*) FROM maurice_turns WHERE user_id = $1 AND survey_offered_at IS NOT NULL`, user))
}

// An offered turn takes one answer, a dismissal included, stored with its
// user and conversation and read back by GetTurn; a second answer is
// refused and leaves the first.
func TestPg_SubmitSurvey(t *testing.T) {
	pool := openPgTestPool(t)
	db := NewPgDB(pool)
	ctx := context.Background()
	user, other := newPgUser(t, pool), newPgUser(t, pool)
	offered := chat(t, db, user, chatUntilEligible(t, db, user), "q", "a")
	require.True(t, surveyOffered(t, db, user, offered.TurnID))

	require.ErrorIs(t, db.SubmitSurvey(ctx, other, offered.TurnID, SurveyBad), ErrTurnNotFound, "another user's turn")
	require.ErrorIs(t, db.SubmitSurvey(ctx, user, "not-a-uuid", SurveyBad), ErrTurnNotFound)
	require.NoError(t, db.SubmitSurvey(ctx, user, offered.TurnID, SurveyDismissed))
	require.ErrorIs(t, db.SubmitSurvey(ctx, user, offered.TurnID, SurveyGood), ErrSurveyAlreadyAnswered)

	turn, err := db.GetTurn(ctx, user, offered.TurnID, contractStaleAfter)
	require.NoError(t, err)
	assert.True(t, turn.SurveyOffered)
	assert.Equal(t, SurveyDismissed, turn.SurveyRating)
	var gotUser, gotConv, rating string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT user_id::text, conversation_id::text, rating FROM maurice_survey_responses WHERE turn_id = $1`,
		offered.TurnID).Scan(&gotUser, &gotConv, &rating))
	assert.Equal(t, []string{user, offered.ConversationID, "dismissed"}, []string{gotUser, gotConv, rating})
}
