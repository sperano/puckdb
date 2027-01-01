package database

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// inviteTemplateGreetingVersion rewrites the stored uses of the removed
// {{greeting_fr}} and {{greeting_en}} placeholders.
const inviteTemplateGreetingVersion = 59

// maxInviteBodyRunes and maxInviteSubjectRunes are the length checks of
// app_member_invite_templates.
const (
	maxInviteBodyRunes    = 10000
	maxInviteSubjectRunes = 200
)

// inviteTemplateText is one stored template's "subject|body".
func inviteTemplateText(t *testing.T, conn *pgx.Conn, instance, language string) string {
	t.Helper()
	var text string
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT subject || '|' || body FROM app_member_invite_templates
		WHERE instance = $1 AND language = $2`, instance, language).Scan(&text))
	return text
}

// Up spells each greeting out around {{name}}, in the subject and the body,
// keeping updated_at; a row the rewrite would push past either length check and
// a row without a greeting stay as they are; down changes nothing.
func TestIntegration_InviteTemplateGreetingMigration(t *testing.T) {
	conn, dbURL := freshDatabase(t)
	migrateTo(t, dbURL, inviteTemplateGreetingVersion-1)
	// At the length limit: the French greeting grows by two characters.
	longBody := "{{greeting_fr}} {{url}} " + strings.Repeat("x", maxInviteBodyRunes-len("{{greeting_fr}} {{url}} "))
	longSubject := "{{greeting_fr}} " + strings.Repeat("x", maxInviteSubjectRunes-len("{{greeting_fr}} "))
	execSQL(t, conn, `INSERT INTO app_member_invite_templates (instance, language, subject, body, updated_at) VALUES
		('maurice-a', 'fr', '{{greeting_en}} / {{greeting_fr}}', '{{greeting_fr}}

{{url}} {{greeting_fr}}', '2026-12-30T10:00:00Z'),
		('maurice-a', 'en', 'Hi {{name}}', 'Hello {{url}}', '2026-12-30T11:00:00Z'),
		('maurice-b', 'en', 'Hi', $1, '2026-12-30T12:00:00Z'),
		('maurice-c', 'fr', $2, '{{greeting_en}} {{url}}', '2026-12-30T13:00:00Z')`, longBody, longSubject)

	migrateTo(t, dbURL, inviteTemplateGreetingVersion)
	assert.Equal(t, "Hi {{name}}, / Bonjour {{name}},|Bonjour {{name}},\n\n{{url}} Bonjour {{name}},",
		inviteTemplateText(t, conn, "maurice-a", "fr"))
	assert.Equal(t, 1, countRows(t, conn, `SELECT count(*) FROM app_member_invite_templates
		WHERE instance = 'maurice-a' AND language = 'fr' AND updated_at = '2026-12-30T10:00:00Z'`), "updated_at is kept")
	assert.Equal(t, "Hi {{name}}|Hello {{url}}", inviteTemplateText(t, conn, "maurice-a", "en"), "a text without a greeting is unchanged")
	assert.Equal(t, "Hi|"+longBody, inviteTemplateText(t, conn, "maurice-b", "en"), "a text the rewrite would make too long is left")
	assert.Equal(t, longSubject+"|{{greeting_en}} {{url}}", inviteTemplateText(t, conn, "maurice-c", "fr"),
		"a subject the rewrite would make too long leaves the row as it is")

	migrateTo(t, dbURL, inviteTemplateGreetingVersion-1)
	assert.Equal(t, "Hi {{name}}, / Bonjour {{name}},|Bonjour {{name}},\n\n{{url}} Bonjour {{name}},",
		inviteTemplateText(t, conn, "maurice-a", "fr"), "down keeps the rewritten text")
}
