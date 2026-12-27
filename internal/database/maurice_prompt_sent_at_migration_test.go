package database

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mauricePromptSentAtVersion backfills the send time of prompts stored under
// their commit time.
const mauricePromptSentAtVersion = 52

// Up moves a prompt committed on a later UTC date than its turn started to the
// turn's start, and leaves a prompt committed the same day and a turn's other
// messages alone; down keeps the rows.
func TestIntegration_MauricePromptSentAtMigration(t *testing.T) {
	conn, dbURL := freshDatabase(t)
	migrateTo(t, dbURL, mauricePromptSentAtVersion-1)
	execSQL(t, conn, `
WITH user_row AS (
    INSERT INTO app_users (instance, auth_provider, auth_subject, username)
    VALUES ('puckdb', 'authentik', 'sent-at', 'sent-at') RETURNING id
), conversation AS (
    INSERT INTO maurice_conversations (user_id) SELECT id FROM user_row RETURNING id, user_id
), turns AS (
    INSERT INTO maurice_turns (conversation_id, user_id, turn_number, idempotency_key, request_hash, status, started_at, completed_at)
    SELECT id, user_id, n, 'sent-at-' || n, decode('00', 'hex'), 'succeeded', started, started + interval '1 minute'
    FROM conversation, (VALUES
        (0, timestamptz '2026-12-01 23:59:30Z'),
        (1, timestamptz '2026-12-02 10:00:00Z')) AS v(n, started)
    RETURNING id, conversation_id, turn_number
)
INSERT INTO maurice_messages (conversation_id, turn_id, message_number, role, content, created_at)
SELECT conversation_id, id, m, role::chat_role, content, created
FROM turns JOIN (VALUES
    (0, 0, 'user', 'across midnight', timestamptz '2026-12-02 00:00:10Z'),
    (0, 1, 'assistant', 'answer after midnight', timestamptz '2026-12-02 00:00:11Z'),
    (1, 0, 'user', 'same day', timestamptz '2026-12-02 10:00:05Z')) AS v(n, m, role, content, created)
  ON turns.turn_number = v.n`)

	migrateTo(t, dbURL, mauricePromptSentAtVersion)
	assertCreatedAt(t, conn, "across midnight", time.Date(2026, 12, 1, 23, 59, 30, 0, time.UTC))
	assertCreatedAt(t, conn, "answer after midnight", time.Date(2026, 12, 2, 0, 0, 11, 0, time.UTC))
	assertCreatedAt(t, conn, "same day", time.Date(2026, 12, 2, 10, 0, 5, 0, time.UTC))

	migrateTo(t, dbURL, mauricePromptSentAtVersion-1)
	assertCreatedAt(t, conn, "across midnight", time.Date(2026, 12, 1, 23, 59, 30, 0, time.UTC))
	migrateTo(t, dbURL, mauricePromptSentAtVersion)
	assertCreatedAt(t, conn, "across midnight", time.Date(2026, 12, 1, 23, 59, 30, 0, time.UTC))
}

func assertCreatedAt(t *testing.T, conn *pgx.Conn, content string, want time.Time) {
	t.Helper()
	var got time.Time
	require.NoError(t, conn.QueryRow(context.Background(),
		`SELECT created_at FROM maurice_messages WHERE content = $1`, content).Scan(&got))
	assert.True(t, want.Equal(got), "%s: created_at %s, want %s", content, got.UTC(), want)
}
