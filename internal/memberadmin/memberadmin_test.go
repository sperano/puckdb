package memberadmin

import (
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)

func at(offset time.Duration) *time.Time {
	v := t0.Add(offset)
	return &v
}

func TestNormalize(t *testing.T) {
	t.Parallel()
	got, err := normalize(appuser.MemberEntry{Email: "  Jean@Example.com ", Member: appuser.Member{
		Name: "  Jean ", YahooEmail: " Jean.T@yahoo.ca ", Invite: true,
	}})
	require.NoError(t, err)
	assert.Equal(t, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{
		Name: "Jean", YahooEmail: "Jean.T@yahoo.ca", Invite: true,
	}}, got)

	for name, entry := range map[string]appuser.MemberEntry{
		"empty login email":      {Email: ""},
		"display name":           {Email: "Jean <jean@example.com>"},
		"not an address":         {Email: "jean"},
		"yahoo email not bare":   {Email: "jean@example.com", Member: appuser.Member{YahooEmail: "<j@yahoo.ca>"}},
		"yahoo email no address": {Email: "jean@example.com", Member: appuser.Member{YahooEmail: "yahoo"}},
	} {
		_, err := normalize(entry)
		assert.ErrorIs(t, err, ErrInvalidEmail, name)
	}
}

func TestPatchApply(t *testing.T) {
	t.Parallel()
	stored := appuser.Member{Name: "Jean", YahooEmail: "j@yahoo.ca", Invite: true}
	assert.Equal(t, stored, Patch{}.apply(stored), "an empty patch changes nothing")
	assert.Equal(t, appuser.Member{YahooEmail: "j@yahoo.ca", Invite: false},
		Patch{Name: new(""), Invite: new(false)}.apply(stored), "an empty name clears it")
	assert.Equal(t, appuser.Member{Name: "Jean", YahooEmail: "x@yahoo.ca", Invite: true},
		Patch{YahooEmail: new("x@yahoo.ca")}.apply(stored))
}

func TestLoggedInSinceLastInvite(t *testing.T) {
	t.Parallel()
	invited := &memberinvite.Record{FirstSentAt: t0.Add(-time.Hour), LastSentAt: t0, Sends: 2}
	tests := []struct {
		name   string
		member Member
		want   *bool
	}{
		{"never invited, logged in", Member{Login: Login{Users: 1, FirstLoginAt: at(time.Hour)}}, nil},
		{"invited, never logged in", Member{Invitation: invited}, new(false)},
		{"active before the last invite", Member{Invitation: invited,
			Login: Login{Users: 1, FirstLoginAt: at(-2 * time.Hour), LastActivityAt: at(-time.Minute)}}, new(false)},
		{"active after the last invite", Member{Invitation: invited,
			Login: Login{Users: 1, FirstLoginAt: at(-2 * time.Hour), LastActivityAt: at(time.Minute)}}, new(true)},
		{"first login after, no session", Member{Invitation: invited,
			Login: Login{Users: 1, FirstLoginAt: at(time.Minute)}}, new(true)},
		{"first login after the invite, older session", Member{Invitation: invited,
			Login: Login{Users: 1, FirstLoginAt: at(time.Minute), LastActivityAt: at(-time.Hour)}}, new(true)},
		{"active at the invite's instant", Member{Invitation: invited,
			Login: Login{Users: 1, FirstLoginAt: at(-time.Hour), LastActivityAt: at(0)}}, new(false)},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, tt.member.LoggedInSinceLastInvite(), tt.name)
	}
}

func TestParseInviteURLs(t *testing.T) {
	t.Parallel()
	urls, err := ParseInviteURLs(" maurice-crapettes = https://maurice.puckdb.ai ,, puckdb=http://maurice.lan/ ")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"maurice-crapettes": "https://maurice.puckdb.ai",
		"puckdb":            "http://maurice.lan/",
	}, urls)

	empty, err := ParseInviteURLs("")
	require.NoError(t, err)
	assert.Empty(t, empty)

	for list, want := range map[string]string{
		"https://maurice.puckdb.ai":     `"https://maurice.puckdb.ai" is not instance=url`,
		"=https://maurice.puckdb.ai":    `"=https://maurice.puckdb.ai" is not instance=url`,
		"a=maurice.puckdb.ai":           `instance a: invite url "maurice.puckdb.ai" is not an absolute http(s) URL`,
		"a=ftp://x.example.com":         `instance a: invite url "ftp://x.example.com" is not an absolute http(s) URL`,
		"a=https://x.ca,a=https://y.ca": "instance a is listed twice",
	} {
		_, err := ParseInviteURLs(list)
		assert.EqualError(t, err, want, list)
	}
}

func readyConfig() InviteConfig {
	return InviteConfig{
		SMTP: smtpReady,
		From: "maurice@example.com",
		URLs: map[string]string{testInstance: testURL},
	}
}

func TestInviteConfigReady(t *testing.T) {
	t.Parallel()
	url, err := readyConfig().ready(testInstance)
	require.NoError(t, err)
	assert.Equal(t, testURL, url)

	_, err = readyConfig().ready("other")
	require.ErrorIs(t, err, ErrInviteURLNotConfigured)
	assert.EqualError(t, err, "no invite url for the instance: other (--invite-urls)")

	noHost := readyConfig()
	noHost.SMTP.Host = ""
	_, err = noHost.ready(testInstance)
	require.ErrorIs(t, err, ErrSMTPNotConfigured)
	assert.EqualError(t, err, "smtp is not configured: smtp host is empty")

	noFrom := readyConfig()
	noFrom.From = ""
	_, err = noFrom.ready(testInstance)
	assert.EqualError(t, err, "smtp is not configured: no sender address (--smtp-from)")

	badFrom := readyConfig()
	badFrom.From = "maurice"
	_, err = badFrom.ready(testInstance)
	require.ErrorIs(t, err, ErrSMTPNotConfigured)
}

func TestInstanceName(t *testing.T) {
	t.Parallel()
	got, err := instanceName(" maurice ")
	require.NoError(t, err)
	assert.Equal(t, "maurice", got)
	_, err = instanceName("  ")
	assert.ErrorIs(t, err, ErrInvalidArgument)
}
