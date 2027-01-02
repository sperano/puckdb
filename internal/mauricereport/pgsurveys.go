package mauricereport

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Surveys reports the surveys filter selects, by UTC day of the offer and by
// the model of the offered turn, in one snapshot.
func (s *PGStore) Surveys(ctx context.Context, filter SurveyFilter) (Surveys, error) {
	q, err := validateFilter(ConversationFilter{
		Instance: filter.Instance, UserID: filter.UserID, From: filter.From, To: filter.To,
		IncludeDeleted: filter.IncludeDeleted,
	})
	if err != nil {
		return Surveys{}, err
	}
	var out Surveys
	err = pgx.BeginTxFunc(ctx, s.pool, snapshot, func(tx pgx.Tx) error {
		if err := checkUser(ctx, tx, q); err != nil {
			return err
		}
		sql, args := surveysSQL(q)
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return fmt.Errorf("surveys: %w", err)
		}
		groups, err := pgx.CollectRows(rows, scanSurveyRow)
		if err != nil {
			return fmt.Errorf("surveys: %w", err)
		}
		out = buildSurveys(groups)
		return nil
	})
	if err != nil {
		return Surveys{}, err
	}
	return out, nil
}

// surveysSQL counts q's offered surveys per UTC day of the offer, model of
// the turn's last LLM call (by start, then ID) and answer.
func surveysSQL(q conversationQuery) (string, []any) {
	var args sqlArgs
	conds := []string{"t.survey_offered_at IS NOT NULL", "u.instance = " + args.add(q.instance)}
	if q.userID != nil {
		conds = append(conds, "t.user_id = "+args.add(q.userID.String())+"::uuid")
	}
	if !q.includeDeleted {
		conds = append(conds, "c.deleted_at IS NULL")
	}
	if q.from != nil {
		conds = append(conds, "t.survey_offered_at >= "+args.add(*q.from))
	}
	if q.until != nil {
		conds = append(conds, "t.survey_offered_at < "+args.add(*q.until))
	}
	return `SELECT (t.survey_offered_at AT TIME ZONE 'UTC')::date AS day, m.provider, m.model,
			coalesce(r.rating, '') AS rating, count(*)
		FROM maurice_turns t
		JOIN maurice_conversations c ON c.id = t.conversation_id
		JOIN app_users u ON u.id = t.user_id
		LEFT JOIN maurice_survey_responses r ON r.turn_id = t.id
		LEFT JOIN LATERAL (
			SELECT l.provider, l.model FROM maurice_llm_calls l
			WHERE l.turn_id = t.id
			ORDER BY l.started_at DESC, l.id DESC
			LIMIT 1
		) m ON TRUE
		WHERE ` + and(conds) + `
		GROUP BY 1, 2, 3, 4`, args
}

func scanSurveyRow(row pgx.CollectableRow) (surveyRow, error) {
	var r surveyRow
	var day time.Time
	var provider, model *string
	var rating string
	if err := row.Scan(&day, &provider, &model, &rating, &r.count); err != nil {
		return surveyRow{}, err
	}
	r.day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	r.rating = SurveyRating(rating)
	if provider != nil && model != nil {
		r.model = &Model{Provider: *provider, Model: *model}
	}
	return r, nil
}
