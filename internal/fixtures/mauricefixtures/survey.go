package mauricefixtures

import (
	"context"
	"time"

	"github.com/stretchr/testify/require"
)

// Survey offers a survey on a succeeded turn at OfferedAt and, when Rating
// is not empty (bad, fine, good or dismissed), stores its answer at
// AnsweredAt.
type Survey struct {
	TurnID     string
	OfferedAt  time.Time
	Rating     string
	AnsweredAt time.Time
}

// Survey stores s.
func (s *Seeder) Survey(v Survey) {
	s.t.Helper()
	ctx := context.Background()
	tag, err := s.pool.Exec(ctx,
		`UPDATE maurice_turns SET survey_offered_at = $2 WHERE id = $1::uuid`, v.TurnID, v.OfferedAt)
	require.NoError(s.t, err)
	require.EqualValues(s.t, 1, tag.RowsAffected(), "survey turn %s", v.TurnID)
	if v.Rating == "" {
		return
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO maurice_survey_responses (turn_id, conversation_id, user_id, rating, created_at)
		SELECT id, conversation_id, user_id, $2, $3 FROM maurice_turns WHERE id = $1::uuid`,
		v.TurnID, v.Rating, v.AnsweredAt)
	require.NoError(s.t, err)
}
