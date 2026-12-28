package database

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// appMembersVersion creates app_members and records resends in
// app_member_invites.
const appMembersVersion = 54

// Up keeps every recorded invite as one send at its time and refuses a
// member email that is not lower-cased; down restores sent_at.
func TestIntegration_AppMembersMigration(t *testing.T) {
	conn, dbURL := freshDatabase(t)
	ctx := context.Background()
	sent := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	migrateTo(t, dbURL, appMembersVersion-1)
	_, err := conn.Exec(ctx, `INSERT INTO app_member_invites (instance, email, sent_at) VALUES ('maurice-crapettes', 'eric@example.com', $1)`, sent)
	require.NoError(t, err)

	migrateTo(t, dbURL, appMembersVersion)
	var first, last time.Time
	var count int
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT first_sent_at, last_sent_at, send_count FROM app_member_invites WHERE email = 'eric@example.com'`).Scan(&first, &last, &count))
	assert.True(t, sent.Equal(first), "first %s", first)
	assert.True(t, sent.Equal(last), "last %s", last)
	assert.Equal(t, 1, count)

	_, err = conn.Exec(ctx, `INSERT INTO app_members (instance, email) VALUES ('maurice-crapettes', 'Jean@Example.com')`)
	require.ErrorContains(t, err, "app_members_email_check")

	migrateTo(t, dbURL, appMembersVersion-1)
	var back time.Time
	require.NoError(t, conn.QueryRow(ctx, `SELECT sent_at FROM app_member_invites WHERE email = 'eric@example.com'`).Scan(&back))
	assert.True(t, sent.Equal(back), "sent_at %s", back)
	migrateTo(t, dbURL, appMembersVersion)
}
