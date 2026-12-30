package memberinvite

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTemplateStore(t *testing.T) *PGStore {
	t.Helper()
	return NewPGStore(pgtest.Open(t, "app_member_invites", "app_member_invite_templates"))
}

var customTemplate = Template{Subject: "Maurice t'attend, {{name}}", Body: "{{greeting_fr}}\n\n{{url}}\n({{email}})\n"}

func TestTemplate_DefaultWithoutRow(t *testing.T) {
	store := openTemplateStore(t)
	got, err := store.Template(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, StoredTemplate{Template: DefaultTemplate(), IsDefault: true}, got)
}

func TestSetTemplate_StoresPerInstanceAndReplaces(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	first := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	set, err := store.SetTemplate(ctx, testInstance, Template{Subject: "old", Body: "{{url}}"}, first)
	require.NoError(t, err)
	assert.Equal(t, StoredTemplate{Template: Template{Subject: "old", Body: "{{url}}"}, UpdatedAt: &first}, set)

	second := first.Add(time.Hour)
	_, err = store.SetTemplate(ctx, testInstance, customTemplate, second)
	require.NoError(t, err)
	got, err := store.Template(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, StoredTemplate{Template: customTemplate, UpdatedAt: &second}, got)

	other, err := store.Template(ctx, "other-instance")
	require.NoError(t, err)
	assert.True(t, other.IsDefault, "another instance keeps the default")
}

func TestSetTemplate_RefusesInvalidAndStoresNothing(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	_, err := store.SetTemplate(ctx, testInstance, Template{Subject: "s", Body: "no link"}, time.Now())
	require.ErrorIs(t, err, ErrInvalidTemplate)
	got, err := store.Template(ctx, testInstance)
	require.NoError(t, err)
	assert.True(t, got.IsDefault)
}

// The CHECK constraints accept a template at Validate's bounds.
func TestSetTemplate_StoresTheLongestTemplate(t *testing.T) {
	store := openTemplateStore(t)
	longest := Template{
		Subject: strings.Repeat("é", MaxSubjectRunes),
		Body:    "{{url}}" + strings.Repeat("é", MaxBodyRunes-len("{{url}}")),
	}
	_, err := store.SetTemplate(context.Background(), testInstance, longest, time.Now())
	require.NoError(t, err)
}

func TestResetTemplate(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	_, err := store.SetTemplate(ctx, testInstance, customTemplate, time.Now())
	require.NoError(t, err)
	removed, err := store.ResetTemplate(ctx, testInstance)
	require.NoError(t, err)
	assert.True(t, removed)
	got, err := store.Template(ctx, testInstance)
	require.NoError(t, err)
	assert.True(t, got.IsDefault)
	removed, err = store.ResetTemplate(ctx, testInstance)
	require.NoError(t, err)
	assert.False(t, removed, "nothing left to reset")
}

// A row written past Validate (by hand) is refused at read, not sent.
func TestTemplate_RefusesAnInvalidStoredRow(t *testing.T) {
	store := openTemplateStore(t)
	_, err := store.pool.Exec(context.Background(),
		`INSERT INTO app_member_invite_templates (instance, subject, body, updated_at) VALUES ($1, 's', '{{nom}} {{url}}', now())`, testInstance)
	require.NoError(t, err)
	_, err = store.Template(context.Background(), testInstance)
	require.ErrorIs(t, err, ErrInvalidTemplate)
	assert.Contains(t, err.Error(), "unknown placeholder {{nom}}")
}

func TestInviter_SendsTheStoredTemplate(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	_, err := store.SetTemplate(ctx, testInstance, customTemplate, time.Now())
	require.NoError(t, err)
	mailer := &recordingMailer{}
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	_, err = newInviter(store, mailer, at).Send(ctx, []appuser.Invitee{zoe}, nil)
	require.NoError(t, err)
	require.Len(t, mailer.sent, 1)
	assert.Equal(t, "Maurice t'attend, Zoé", mailer.sent[0].Subject)
	assert.Equal(t, "Bonjour Zoé,\n\n"+testURL+"\n(zoe@example.com)\n", mailer.sent[0].Body)
}

func TestInviter_InvalidStoredTemplateSendsNothing(t *testing.T) {
	store := openTemplateStore(t)
	_, err := store.pool.Exec(context.Background(),
		`INSERT INTO app_member_invite_templates (instance, subject, body, updated_at) VALUES ($1, 's', 'no link', now())`, testInstance)
	require.NoError(t, err)
	mailer := &recordingMailer{}
	outcomes, err := newInviter(store, mailer, time.Now()).Send(context.Background(), []appuser.Invitee{zoe}, nil)
	require.ErrorIs(t, err, ErrInvalidTemplate)
	assert.Empty(t, outcomes)
	assert.Empty(t, mailer.sent)
}
