package maurice

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Survey cadence: when a succeeded turn is committed (FinishTurn), it is
// offered a survey when every rule holds. A failed or cancelled turn is never
// offered one. The PostgreSQL store applies the rules; the REPL's SQLite
// store offers none.
const (
	// SurveyMinTurns is the least number of succeeded turns, the new one
	// included, a conversation must have before one of them is offered a
	// survey: the first answers of a conversation are never rated.
	SurveyMinTurns = 3
	// SurveyCooldown is the least time between two surveys offered to one
	// user, across their conversations, answered, dismissed or ignored.
	SurveyCooldown = 72 * time.Hour
)

// A conversation is offered at most one survey, whatever its length: a
// dismissal counts as the answer, and an offer left unanswered is not
// offered again.

// SurveyRating is one answer to a survey. A dismissal is an answer.
type SurveyRating string

// The survey answers.
const (
	SurveyBad       SurveyRating = "bad"
	SurveyFine      SurveyRating = "fine"
	SurveyGood      SurveyRating = "good"
	SurveyDismissed SurveyRating = "dismissed"
)

var (
	// ErrInvalidSurveyRating is a rating other than the SurveyRating values.
	ErrInvalidSurveyRating = errors.New("unknown survey rating")
	// ErrSurveyNotOffered is an answer to a turn that was offered no survey.
	ErrSurveyNotOffered = errors.New("turn was offered no survey")
	// ErrSurveyAlreadyAnswered is a second answer to a turn's survey.
	ErrSurveyAlreadyAnswered = errors.New("survey already answered")
)

// Valid reports whether r is one of the survey answers.
func (r SurveyRating) Valid() bool {
	switch r {
	case SurveyBad, SurveyFine, SurveyGood, SurveyDismissed:
		return true
	}
	return false
}

// SubmitSurvey records userID's answer to the survey offered on one of their
// turns: ErrInvalidSurveyRating for an unknown rating, ErrTurnNotFound for a
// turn they cannot read, ErrSurveyNotOffered, or ErrSurveyAlreadyAnswered.
func (s *service) SubmitSurvey(ctx context.Context, userID, turnID string, rating SurveyRating) error {
	if !rating.Valid() {
		return fmt.Errorf("%w %q", ErrInvalidSurveyRating, rating)
	}
	return s.db.SubmitSurvey(ctx, userID, turnID, rating)
}
