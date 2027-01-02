package maurice

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// offerPgSurvey offers a survey on a turn FinishTurn just committed as
// succeeded, when the cadence allows one (survey.go). It runs in FinishTurn's
// transaction, which already holds the conversation's row lock; the user's
// advisory lock makes the cooldown hold across their conversations.
func offerPgSurvey(ctx context.Context, q *sqlcdb.Queries, turnID pgtype.UUID) error {
	if err := q.LockTurnUserSurveys(ctx, turnID); err != nil {
		return fmt.Errorf("lock user surveys: %w", err)
	}
	if _, err := q.OfferTurnSurvey(ctx, sqlcdb.OfferTurnSurveyParams{
		ID: turnID, MinTurns: SurveyMinTurns, CooldownSeconds: SurveyCooldown.Seconds(),
	}); err != nil {
		return fmt.Errorf("offer survey: %w", err)
	}
	return nil
}

// SubmitSurvey stores the answer to the survey offered on one of userID's
// turns. A malformed ID names no turn.
func (db *pgDB) SubmitSurvey(ctx context.Context, userID, turnID string, rating SurveyRating) error {
	user, err := parseUUID(userID)
	if err != nil {
		return err
	}
	id, err := parseUUID(turnID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrTurnNotFound, err)
	}
	n, err := db.q.InsertSurveyResponse(ctx, sqlcdb.InsertSurveyResponseParams{ID: id, UserID: user, Rating: string(rating)})
	if err != nil {
		return fmt.Errorf("insert survey response: %w", err)
	}
	if n == 1 {
		return nil
	}
	state, err := db.q.GetTurnSurveyState(ctx, sqlcdb.GetTurnSurveyStateParams{ID: id, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTurnNotFound
	}
	if err != nil {
		return fmt.Errorf("get survey state: %w", err)
	}
	return surveyRefusal(state.Offered, state.Answered)
}

// surveyRefusal is why an answer to a readable turn was not stored.
func surveyRefusal(offered, answered bool) error {
	if !offered {
		return ErrSurveyNotOffered
	}
	if answered {
		return ErrSurveyAlreadyAnswered
	}
	// Neither refusal holds: the store changed under the insert, which only
	// a concurrent answer or deletion could do.
	return errors.New("survey response not stored")
}
