package memberadmin

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/notify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	storedTemplate = memberinvite.Template{Subject: "Pour {{name}}", Body: "{{greeting_en}} {{url}} ({{email}})"}
	storedEnglish  = memberinvite.Template{Subject: "For {{name}}", Body: "{{greeting_en}} {{url}} in English"}
)

// newTemplateService seeds testInstance's members: zoe (named, active,
// marked invite) and max (no name, not marked invite).
func newTemplateService(t *testing.T) Service {
	t.Helper()
	store, seed := openStore(t)
	seed.member(testInstance, appuser.MemberEntry{Email: "zoe@example.com", Member: appuser.Member{Name: "Zoé", Invite: true, Active: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "max@example.com"})
	return NewService(store.pool, readyConfig(), nil)
}

func TestInviteTemplate_SetReadResetEachLanguage(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		language memberinvite.Language
		template memberinvite.Template
	}{
		{memberinvite.LanguageFrench, storedTemplate},
		{memberinvite.LanguageEnglish, storedEnglish},
	} {
		got, err := service.InviteTemplate(ctx, testInstance, tt.language)
		require.NoError(t, err)
		assert.Equal(t, memberinvite.StoredTemplate{
			Template: memberinvite.DefaultTemplate(tt.language), Language: tt.language, IsDefault: true,
		}, got)

		set, err := service.SetInviteTemplate(ctx, " "+testInstance+" ", tt.language, tt.template, at)
		require.NoError(t, err)
		assert.Equal(t, memberinvite.StoredTemplate{Template: tt.template, Language: tt.language, UpdatedAt: &at}, set)
		got, err = service.InviteTemplate(ctx, testInstance, tt.language)
		require.NoError(t, err)
		assert.Equal(t, set, got, "the instance name is trimmed")
	}

	reset, err := service.ResetInviteTemplate(ctx, testInstance, memberinvite.LanguageEnglish)
	require.NoError(t, err)
	assert.Equal(t, memberinvite.StoredTemplate{
		Template: memberinvite.DefaultTemplate(memberinvite.LanguageEnglish), Language: memberinvite.LanguageEnglish, IsDefault: true,
	}, reset)
	got, err := service.InviteTemplate(ctx, testInstance, memberinvite.LanguageFrench)
	require.NoError(t, err)
	assert.Equal(t, storedTemplate, got.Template, "resetting English keeps French")

	reset, err = service.ResetInviteTemplate(ctx, testInstance, memberinvite.LanguageFrench)
	require.NoError(t, err)
	assert.Equal(t, memberinvite.StoredTemplate{
		Template: memberinvite.DefaultTemplate(memberinvite.LanguageFrench), Language: memberinvite.LanguageFrench, IsDefault: true,
	}, reset)
	got, err = service.InviteTemplate(ctx, testInstance, memberinvite.LanguageFrench)
	require.NoError(t, err)
	assert.True(t, got.IsDefault)
}

func TestInviteTemplate_RefusesAnEmptyInstance(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.InviteTemplate(ctx, " ", memberinvite.LanguageFrench)
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = service.SetInviteTemplate(ctx, "", memberinvite.LanguageFrench, storedTemplate, time.Now())
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = service.ResetInviteTemplate(ctx, "", memberinvite.LanguageFrench)
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = service.PreviewInvite(ctx, "", PreviewRequest{})
	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestInviteTemplate_RefusesAnUnknownLanguage(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.InviteTemplate(ctx, testInstance, "de")
	require.ErrorIs(t, err, memberinvite.ErrUnknownLanguage)
	_, err = service.SetInviteTemplate(ctx, testInstance, "both", storedTemplate, time.Now())
	require.ErrorIs(t, err, memberinvite.ErrUnknownLanguage)
	_, err = service.ResetInviteTemplate(ctx, testInstance, "de")
	require.ErrorIs(t, err, memberinvite.ErrUnknownLanguage)
	_, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: "de"})
	require.ErrorIs(t, err, memberinvite.ErrUnknownLanguage)
	_, err = service.SendInvites(ctx, testInstance, nil, false, "de")
	require.ErrorIs(t, err, memberinvite.ErrUnknownLanguage)
}

// Each language is validated on its own by the same rules.
func TestSetInviteTemplate_RefusesInvalidInEachLanguage(t *testing.T) {
	service := newTemplateService(t)
	for _, language := range memberinvite.Languages() {
		_, err := service.SetInviteTemplate(context.Background(), testInstance, language,
			memberinvite.Template{Subject: "s", Body: "{{nom}} {{url}}"}, time.Now())
		require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate, language)
		assert.Contains(t, err.Error(), "unknown placeholder {{nom}} in the body", language)
	}
}

func TestPreviewInvite_DraftForAMemberInEachLanguage(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	for _, language := range memberinvite.Languages() {
		_, err := service.SetInviteTemplate(ctx, testInstance, language, storedTemplate, time.Now())
		require.NoError(t, err)
	}
	for _, choice := range []memberinvite.Choice{memberinvite.ChoiceFrench, memberinvite.ChoiceEnglish} {
		preview, err := service.PreviewInvite(ctx, testInstance, PreviewRequest{
			Language: choice, Email: new("ZOE@example.com"), Subject: new("Draft {{greeting_fr}}"), Body: new("{{name}}: {{url}}"),
		})
		require.NoError(t, err, choice)
		assert.Equal(t, Preview{To: "zoe@example.com", Subject: "Draft Bonjour Zoé,", Body: "Zoé: " + testURL}, preview, choice)
	}
	for _, language := range memberinvite.Languages() {
		got, err := service.InviteTemplate(ctx, testInstance, language)
		require.NoError(t, err)
		assert.Equal(t, storedTemplate, got.Template, "a preview stores nothing")
	}
}

// A part left out comes from the stored template of the draft's language;
// any member is previewed, marked invite or not.
func TestPreviewInvite_PartsFromTheStoredTemplateOfTheLanguage(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.SetInviteTemplate(ctx, testInstance, memberinvite.LanguageFrench, storedTemplate, time.Now())
	require.NoError(t, err)
	_, err = service.SetInviteTemplate(ctx, testInstance, memberinvite.LanguageEnglish, storedEnglish, time.Now())
	require.NoError(t, err)

	preview, err := service.PreviewInvite(ctx, testInstance, PreviewRequest{
		Language: memberinvite.ChoiceFrench, Email: new("max@example.com"), Body: new("new {{url}}"),
	})
	require.NoError(t, err)
	assert.Equal(t, Preview{To: "max@example.com", Subject: "Pour ", Body: "new " + testURL}, preview)

	preview, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{
		Language: memberinvite.ChoiceEnglish, Email: new("max@example.com"), Body: new("new {{url}}"),
	})
	require.NoError(t, err)
	assert.Equal(t, Preview{To: "max@example.com", Subject: "For ", Body: "new " + testURL}, preview)

	preview, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{
		Language: memberinvite.ChoiceEnglish, Email: new("max@example.com"), Subject: new("new subject"),
	})
	require.NoError(t, err)
	assert.Equal(t, Preview{To: "max@example.com", Subject: "new subject", Body: "Hi, " + testURL + " in English"}, preview)
}

// Without a draft, a preview renders what sendMauriceInvites sends in the
// same language: each template alone, or both composed (the default).
func TestPreviewInvite_StoredTextInEachChoice(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.SetInviteTemplate(ctx, testInstance, memberinvite.LanguageEnglish, storedEnglish, time.Now())
	require.NoError(t, err)
	frSubject, frBody := memberinvite.DefaultTemplate(memberinvite.LanguageFrench).Render(SampleInvitee, testURL)
	for choice, want := range map[memberinvite.Choice]Preview{
		memberinvite.ChoiceFrench:  {To: "jean@example.com", Subject: frSubject, Body: frBody, Sample: true},
		memberinvite.ChoiceEnglish: {To: "jean@example.com", Subject: "For Jean", Body: "Hi Jean, " + testURL + " in English", Sample: true},
		memberinvite.ChoiceBoth: {To: "jean@example.com", Subject: frSubject + " / For Jean",
			Body: strings.TrimRight(frBody, "\n") + "\n\n--\n\nHi Jean, " + testURL + " in English", Sample: true},
	} {
		preview, err := service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: choice})
		require.NoError(t, err, choice)
		assert.Equal(t, want, preview, choice)
	}
}

// With no language and no stored template, the preview is the bilingual
// invitation sent before templates had a language.
func TestPreviewInvite_SampleWithTheDefaultIsTheBilingualText(t *testing.T) {
	service := newTemplateService(t)
	preview, err := service.PreviewInvite(context.Background(), testInstance, PreviewRequest{})
	require.NoError(t, err)
	assert.Equal(t, Preview{To: "jean@example.com", Subject: "Invitation à Maurice / Invitation to Maurice", Body: `Bonjour Jean,

Tu es invité·e à essayer Maurice, l'assistant hockey du pool :
` + testURL + `

Connecte-toi avec cette adresse courriel (jean@example.com).

--

Hi Jean,

You are invited to try Maurice, the pool's hockey assistant:
` + testURL + `

Sign in with this email address (jean@example.com).
`, Sample: true}, preview)
}

func TestPreviewInvite_Refusals(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.PreviewInvite(ctx, testInstance, PreviewRequest{Email: new("nobody@example.com")})
	require.ErrorIs(t, err, ErrMemberNotFound)
	assert.EqualError(t, err, "member not found: nobody@example.com on maurice-test")

	_, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{Email: new("  ")})
	require.ErrorIs(t, err, ErrInvalidEmail)

	fr := memberinvite.ChoiceFrench
	_, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: fr, Body: new("no link")})
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.EqualError(t, err, "invalid invitation template: the body must contain {{url}}")

	_, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: memberinvite.ChoiceEnglish, Subject: new("two\nlines")})
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)

	_, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: fr, Subject: new("")})
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.EqualError(t, err, "invalid invitation template: the subject is empty", "an empty draft part is refused, not taken as left out")

	_, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: fr, Body: new("")})
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.EqualError(t, err, "invalid invitation template: the body is empty")

	for _, both := range []memberinvite.Choice{memberinvite.ChoiceBoth, ""} {
		_, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: both, Body: new("{{url}}")})
		require.ErrorIs(t, err, ErrInvalidArgument, "a draft is one language's")
		assert.EqualError(t, err, "invalid argument: a draft subject or body is one language's: preview it in FR or EN")
	}

	_, err = service.PreviewInvite(ctx, otherInstance, PreviewRequest{})
	require.ErrorIs(t, err, ErrInviteURLNotConfigured)
	assert.EqualError(t, err, "no invite url for the instance: maurice-other (--invite-urls)")
}

// A stored row Validate refuses fails a preview that takes a part from it,
// never one whose draft gives both parts.
func TestPreviewInvite_OverAnInvalidStoredTemplate(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.Sender.Pool.Exec(ctx,
		`INSERT INTO app_member_invite_templates (instance, language, subject, body, updated_at) VALUES ($1, 'fr', 's', 'no link', now())`, testInstance)
	require.NoError(t, err)

	fr := memberinvite.ChoiceFrench
	_, err = service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: fr, Subject: new("draft")})
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.EqualError(t, err, "stored fr invitation template of maurice-test: invalid invitation template: the body must contain {{url}}")

	preview, err := service.PreviewInvite(ctx, testInstance, PreviewRequest{Language: fr, Subject: new("draft"), Body: new("{{url}}")})
	require.NoError(t, err)
	assert.Equal(t, Preview{To: "jean@example.com", Subject: "draft", Body: testURL, Sample: true}, preview)
}

// emailRecorder keeps every email it is given.
type emailRecorder struct {
	mu   sync.Mutex
	sent []notify.Email
}

func (r *emailRecorder) send(_ context.Context, e notify.Email) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, e)
	return nil
}

func TestSendInvites_UsesTheStoredTemplateOfEachChoice(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		choice  memberinvite.Choice
		subject string
		body    string
	}{
		{memberinvite.ChoiceFrench, "Pour Zoé", "Hi Zoé, " + testURL + " (zoe@example.com)"},
		{memberinvite.ChoiceEnglish, "For Zoé", "Hi Zoé, " + testURL + " in English"},
		{memberinvite.ChoiceBoth, "Pour Zoé / For Zoé",
			"Hi Zoé, " + testURL + " (zoe@example.com)\n\n--\n\nHi Zoé, " + testURL + " in English"},
	} {
		service := newTemplateService(t)
		_, err := service.SetInviteTemplate(ctx, testInstance, memberinvite.LanguageFrench, storedTemplate, time.Now())
		require.NoError(t, err)
		_, err = service.SetInviteTemplate(ctx, testInstance, memberinvite.LanguageEnglish, storedEnglish, time.Now())
		require.NoError(t, err)
		recorder := &emailRecorder{}
		service.Sender.Mail = recorder.send

		results, err := service.SendInvites(ctx, testInstance, nil, false, tt.choice)
		require.NoError(t, err, tt.choice)
		require.Len(t, results, 1, tt.choice)
		assert.Equal(t, SendSent, results[0].Status, tt.choice)
		require.Len(t, recorder.sent, 1, tt.choice)
		assert.Equal(t, tt.subject, recorder.sent[0].Subject, tt.choice)
		assert.Equal(t, tt.body, recorder.sent[0].Body, tt.choice)
	}
}

// With no language named and no stored template, the invitation is the
// bilingual text sent before templates had a language.
func TestSendInvites_NoLanguageSendsTheBilingualDefault(t *testing.T) {
	service := newTemplateService(t)
	recorder := &emailRecorder{}
	service.Sender.Mail = recorder.send
	_, err := service.SendInvites(context.Background(), testInstance, nil, false, "")
	require.NoError(t, err)
	require.Len(t, recorder.sent, 1)
	want := memberinvite.Message(
		memberinvite.Compose(memberinvite.DefaultTemplate(memberinvite.LanguageFrench), memberinvite.DefaultTemplate(memberinvite.LanguageEnglish)),
		appuser.Invitee{Email: "zoe@example.com", Name: "Zoé"}, testURL, recorder.sent[0].From, recorder.sent[0].Date)
	assert.Equal(t, want, recorder.sent[0])
	assert.Equal(t, "Invitation à Maurice / Invitation to Maurice", recorder.sent[0].Subject)
	assert.True(t, strings.HasPrefix(recorder.sent[0].Body, "Bonjour Zoé,\n"))
	assert.Contains(t, recorder.sent[0].Body, "\n\n--\n\nHi Zoé,\n")
}

// The template is read once per call: one changed while the call sends
// reaches only the next call.
func TestSendInvites_ReadsTheTemplateOncePerCall(t *testing.T) {
	sender, _ := newThreeInvitees(t)
	service := NewService(sender.Pool, readyConfig(), nil)
	ctx := context.Background()
	fr := memberinvite.LanguageFrench
	_, err := service.SetInviteTemplate(ctx, testInstance, fr, storedTemplate, t0)
	require.NoError(t, err)
	changed := memberinvite.Template{Subject: "Changed", Body: "{{url}}"}
	var subjects []string
	service.Sender.Mail = func(ctx context.Context, e notify.Email) error {
		subjects = append(subjects, e.Subject)
		if len(subjects) == 1 {
			_, err := service.SetInviteTemplate(ctx, testInstance, fr, changed, t0)
			return err
		}
		return nil
	}
	_, err = service.SendInvites(ctx, testInstance, nil, false, memberinvite.ChoiceFrench)
	require.NoError(t, err)
	assert.Equal(t, []string{"Pour ", "Pour ", "Pour "}, subjects)

	_, err = service.SendInvites(ctx, testInstance, []string{"a@example.com"}, true, memberinvite.ChoiceFrench)
	require.NoError(t, err)
	assert.Equal(t, []string{"Pour ", "Pour ", "Pour ", "Changed"}, subjects)
}
