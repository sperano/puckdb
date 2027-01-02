package maurice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SubmitSurvey refuses every answer: the REPL's store offers no survey, so a
// turn userID can read is ErrSurveyNotOffered and any other ErrTurnNotFound.
func (s *sqliteDB) SubmitSurvey(ctx context.Context, userID, turnID string, _ SurveyRating) error {
	var one int
	err := s.db.QueryRowContext(ctx,
		`SELECT 1 FROM turns t JOIN conversations c ON c.id = t.conversation_id
		 WHERE t.id = ? AND t.user_id = ? AND c.deleted_at IS NULL`,
		turnID, userID,
	).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrTurnNotFound
	}
	if err != nil {
		return fmt.Errorf("get turn: %w", err)
	}
	return ErrSurveyNotOffered
}
