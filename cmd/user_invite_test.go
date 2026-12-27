package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/notify"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validSendInvitesSettings() sendInvitesSettings {
	return sendInvitesSettings{
		instance:    "maurice-test",
		membersPath: "members.yaml",
		url:         "https://maurice.example.com",
		from:        "maurice@example.com",
		smtp:        notify.SMTPConfig{Host: "smtp.example.com", Port: config.DefaultSMTPPort, Timeout: config.DefaultSMTPTimeout},
	}
}

func TestSendInvitesSettings_Validate(t *testing.T) {
	require.NoError(t, validSendInvitesSettings().validate())

	cases := map[string]struct {
		edit func(*sendInvitesSettings)
		want string
	}{
		"no instance": {func(s *sendInvitesSettings) { s.instance = "" }, "--instance is required"},
		"no members":  {func(s *sendInvitesSettings) { s.membersPath = "" }, "--maurice-members is required"},
		"no url":      {func(s *sendInvitesSettings) { s.url = "" }, "--invite-url: invite url \"\" is not an absolute http(s) URL"},
		"no smtp":     {func(s *sendInvitesSettings) { s.smtp.Host = "" }, "smtp host is empty"},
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

func TestRunUserSendInvites_NoInvitee(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	path := filepath.Join(t.TempDir(), "members.yaml")
	require.NoError(t, os.WriteFile(path, []byte("eric@example.com: {name: Eric}\n"), 0o600))
	viper.Set(config.FlagInstance, "maurice-test")
	viper.Set(config.FlagMauriceMembers, path)
	viper.Set(config.FlagInviteURL, "https://maurice.example.com")
	viper.Set(config.FlagInviteDryRun, true)

	var out bytes.Buffer
	require.NoError(t, runUserSendInvites(context.Background(), &out))
	assert.Equal(t, "No entry of "+path+" has send_invite: true.\n", out.String())
}

func TestRunUserSendInvites_RefusesBadSettingsBeforeReadingMembers(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set(config.FlagMauriceMembers, filepath.Join(t.TempDir(), "missing.yaml"))
	viper.Set(config.FlagInviteURL, "https://maurice.example.com")
	viper.Set(config.FlagInviteDryRun, true)
	var out bytes.Buffer
	require.EqualError(t, runUserSendInvites(context.Background(), &out), "--instance is required")
	assert.Empty(t, out.String())
}

func TestPrintInviteOutcomes(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, printInviteOutcomes(&buf, []memberinvite.Outcome{
		{Invitee: appuser.Invitee{Email: "eric@example.com", Name: "Eric"}, Status: memberinvite.StatusAlreadySent,
			SentAt: time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)},
		{Invitee: appuser.Invitee{Email: "zoe@example.com"}, Status: memberinvite.StatusFailed, Err: errors.New("554 refused")},
	}))
	assert.Equal(t, `EMAIL             NAME  STATUS        SENT_AT               ERROR
eric@example.com  Eric  already_sent  2026-12-27T18:00:00Z  
zoe@example.com         failed        -                     554 refused
`, buf.String())
}

func TestSendInvites_FailsWhenAnInvitationFailed(t *testing.T) {
	pool := pgtest.Open(t, "app_member_invites")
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
	require.NoError(t, sendInvites(context.Background(), &out, inviter, invitees, true))
	assert.Contains(t, out.String(), "eric@example.com  Eric  pending")
	assert.Empty(t, sent, "a dry run sends nothing")

	out.Reset()
	err := sendInvites(context.Background(), &out, inviter, invitees, false)
	require.EqualError(t, err, "1 of 2 invitations could not be sent; see the table above")
	assert.Equal(t, []string{"eric@example.com"}, sent)
	assert.Contains(t, out.String(), "eric@example.com  Eric  sent    2026-12-27T18:00:00Z")
	assert.Contains(t, out.String(), "554 refused")
}

func TestSendInvites_PrintsOutcomesBeforeARunError(t *testing.T) {
	pool := pgtest.Open(t, "app_member_invites")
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
	err := sendInvites(ctx, &out, inviter, invitees, false)
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "invite zoe@example.com: ")
	assert.Equal(t, []string{"eric@example.com"}, sent)
	assert.Equal(t, `EMAIL             NAME  STATUS  SENT_AT               ERROR
eric@example.com  Eric  sent    2026-12-27T18:00:00Z  
`, out.String(), "the outcomes before the error are printed")
}
