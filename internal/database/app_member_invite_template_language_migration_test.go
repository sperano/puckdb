package database

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// inviteTemplateLanguageVersion keys the invitation templates by instance
// and language.
const inviteTemplateLanguageVersion = 58

// sqlStateNotNullViolation is PostgreSQL's not_null_violation.
const sqlStateNotNullViolation = "23502"

// inviteTemplateRows lists the stored templates as "instance:language:subject".
func inviteTemplateRows(t *testing.T, conn *pgx.Conn) []string {
	t.Helper()
	rows, err := conn.Query(t.Context(),
		`SELECT instance || ':' || language || ':' || subject FROM app_member_invite_templates ORDER BY 1`)
	require.NoError(t, err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	return got
}

// Up keeps a row stored before it as its instance's French template, body
// and time unchanged, then stores one row per instance and language ('fr',
// 'en' only); down keeps the French rows only.
func TestIntegration_InviteTemplateLanguageMigration(t *testing.T) {
	conn, dbURL := freshDatabase(t)
	migrateTo(t, dbURL, inviteTemplateLanguageVersion-1)
	execSQL(t, conn, `INSERT INTO app_member_invite_templates (instance, subject, body, updated_at)
		VALUES ('maurice-a', 'Salut / Hi', '{{url}} -- {{url}}', '2026-12-30T10:00:00Z')`)

	migrateTo(t, dbURL, inviteTemplateLanguageVersion)
	assert.Equal(t, []string{"maurice-a:fr:Salut / Hi"}, inviteTemplateRows(t, conn), "the stored row becomes the French template")
	assert.Equal(t, 1, countRows(t, conn, `SELECT count(*) FROM app_member_invite_templates
		WHERE instance = 'maurice-a' AND body = '{{url}} -- {{url}}' AND updated_at = '2026-12-30T10:00:00Z'`),
		"body and time are kept")

	execSQL(t, conn, `INSERT INTO app_member_invite_templates (instance, language, subject, body, updated_at)
		VALUES ('maurice-a', 'en', 'Hi', '{{url}}', now())`)
	requireRejected(t, conn, "a second French template",
		rejection{code: sqlStateUniqueViolation, constraint: "app_member_invite_templates_pkey"},
		`INSERT INTO app_member_invite_templates (instance, language, subject, body, updated_at)
			VALUES ('maurice-a', 'fr', 's', '{{url}}', now())`)
	requireRejected(t, conn, "an unknown language", checkViolation("app_member_invite_templates_language_check"),
		`INSERT INTO app_member_invite_templates (instance, language, subject, body, updated_at)
			VALUES ('maurice-a', 'de', 's', '{{url}}', now())`)
	requireRejected(t, conn, "a row without a language",
		rejection{code: sqlStateNotNullViolation},
		`INSERT INTO app_member_invite_templates (instance, subject, body, updated_at)
			VALUES ('maurice-b', 's', '{{url}}', now())`)

	migrateTo(t, dbURL, inviteTemplateLanguageVersion-1)
	assert.Equal(t, 1, countRows(t, conn, `SELECT count(*) FROM app_member_invite_templates
		WHERE instance = 'maurice-a' AND subject = 'Salut / Hi'`), "down keeps the French template")
	assert.Equal(t, 1, countRows(t, conn, `SELECT count(*) FROM app_member_invite_templates`), "and drops the English one")
	exists, _ := columnNullable(t, conn, "app_member_invite_templates", "language")
	assert.False(t, exists)
}
