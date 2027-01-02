package maurice

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// surveyLockWaitTimeout bounds the wait for every FinishTurn to queue on
	// the survey lock the concurrency test holds.
	surveyLockWaitTimeout = 10 * time.Second
	// surveyLockPollInterval is how often that test reads pg_locks.
	surveyLockPollInterval = 10 * time.Millisecond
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

// failTurn records a failed turn in convID.
func failTurn(t *testing.T, db DB, userID, convID string) string {
	t.Helper()
	start := beginTurn(t, db, userID, convID, "doomed")
	_, err := db.FinishTurn(context.Background(), TurnRecord{
		TurnID: start.TurnID, ConversationID: convID, Status: TurnFailed, ErrorClass: ErrorClassTimeout,
		Messages: []TurnMessage{{Role: "user", Content: "doomed"}},
	})
	require.NoError(t, err)
	return start.TurnID
}

// Failed turns do not count toward SurveyMinTurns: a conversation with
// SurveyMinTurns turns, only SurveyMinTurns-1 of them succeeded, is offered
// none until one more succeeds.
func TestPg_SurveyMinTurnsCountsOnlySucceededTurns(t *testing.T) {
	pool := openPgTestPool(t)
	db := NewPgDB(pool)
	user := newPgUser(t, pool)

	conv := chat(t, db, user, "", "question", "answer").ConversationID
	for range SurveyMinTurns {
		failTurn(t, db, user, conv)
	}
	for i := 2; i < SurveyMinTurns; i++ {
		short := chat(t, db, user, conv, "question", "answer")
		assert.False(t, surveyOffered(t, db, user, short.TurnID), "succeeded turn %d", i)
	}
	last := chat(t, db, user, conv, "question", "answer")
	assert.True(t, surveyOffered(t, db, user, last.TurnID), "succeeded turn %d", SurveyMinTurns)
}

// The SurveyMinTurns-th succeeded turn is offered the survey; a failed turn
// is not offered one, and a conversation gets one survey only, even once the
// cooldown is over.
func TestPg_SurveyOfferedAfterMinTurnsOncePerConversation(t *testing.T) {
	pool := openPgTestPool(t)
	db := NewPgDB(pool)
	user := newPgUser(t, pool)
	conv := chatUntilEligible(t, db, user)

	failed := failTurn(t, db, user, conv)
	assert.False(t, surveyOffered(t, db, user, failed), "a failed turn")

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

// surveyLockWaiters counts the sessions waiting for userID's survey lock.
func surveyLockWaiters(ctx context.Context, conn *pgx.Conn, userID string) (int, error) {
	var n int
	err := conn.QueryRow(ctx, `
		SELECT count(*) FROM pg_locks
		WHERE locktype = 'advisory' AND NOT granted AND objsubid = 1
		  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND ((classid::bigint << 32) | objid::bigint) = hashtextextended('maurice_survey:' || $1::text, 0)`,
		userID).Scan(&n)
	return n, err
}

// Several of a user's conversations reaching their eligible turn at once get
// one survey between them: the user's survey lock serializes the offers. The
// test holds that lock until every FinishTurn waits for it, so all of them
// reach the offer with their writes done and none committed; without the lock
// in FinishTurn none would wait and the test fails.
func TestPg_ConcurrentSurveyOffersRespectCooldown(t *testing.T) {
	pool := openPgTestPool(t)
	db := NewPgDB(pool)
	ctx := context.Background()
	user := newPgUser(t, pool)
	const conversations = 4
	starts := make([]*TurnStart, conversations)
	for i := range starts {
		starts[i] = beginTurn(t, db, user, chatUntilEligible(t, db, user), "q")
	}

	holder, err := pgx.Connect(ctx, pool.Config().ConnString())
	require.NoError(t, err)
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	_, err = holder.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended('maurice_survey:' || $1::text, 0))`, user)
	require.NoError(t, err)

	var wg sync.WaitGroup
	errs := make([]error, conversations)
	for i, start := range starts {
		wg.Go(func() {
			_, errs[i] = db.FinishTurn(ctx, TurnRecord{
				TurnID: start.TurnID, ConversationID: start.ConversationID, Status: TurnSucceeded,
				Messages: []TurnMessage{{Role: "user", Content: "q"}, {Role: "assistant", Content: "a"}},
			})
		})
	}
	require.Eventually(t, func() bool {
		n, err := surveyLockWaiters(ctx, holder, user)
		return err == nil && n == conversations
	}, surveyLockWaitTimeout, surveyLockPollInterval, "every FinishTurn waits for the survey lock")
	_, err = holder.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended('maurice_survey:' || $1::text, 0))`, user)
	require.NoError(t, err)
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

// An offered turn of a deleted conversation takes no answer.
func TestPg_SubmitSurveyRefusesDeletedConversation(t *testing.T) {
	pool := openPgTestPool(t)
	db := NewPgDB(pool)
	ctx := context.Background()
	user := newPgUser(t, pool)
	offered := chat(t, db, user, chatUntilEligible(t, db, user), "q", "a")
	require.True(t, surveyOffered(t, db, user, offered.TurnID))
	require.NoError(t, db.DeleteConversation(ctx, user, offered.ConversationID))

	require.ErrorIs(t, db.SubmitSurvey(ctx, user, offered.TurnID, SurveyGood), ErrTurnNotFound)
	assert.Equal(t, 0, pgCount(t, pool, `SELECT count(*) FROM maurice_survey_responses WHERE turn_id = $1`, offered.TurnID))
}
