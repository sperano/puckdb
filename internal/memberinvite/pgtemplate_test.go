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

var englishTemplate = Template{Subject: "Maurice awaits, {{name}}", Body: "{{greeting_en}}\n\n{{url}}\n"}

func TestTemplate_DefaultWithoutRow(t *testing.T) {
	store := openTemplateStore(t)
	for _, language := range Languages() {
		got, err := store.Template(context.Background(), testInstance, language)
		require.NoError(t, err)
		assert.Equal(t, StoredTemplate{Template: DefaultTemplate(language), Language: language, IsDefault: true}, got)
	}
}

func TestTemplate_RefusesUnknownLanguage(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	_, err := store.Template(ctx, testInstance, "de")
	require.ErrorIs(t, err, ErrUnknownLanguage)
	_, err = store.SetTemplate(ctx, testInstance, "both", customTemplate, time.Now())
	require.ErrorIs(t, err, ErrUnknownLanguage)
	_, err = store.ResetTemplate(ctx, testInstance, "")
	require.ErrorIs(t, err, ErrUnknownLanguage)
	_, err = store.Templates(ctx, testInstance, "de")
	require.ErrorIs(t, err, ErrUnknownLanguage)
}

func TestSetTemplate_StoresPerInstanceAndReplaces(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	first := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	set, err := store.SetTemplate(ctx, testInstance, LanguageFrench, Template{Subject: "old", Body: "{{url}}"}, first)
	require.NoError(t, err)
	assert.Equal(t, StoredTemplate{Template: Template{Subject: "old", Body: "{{url}}"}, Language: LanguageFrench, UpdatedAt: &first}, set)

	second := first.Add(time.Hour)
	_, err = store.SetTemplate(ctx, testInstance, LanguageFrench, customTemplate, second)
	require.NoError(t, err)
	got, err := store.Template(ctx, testInstance, LanguageFrench)
	require.NoError(t, err)
	assert.Equal(t, StoredTemplate{Template: customTemplate, Language: LanguageFrench, UpdatedAt: &second}, got)

	other, err := store.Template(ctx, "other-instance", LanguageFrench)
	require.NoError(t, err)
	assert.True(t, other.IsDefault, "another instance keeps the default")
}

// Each language is stored, read and replaced on its own.
func TestSetTemplate_EachLanguageOnItsOwn(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	set, err := store.SetTemplate(ctx, testInstance, LanguageEnglish, englishTemplate, at)
	require.NoError(t, err)
	assert.Equal(t, StoredTemplate{Template: englishTemplate, Language: LanguageEnglish, UpdatedAt: &at}, set)

	french, err := store.Template(ctx, testInstance, LanguageFrench)
	require.NoError(t, err)
	assert.Equal(t, StoredTemplate{Template: DefaultTemplate(LanguageFrench), Language: LanguageFrench, IsDefault: true}, french,
		"setting English leaves French at its default")

	later := at.Add(time.Hour)
	_, err = store.SetTemplate(ctx, testInstance, LanguageFrench, customTemplate, later)
	require.NoError(t, err)
	english, err := store.Template(ctx, testInstance, LanguageEnglish)
	require.NoError(t, err)
	assert.Equal(t, StoredTemplate{Template: englishTemplate, Language: LanguageEnglish, UpdatedAt: &at}, english,
		"setting French leaves English as stored")
}

func TestSetTemplate_RefusesInvalidAndStoresNothing(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	for _, language := range Languages() {
		_, err := store.SetTemplate(ctx, testInstance, language, Template{Subject: "s", Body: "no link"}, time.Now())
		require.ErrorIs(t, err, ErrInvalidTemplate, language)
		got, err := store.Template(ctx, testInstance, language)
		require.NoError(t, err)
		assert.True(t, got.IsDefault, language)
	}
}

// The CHECK constraints accept a template at Validate's bounds.
func TestSetTemplate_StoresTheLongestTemplate(t *testing.T) {
	store := openTemplateStore(t)
	longest := Template{
		Subject: strings.Repeat("é", MaxSubjectRunes),
		Body:    "{{url}}" + strings.Repeat("é", MaxBodyRunes-len("{{url}}")),
	}
	_, err := store.SetTemplate(context.Background(), testInstance, LanguageEnglish, longest, time.Now())
	require.NoError(t, err)
}

func TestResetTemplate_EachLanguage(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	_, err := store.SetTemplate(ctx, testInstance, LanguageFrench, customTemplate, time.Now())
	require.NoError(t, err)
	_, err = store.SetTemplate(ctx, testInstance, LanguageEnglish, englishTemplate, time.Now())
	require.NoError(t, err)

	removed, err := store.ResetTemplate(ctx, testInstance, LanguageEnglish)
	require.NoError(t, err)
	assert.True(t, removed)
	english, err := store.Template(ctx, testInstance, LanguageEnglish)
	require.NoError(t, err)
	assert.True(t, english.IsDefault)
	french, err := store.Template(ctx, testInstance, LanguageFrench)
	require.NoError(t, err)
	assert.Equal(t, customTemplate, french.Template, "resetting English keeps French")

	removed, err = store.ResetTemplate(ctx, testInstance, LanguageFrench)
	require.NoError(t, err)
	assert.True(t, removed)
	french, err = store.Template(ctx, testInstance, LanguageFrench)
	require.NoError(t, err)
	assert.True(t, french.IsDefault)
	removed, err = store.ResetTemplate(ctx, testInstance, LanguageFrench)
	require.NoError(t, err)
	assert.False(t, removed, "nothing left to reset")
}

// A row written past Validate (by hand) is refused at read, not sent.
func TestTemplate_RefusesAnInvalidStoredRow(t *testing.T) {
	store := openTemplateStore(t)
	_, err := store.pool.Exec(context.Background(),
		`INSERT INTO app_member_invite_templates (instance, language, subject, body, updated_at) VALUES ($1, 'en', 's', '{{nom}} {{url}}', now())`, testInstance)
	require.NoError(t, err)
	_, err = store.Template(context.Background(), testInstance, LanguageEnglish)
	require.ErrorIs(t, err, ErrInvalidTemplate)
	assert.Contains(t, err.Error(), "stored en invitation template of "+testInstance+": invalid invitation template: unknown placeholder {{nom}}")
	_, err = store.Templates(context.Background(), testInstance, ChoiceBoth)
	require.ErrorIs(t, err, ErrInvalidTemplate, "a bilingual invitation needs both templates valid")
	got, err := store.Templates(context.Background(), testInstance, ChoiceFrench)
	require.NoError(t, err, "French alone does not read the English row")
	assert.Equal(t, DefaultTemplate(LanguageFrench), got)
}

func TestTemplates_EachChoice(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	_, err := store.SetTemplate(ctx, testInstance, LanguageEnglish, englishTemplate, time.Now())
	require.NoError(t, err)
	for choice, want := range map[Choice]Template{
		ChoiceFrench:  DefaultTemplate(LanguageFrench),
		ChoiceEnglish: englishTemplate,
		ChoiceBoth:    Compose(DefaultTemplate(LanguageFrench), englishTemplate),
		"":            Compose(DefaultTemplate(LanguageFrench), englishTemplate),
	} {
		got, err := store.Templates(ctx, testInstance, choice)
		require.NoError(t, err, choice)
		assert.Equal(t, want, got, choice)
	}
}

// The inviter sends the stored text of its language: French, English, or
// both composed when it names none.
func TestInviter_SendsTheStoredTemplateInItsLanguage(t *testing.T) {
	store := openTemplateStore(t)
	ctx := context.Background()
	_, err := store.SetTemplate(ctx, testInstance, LanguageFrench, customTemplate, time.Now())
	require.NoError(t, err)
	_, err = store.SetTemplate(ctx, testInstance, LanguageEnglish, englishTemplate, time.Now())
	require.NoError(t, err)
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		language Choice
		subject  string
		body     string
	}{
		{ChoiceFrench, "Maurice t'attend, Zoé", "Bonjour Zoé,\n\n" + testURL + "\n(zoe@example.com)\n"},
		{ChoiceEnglish, "Maurice awaits, Zoé", "Hi Zoé,\n\n" + testURL + "\n"},
		{ChoiceBoth, "Maurice t'attend, Zoé / Maurice awaits, Zoé",
			"Bonjour Zoé,\n\n" + testURL + "\n(zoe@example.com)\n\n--\n\nHi Zoé,\n\n" + testURL + "\n"},
		{"", "Maurice t'attend, Zoé / Maurice awaits, Zoé",
			"Bonjour Zoé,\n\n" + testURL + "\n(zoe@example.com)\n\n--\n\nHi Zoé,\n\n" + testURL + "\n"},
	}
	for _, tt := range tests {
		mailer := &recordingMailer{}
		inviter := newInviter(store, mailer, at)
		inviter.Language = tt.language
		_, err = inviter.Send(ctx, []appuser.Invitee{zoe}, map[string]bool{zoe.Email: true})
		require.NoError(t, err, tt.language)
		require.Len(t, mailer.sent, 1, tt.language)
		assert.Equal(t, tt.subject, mailer.sent[0].Subject, tt.language)
		assert.Equal(t, tt.body, mailer.sent[0].Body, tt.language)
	}
}

func TestInviter_RefusesUnknownLanguage(t *testing.T) {
	store := openTemplateStore(t)
	mailer := &recordingMailer{}
	inviter := newInviter(store, mailer, time.Now())
	inviter.Language = "de"
	outcomes, err := inviter.Send(context.Background(), []appuser.Invitee{zoe}, nil)
	require.ErrorIs(t, err, ErrUnknownLanguage)
	assert.Empty(t, outcomes)
	assert.Empty(t, mailer.sent)
}

func TestInviter_InvalidStoredTemplateSendsNothing(t *testing.T) {
	store := openTemplateStore(t)
	_, err := store.pool.Exec(context.Background(),
		`INSERT INTO app_member_invite_templates (instance, language, subject, body, updated_at) VALUES ($1, 'fr', 's', 'no link', now())`, testInstance)
	require.NoError(t, err)
	mailer := &recordingMailer{}
	outcomes, err := newInviter(store, mailer, time.Now()).Send(context.Background(), []appuser.Invitee{zoe}, nil)
	require.ErrorIs(t, err, ErrInvalidTemplate)
	assert.Empty(t, outcomes)
	assert.Empty(t, mailer.sent)
}
