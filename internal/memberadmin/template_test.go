package memberadmin

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/notify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var storedTemplate = memberinvite.Template{Subject: "Pour {{name}}", Body: "{{greeting_en}} {{url}} ({{email}})"}

// newTemplateService seeds testInstance's members: zoe (named, active,
// marked invite) and max (no name, not marked invite).
func newTemplateService(t *testing.T) Service {
	t.Helper()
	store, seed := openStore(t)
	seed.member(testInstance, appuser.MemberEntry{Email: "zoe@example.com", Member: appuser.Member{Name: "Zoé", Invite: true, Active: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "max@example.com"})
	return NewService(store.pool, readyConfig(), nil)
}

func TestInviteTemplate_SetReadReset(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	got, err := service.InviteTemplate(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, memberinvite.StoredTemplate{Template: memberinvite.DefaultTemplate(), IsDefault: true}, got)

	at := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	set, err := service.SetInviteTemplate(ctx, " "+testInstance+" ", storedTemplate, at)
	require.NoError(t, err)
	assert.Equal(t, memberinvite.StoredTemplate{Template: storedTemplate, UpdatedAt: &at}, set)
	got, err = service.InviteTemplate(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, set, got, "the instance name is trimmed")

	reset, err := service.ResetInviteTemplate(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, memberinvite.StoredTemplate{Template: memberinvite.DefaultTemplate(), IsDefault: true}, reset)
	got, err = service.InviteTemplate(ctx, testInstance)
	require.NoError(t, err)
	assert.True(t, got.IsDefault)
}

func TestInviteTemplate_RefusesAnEmptyInstance(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.InviteTemplate(ctx, " ")
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = service.SetInviteTemplate(ctx, "", storedTemplate, time.Now())
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = service.ResetInviteTemplate(ctx, "")
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = service.PreviewInvite(ctx, "", nil, nil, nil)
	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestSetInviteTemplate_RefusesInvalid(t *testing.T) {
	service := newTemplateService(t)
	_, err := service.SetInviteTemplate(context.Background(), testInstance,
		memberinvite.Template{Subject: "s", Body: "{{nom}} {{url}}"}, time.Now())
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.Contains(t, err.Error(), "unknown placeholder {{nom}} in the body")
}

func TestPreviewInvite_DraftForAMember(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.SetInviteTemplate(ctx, testInstance, storedTemplate, time.Now())
	require.NoError(t, err)

	preview, err := service.PreviewInvite(ctx, testInstance, new("ZOE@example.com"), new("Draft {{greeting_fr}}"), new("{{name}}: {{url}}"))
	require.NoError(t, err)
	assert.Equal(t, Preview{To: "zoe@example.com", Subject: "Draft Bonjour Zoé,", Body: "Zoé: " + testURL}, preview)

	got, err := service.InviteTemplate(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, storedTemplate, got.Template, "a preview stores nothing")
}

// A part left out comes from the stored template; any member is previewed,
// marked invite or not.
func TestPreviewInvite_PartsFromTheStoredTemplate(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.SetInviteTemplate(ctx, testInstance, storedTemplate, time.Now())
	require.NoError(t, err)

	preview, err := service.PreviewInvite(ctx, testInstance, new("max@example.com"), nil, new("new {{url}}"))
	require.NoError(t, err)
	assert.Equal(t, Preview{To: "max@example.com", Subject: "Pour ", Body: "new " + testURL}, preview)

	preview, err = service.PreviewInvite(ctx, testInstance, new("max@example.com"), new("new subject"), nil)
	require.NoError(t, err)
	assert.Equal(t, Preview{To: "max@example.com", Subject: "new subject", Body: "Hi, " + testURL + " (max@example.com)"}, preview)
}

func TestPreviewInvite_SampleWithTheDefault(t *testing.T) {
	service := newTemplateService(t)
	preview, err := service.PreviewInvite(context.Background(), testInstance, nil, nil, nil)
	require.NoError(t, err)
	subject, body := memberinvite.DefaultTemplate().Render(SampleInvitee, testURL)
	assert.Equal(t, Preview{To: "jean@example.com", Subject: subject, Body: body, Sample: true}, preview)
	assert.Contains(t, preview.Body, "Bonjour Jean,\n")
}

func TestPreviewInvite_Refusals(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.PreviewInvite(ctx, testInstance, new("nobody@example.com"), nil, nil)
	require.ErrorIs(t, err, ErrMemberNotFound)
	assert.EqualError(t, err, "member not found: nobody@example.com on maurice-test")

	_, err = service.PreviewInvite(ctx, testInstance, new("  "), nil, nil)
	require.ErrorIs(t, err, ErrInvalidEmail)

	_, err = service.PreviewInvite(ctx, testInstance, nil, nil, new("no link"))
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.EqualError(t, err, "invalid invitation template: the body must contain {{url}}")

	_, err = service.PreviewInvite(ctx, testInstance, nil, new("two\nlines"), nil)
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)

	_, err = service.PreviewInvite(ctx, testInstance, nil, new(""), nil)
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.EqualError(t, err, "invalid invitation template: the subject is empty", "an empty draft part is refused, not taken as left out")

	_, err = service.PreviewInvite(ctx, testInstance, nil, nil, new(""))
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.EqualError(t, err, "invalid invitation template: the body is empty")

	_, err = service.PreviewInvite(ctx, otherInstance, nil, nil, nil)
	require.ErrorIs(t, err, ErrInviteURLNotConfigured)
	assert.EqualError(t, err, "no invite url for the instance: maurice-other (--invite-urls)")
}

// A stored row Validate refuses fails a preview that takes a part from it,
// never one whose draft gives both parts.
func TestPreviewInvite_OverAnInvalidStoredTemplate(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.Sender.Pool.Exec(ctx,
		`INSERT INTO app_member_invite_templates (instance, subject, body, updated_at) VALUES ($1, 's', 'no link', now())`, testInstance)
	require.NoError(t, err)

	_, err = service.PreviewInvite(ctx, testInstance, nil, new("draft"), nil)
	require.ErrorIs(t, err, memberinvite.ErrInvalidTemplate)
	assert.EqualError(t, err, "stored invitation template of maurice-test: invalid invitation template: the body must contain {{url}}")

	preview, err := service.PreviewInvite(ctx, testInstance, nil, new("draft"), new("{{url}}"))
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

func TestSendInvites_UsesTheStoredTemplate(t *testing.T) {
	service := newTemplateService(t)
	ctx := context.Background()
	_, err := service.SetInviteTemplate(ctx, testInstance, storedTemplate, time.Now())
	require.NoError(t, err)
	recorder := &emailRecorder{}
	service.Sender.Mail = recorder.send

	results, err := service.SendInvites(ctx, testInstance, nil, false)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, SendSent, results[0].Status)
	require.Len(t, recorder.sent, 1)
	assert.Equal(t, "Pour Zoé", recorder.sent[0].Subject)
	assert.Equal(t, "Hi Zoé, "+testURL+" (zoe@example.com)", recorder.sent[0].Body)
}

// The template is read once per call: one changed while the call sends
// reaches only the next call.
func TestSendInvites_ReadsTheTemplateOncePerCall(t *testing.T) {
	sender, _ := newThreeInvitees(t)
	service := NewService(sender.Pool, readyConfig(), nil)
	ctx := context.Background()
	_, err := service.SetInviteTemplate(ctx, testInstance, storedTemplate, t0)
	require.NoError(t, err)
	changed := memberinvite.Template{Subject: "Changed", Body: "{{url}}"}
	var subjects []string
	service.Sender.Mail = func(ctx context.Context, e notify.Email) error {
		subjects = append(subjects, e.Subject)
		if len(subjects) == 1 {
			_, err := service.SetInviteTemplate(ctx, testInstance, changed, t0)
			return err
		}
		return nil
	}
	_, err = service.SendInvites(ctx, testInstance, nil, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"Pour ", "Pour ", "Pour "}, subjects)

	_, err = service.SendInvites(ctx, testInstance, []string{"a@example.com"}, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"Pour ", "Pour ", "Pour ", "Changed"}, subjects)
}
