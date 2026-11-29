package database

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// mauriceTurnAnswerTruncatedVersion adds 'answer_truncated' to
// maurice_turns.error_class.
const mauriceTurnAnswerTruncatedVersion = 39

// Up accepts a failed 'answer_truncated' turn; down turns it into an
// 'empty_answer' turn, still failed, and refuses the class again; up runs
// again.
func TestIntegration_MauriceTurnAnswerTruncatedMigration(t *testing.T) {
	conn, dbURL := freshDatabase(t)
	migrateTo(t, dbURL, mauriceTurnAnswerTruncatedVersion-1)
	execSQL(t, conn, `
WITH user_row AS (
    INSERT INTO app_users (instance, auth_provider, auth_subject, username)
    VALUES ('puckdb', 'authentik', 'answer-truncated', 'answer-truncated') RETURNING id
)
INSERT INTO maurice_conversations (user_id) SELECT id FROM user_row`)
	insertFailedTurn := `
INSERT INTO maurice_turns (conversation_id, user_id, turn_number, idempotency_key, request_hash,
    status, started_at, completed_at, error_class)
SELECT id, user_id, $1, $2, decode('00', 'hex'), 'failed', now(), now(), $3 FROM maurice_conversations`
	requireRejected(t, conn, "answer_truncated before the migration", checkViolation("maurice_turns_error_class_check"),
		insertFailedTurn, 0, "before", "answer_truncated")

	migrateTo(t, dbURL, mauriceTurnAnswerTruncatedVersion)
	execSQL(t, conn, insertFailedTurn, 0, "truncated", "answer_truncated")
	execSQL(t, conn, insertFailedTurn, 1, "timeout", "timeout")

	migrateTo(t, dbURL, mauriceTurnAnswerTruncatedVersion-1)
	assert.Equal(t, 1, countRows(t, conn,
		`SELECT count(*) FROM maurice_turns WHERE idempotency_key = 'truncated' AND status = 'failed' AND error_class = 'empty_answer'`),
		"down keeps the truncated turn as a failed empty answer")
	assert.Equal(t, 1, countRows(t, conn,
		`SELECT count(*) FROM maurice_turns WHERE idempotency_key = 'timeout' AND error_class = 'timeout'`),
		"down leaves the other classes alone")
	requireRejected(t, conn, "answer_truncated after down", checkViolation("maurice_turns_error_class_check"),
		`UPDATE maurice_turns SET error_class = 'answer_truncated' WHERE idempotency_key = 'truncated'`)

	migrateTo(t, dbURL, mauriceTurnAnswerTruncatedVersion)
	execSQL(t, conn, `UPDATE maurice_turns SET error_class = 'answer_truncated' WHERE idempotency_key = 'truncated'`)
}
