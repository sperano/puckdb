package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/notify"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validSendInvitesSettings() sendInvitesSettings {
	return sendInvitesSettings{
		instance: "maurice-test",
		url:      "https://maurice.example.com",
		from:     "maurice@example.com",
		smtp:     notify.SMTPConfig{Host: "smtp.example.com", Port: config.DefaultSMTPPort, Timeout: config.DefaultSMTPTimeout},
	}
}

func TestSendInvitesSettings_Validate(t *testing.T) {
	require.NoError(t, validSendInvitesSettings().validate())

	cases := map[string]struct {
		edit func(*sendInvitesSettings)
		want string
	}{
		"no instance": {func(s *sendInvitesSettings) { s.instance = "" }, "--instance is required"},
		"no url":      {func(s *sendInvitesSettings) { s.url = "" }, "--invite-url: invite url \"\" is not an absolute http(s) URL"},
		"no smtp":     {func(s *sendInvitesSettings) { s.smtp.Host = "" }, "smtp host is empty"},
		"bad recipes": {func(s *sendInvitesSettings) { s.recipes = "maurice-test" },
			`--maurice-access-recipes: "maurice-test" is not instance=recipe`},
		"bad language": {func(s *sendInvitesSettings) { s.language = "de" },
			`--language: language "de": want fr, en or both`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := validSendInvitesSettings()
			tc.edit(&s)
			require.EqualError(t, s.validate(), tc.want)
		})
	}

	dry := validSendInvitesSettings()
	dry.dryRun, dry.smtp = true, notify.SMTPConfig{}
	assert.NoError(t, dry.validate(), "a dry run needs no SMTP server")
}

func TestRunUserSendInvites_RefusesBadSettingsBeforeTheDatabase(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set(config.FlagInstance, "  ")
	viper.Set(config.FlagInviteURL, "https://maurice.example.com")
	viper.Set(config.FlagInviteDryRun, true)
	var out bytes.Buffer
	require.EqualError(t, runUserSendInvites(context.Background(), &out), "--instance is required")
	assert.Empty(t, out.String())
}

func TestParseResend(t *testing.T) {
	assert.Equal(t, map[string]bool{}, parseResend(""))
	assert.Equal(t, map[string]bool{"eric@example.com": true, "zoe@example.com": true},
		parseResend(" Eric@Example.com, ,zoe@example.com,"), "trimmed, lower-cased, empty items skipped")
}

func TestCheckResend(t *testing.T) {
	invitees := []appuser.Invitee{{Email: "eric@example.com"}}
	require.NoError(t, checkResend(map[string]bool{"eric@example.com": true}, invitees))
	require.NoError(t, checkResend(map[string]bool{}, nil))
	require.EqualError(t, checkResend(map[string]bool{"zoe@example.com": true, "eric@example.com": true, "jean@example.com": true}, invitees),
		"--invite-resend: not a member marked invite: jean@example.com, zoe@example.com")
}

// storeMembers stores the members of yaml as instance's.
func storeMembers(t *testing.T, pool *pgxpool.Pool, instance, yaml string) {
	t.Helper()
	members, err := appuser.ParseMembers([]byte(yaml))
	require.NoError(t, err)
	store, err := appuser.NewPGStore(pool, instance, appuser.SessionIdleTimeout)
	require.NoError(t, err)
	_, err = store.ImportMembers(context.Background(), members)
	require.NoError(t, err)
}

func TestSendInstanceInvites_ReadsTheInstancesInvitees(t *testing.T) {
	pool := pgtest.Open(t, "app_members", "app_member_invites", "app_member_invite_templates")
	storeMembers(t, pool, "maurice-test", `
Eric@Example.com: {name: Eric, send_invite: true, active: true}
jean@example.com: {name: Jean}
`)
	storeMembers(t, pool, "puckdb", "zoe@example.com: {send_invite: true, active: true}\n")
	var sent []string
	mail := func(_ context.Context, e notify.Email) error {
		sent = append(sent, e.To[0])
		return nil
	}
	settings := validSendInvitesSettings()
	settings.resend = map[string]bool{}

	var out bytes.Buffer
	require.NoError(t, sendInstanceInvites(context.Background(), &out, pool, settings, mail))
	assert.Equal(t, []string{"eric@example.com"}, sent, "only the instance's members marked invite")

	settings.resend = map[string]bool{"jean@example.com": true}
	out.Reset()
	require.EqualError(t, sendInstanceInvites(context.Background(), &out, pool, settings, mail),
		"--invite-resend: not a member marked invite: jean@example.com")
	assert.Empty(t, out.String())

	settings.resend = map[string]bool{"eric@example.com": true}
	require.NoError(t, sendInstanceInvites(context.Background(), &out, pool, settings, mail))
	assert.Equal(t, []string{"eric@example.com", "eric@example.com"}, sent)
	assert.Contains(t, out.String(), "eric@example.com  Eric  resent  ")
	assert.Contains(t, out.String(), "  2  ", "the second send is counted")

	settings.instance = "maurice-empty"
	settings.resend = map[string]bool{}
	out.Reset()
	require.NoError(t, sendInstanceInvites(context.Background(), &out, pool, settings, mail))
	assert.Equal(t, "No member of instance maurice-empty is marked invite.\n", out.String())
}

// `puckdb user send-invites` sends the instance's stored templates in
// --language: French, English, or both composed (the default, also when
// --language is empty).
func TestSendInstanceInvites_UsesTheStoredTemplateInTheLanguage(t *testing.T) {
	pool := pgtest.Open(t, "app_members", "app_member_invites", "app_member_invite_templates")
	storeMembers(t, pool, "maurice-test", "eric@example.com: {name: Eric, send_invite: true, active: true}\n")
	store := memberinvite.NewPGStore(pool)
	french := memberinvite.Template{Subject: "Allô {{name}}", Body: "{{greeting_fr}} {{url}}"}
	english := memberinvite.Template{Subject: "Hello {{name}}", Body: "{{greeting_en}} {{url}}"}
	_, err := store.SetTemplate(context.Background(), "maurice-test", memberinvite.LanguageFrench, french, time.Now())
	require.NoError(t, err)
	_, err = store.SetTemplate(context.Background(), "maurice-test", memberinvite.LanguageEnglish, english, time.Now())
	require.NoError(t, err)
	tests := []struct {
		language string
		subject  string
		body     string
	}{
		{"fr", "Allô Eric", "Bonjour Eric, https://maurice.example.com"},
		{"EN", "Hello Eric", "Hi Eric, https://maurice.example.com"},
		{config.DefaultInviteLanguage, "Allô Eric / Hello Eric",
			"Bonjour Eric, https://maurice.example.com\n\n--\n\nHi Eric, https://maurice.example.com"},
		{"", "Allô Eric / Hello Eric",
			"Bonjour Eric, https://maurice.example.com\n\n--\n\nHi Eric, https://maurice.example.com"},
	}
	for _, tt := range tests {
		var sent []notify.Email
		mail := func(_ context.Context, e notify.Email) error {
			sent = append(sent, e)
			return nil
		}
		settings := validSendInvitesSettings()
		settings.resend = map[string]bool{"eric@example.com": true}
		settings.language = tt.language

		require.NoError(t, sendInstanceInvites(context.Background(), &bytes.Buffer{}, pool, settings, mail), tt.language)
		require.Len(t, sent, 1, tt.language)
		assert.Equal(t, tt.subject, sent[0].Subject, tt.language)
		assert.Equal(t, tt.body, sent[0].Body, tt.language)
	}
}

// With no stored template and the default --language, the invitation is
// the bilingual text sent before templates had a language.
func TestSendInstanceInvites_DefaultLanguageSendsTheBilingualDefault(t *testing.T) {
	pool := pgtest.Open(t, "app_members", "app_member_invites", "app_member_invite_templates")
	storeMembers(t, pool, "maurice-test", "eric@example.com: {name: Eric, send_invite: true, active: true}\n")
	var sent []notify.Email
	mail := func(_ context.Context, e notify.Email) error {
		sent = append(sent, e)
		return nil
	}
	settings := validSendInvitesSettings()
	settings.resend = map[string]bool{}
	settings.language = config.DefaultInviteLanguage
	require.NoError(t, sendInstanceInvites(context.Background(), &bytes.Buffer{}, pool, settings, mail))
	require.Len(t, sent, 1)
	assert.Equal(t, "Invitation à Maurice / Invitation to Maurice", sent[0].Subject)
	assert.Equal(t, `Bonjour Eric,

Tu es invité·e à essayer Maurice, l'assistant hockey du pool :
https://maurice.example.com

Connecte-toi avec cette adresse courriel (eric@example.com).

--

Hi Eric,

You are invited to try Maurice, the pool's hockey assistant:
https://maurice.example.com

Sign in with this email address (eric@example.com).
`, sent[0].Body)
}

// On a gated instance, a member Cloudflare Access does not admit yet is
// named and not invited, even resent; once the apply is recorded, they are.
func TestSendInstanceInvites_HoldsBackPendingAccess(t *testing.T) {
	pool := pgtest.Open(t, "app_members", "app_member_invites", "app_member_access_grants", "app_member_access_applies", "app_member_invite_templates")
	storeMembers(t, pool, "maurice-test", `
eric@example.com: {name: Eric, send_invite: true, active: true}
jean@example.com: {name: Jean, send_invite: true, active: true}
`)
	store := memberadmin.NewPGStore(pool)
	ctx := context.Background()
	_, err := store.RecordAccess(ctx, "maurice-test", []string{"eric@example.com"}, time.Now())
	require.NoError(t, err)
	var sent []string
	mail := func(_ context.Context, e notify.Email) error {
		sent = append(sent, e.To[0])
		return nil
	}
	settings := validSendInvitesSettings()
	settings.recipes = "maurice-test=just cloudflared"
	settings.resend = map[string]bool{}

	var out bytes.Buffer
	require.NoError(t, sendInstanceInvites(ctx, &out, pool, settings, mail))
	assert.Equal(t, []string{"eric@example.com"}, sent)
	assert.Contains(t, out.String(), "Not invited, Cloudflare Access does not admit them yet (run just cloudflared first): jean@example.com\n")

	settings.resend = map[string]bool{"jean@example.com": true}
	out.Reset()
	require.NoError(t, sendInstanceInvites(ctx, &out, pool, settings, mail))
	assert.Equal(t, []string{"eric@example.com"}, sent, "not resent either")
	assert.Contains(t, out.String(), "(run just cloudflared first): jean@example.com")

	_, err = store.RecordAccess(ctx, "maurice-test", []string{"eric@example.com", "jean@example.com"}, time.Now())
	require.NoError(t, err)
	settings.resend = map[string]bool{}
	out.Reset()
	require.NoError(t, sendInstanceInvites(ctx, &out, pool, settings, mail))
	assert.Equal(t, []string{"eric@example.com", "jean@example.com"}, sent, "sent once the apply is recorded")
	assert.NotContains(t, out.String(), "Not invited")

	settings.recipes = "other-instance=just cloudflared"
	storeMembers(t, pool, "maurice-test", "new@example.com: {send_invite: true, active: true}\n")
	out.Reset()
	require.NoError(t, sendInstanceInvites(ctx, &out, pool, settings, mail))
	assert.Equal(t, "new@example.com", sent[len(sent)-1], "an unlisted instance holds nothing back")
}

// An inactive member marked invite is named and not invited, even resent,
// on an instance no recipe gates.
func TestSendInstanceInvites_HoldsBackInactive(t *testing.T) {
	pool := pgtest.Open(t, "app_members", "app_member_invites", "app_member_invite_templates")
	storeMembers(t, pool, "maurice-test", `
eric@example.com: {name: Eric, send_invite: true, active: true}
jean@example.com: {name: Jean, send_invite: true}
`)
	var sent []string
	mail := func(_ context.Context, e notify.Email) error {
		sent = append(sent, e.To[0])
		return nil
	}
	settings := validSendInvitesSettings()
	settings.resend = map[string]bool{}
	ctx := context.Background()

	var out bytes.Buffer
	require.NoError(t, sendInstanceInvites(ctx, &out, pool, settings, mail))
	assert.Equal(t, []string{"eric@example.com"}, sent)
	assert.Contains(t, out.String(), "Not invited, inactive (make them active with user set-active first): jean@example.com\n")

	settings.resend = map[string]bool{"jean@example.com": true}
	out.Reset()
	require.NoError(t, sendInstanceInvites(ctx, &out, pool, settings, mail))
	assert.Equal(t, []string{"eric@example.com"}, sent, "not resent either")
	assert.Contains(t, out.String(), "Not invited, inactive (make them active with user set-active first): jean@example.com\n")
	assert.Contains(t, out.String(), "eric@example.com  Eric  already_sent  ")
	assert.NotContains(t, out.String(), "jean@example.com  Jean", "jean is not in the outcomes")
}

func TestPrintInviteOutcomes(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, printInviteOutcomes(&buf, []memberinvite.Outcome{
		{Invitee: appuser.Invitee{Email: "eric@example.com", Name: "Eric"}, Status: memberinvite.StatusAlreadySent,
			SentAt: time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC), Sends: 2},
		{Invitee: appuser.Invitee{Email: "zoe@example.com"}, Status: memberinvite.StatusFailed, Err: errors.New("554 refused")},
	}))
	assert.Equal(t, `EMAIL             NAME  STATUS        SENT_AT               SENDS  ERROR
eric@example.com  Eric  already_sent  2026-12-27T18:00:00Z  2      
zoe@example.com         failed        -                     0      554 refused
`, buf.String())
}

func TestSendInvites_FailsWhenAnInvitationFailed(t *testing.T) {
	pool := pgtest.Open(t, "app_member_invites", "app_member_invite_templates")
	at := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	var sent []string
	inviter := memberinvite.Inviter{
		Store: memberinvite.NewPGStore(pool),
		Mail: func(_ context.Context, e notify.Email) error {
			if e.To[0] == "zoe@example.com" {
				return errors.New("554 refused")
			}
			sent = append(sent, e.To[0])
			return nil
		},
		Instance: "maurice-test", URL: "https://maurice.example.com", From: "maurice@example.com",
		Now: func() time.Time { return at },
	}
	invitees := []appuser.Invitee{{Email: "eric@example.com", Name: "Eric"}, {Email: "zoe@example.com"}}

	var out bytes.Buffer
	require.NoError(t, sendInvites(context.Background(), &out, inviter, invitees, nil, true))
	assert.Contains(t, out.String(), "eric@example.com  Eric  pending")
	assert.Empty(t, sent, "a dry run sends nothing")

	out.Reset()
	err := sendInvites(context.Background(), &out, inviter, invitees, nil, false)
	require.EqualError(t, err, "1 of 2 invitations could not be sent; see the table above")
	assert.Equal(t, []string{"eric@example.com"}, sent)
	assert.Contains(t, out.String(), "eric@example.com  Eric  sent    2026-12-27T18:00:00Z")
	assert.Contains(t, out.String(), "554 refused")
}

func TestSendInvites_PrintsOutcomesBeforeARunError(t *testing.T) {
	pool := pgtest.Open(t, "app_member_invites", "app_member_invite_templates")
	at := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var sent []string
	calls := 0
	inviter := memberinvite.Inviter{
		Store: memberinvite.NewPGStore(pool),
		Mail: func(_ context.Context, e notify.Email) error {
			sent = append(sent, e.To[0])
			return nil
		},
		Instance: "maurice-test", URL: "https://maurice.example.com", From: "maurice@example.com",
		Now: func() time.Time {
			if calls++; calls == 2 {
				cancel() // the second invite fails in the database
			}
			return at
		},
	}
	invitees := []appuser.Invitee{{Email: "eric@example.com", Name: "Eric"}, {Email: "zoe@example.com"}}

	var out bytes.Buffer
	err := sendInvites(ctx, &out, inviter, invitees, nil, false)
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "invite zoe@example.com: ")
	assert.Equal(t, []string{"eric@example.com"}, sent)
	assert.Equal(t, `EMAIL             NAME  STATUS  SENT_AT               SENDS  ERROR
eric@example.com  Eric  sent    2026-12-27T18:00:00Z  1      
`, out.String(), "the outcomes before the error are printed")
}
