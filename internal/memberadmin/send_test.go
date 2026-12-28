package memberadmin

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/notify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// smtpReady is SMTP settings Validate accepts; the tests never dial it.
var smtpReady = notify.SMTPConfig{Host: "smtp.example.com", Port: 587, Timeout: time.Second}

// recordingMailer records each recipient and refuses those in fail.
type recordingMailer struct {
	mu   sync.Mutex
	to   []string
	fail map[string]error
}

func (m *recordingMailer) send(_ context.Context, e notify.Email) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail[e.To[0]]; err != nil {
		return err
	}
	m.to = append(m.to, e.To...)
	return nil
}

func (m *recordingMailer) recipients() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.to)
}

// newSender seeds testInstance's members: eric and jean marked invite
// (eric invited already), zoe not.
func newSender(t *testing.T, mailer *recordingMailer) Sender {
	t.Helper()
	store, seed := openStore(t)
	seed.member(testInstance, appuser.MemberEntry{Email: "eric@example.com", Member: appuser.Member{Name: "Éric", Invite: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{Invite: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "zoe@example.com"})
	seed.invite(testInstance, "eric@example.com", t0.Add(-time.Hour), t0.Add(-time.Hour), 1)
	return Sender{Pool: store.pool, Config: readyConfig(), Mail: mailer.send, Now: func() time.Time { return t0 }}
}

func TestSendInvites_PendingByDefault(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	results, err := sender.SendInvites(context.Background(), testInstance, nil, false)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "eric@example.com", Status: SendSkipped, SkipReason: SkipAlreadySent, SentAt: t0.Add(-time.Hour), Sends: 1},
		{Email: "jean@example.com", Status: SendSent, SentAt: t0, Sends: 1},
	}, results, "zoe is not marked invite, so not listed")
	assert.Equal(t, []string{"jean@example.com"}, mailer.recipients())

	results, err = sender.SendInvites(context.Background(), testInstance, nil, false)
	require.NoError(t, err)
	assert.Equal(t, SendSkipped, results[1].Status, "a second call sends nothing")
	assert.Len(t, mailer.recipients(), 1)
}

func TestSendInvites_NamedEmails(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	results, err := sender.SendInvites(context.Background(), testInstance,
		[]string{" Jean@Example.com", "zoe@example.com", "bob@example.com", "eric@example.com", "jean@example.com"}, false)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "jean@example.com", Status: SendSent, SentAt: t0, Sends: 1},
		{Email: "zoe@example.com", Status: SendSkipped, SkipReason: SkipNotMarkedInvite},
		{Email: "bob@example.com", Status: SendSkipped, SkipReason: SkipNotMember},
		{Email: "eric@example.com", Status: SendSkipped, SkipReason: SkipAlreadySent, SentAt: t0.Add(-time.Hour), Sends: 1},
	}, results, "one result per distinct email, in order")
	assert.Equal(t, []string{"jean@example.com"}, mailer.recipients())
}

func TestSendInvites_ResendNamedOnly(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	results, err := sender.SendInvites(context.Background(), testInstance, []string{"eric@example.com"}, true)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{{Email: "eric@example.com", Status: SendSent, SentAt: t0, Sends: 2}}, results)
	assert.Equal(t, []string{"eric@example.com"}, mailer.recipients(), "jean, not named, is not sent")

	_, err = sender.SendInvites(context.Background(), testInstance, nil, true)
	require.ErrorIs(t, err, ErrInvalidArgument)
	assert.EqualError(t, err, "invalid argument: resend needs the emails to send again")
}

func TestSendInvites_FailedEmailIsReportedAndNotRecorded(t *testing.T) {
	mailer := &recordingMailer{fail: map[string]error{"jean@example.com": errors.New("550 mailbox unavailable")}}
	sender := newSender(t, mailer)
	results, err := sender.SendInvites(context.Background(), testInstance, []string{"jean@example.com", "eric@example.com"}, true)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "jean@example.com", Status: SendFailed, Error: "550 mailbox unavailable"},
		{Email: "eric@example.com", Status: SendSent, SentAt: t0, Sends: 2},
	}, results, "the others are still tried")
	sent, err := memberinvite.NewPGStore(sender.Pool).Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.NotContains(t, sent, "jean@example.com")
}

func TestSendInvites_RefusedBeforeSending(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	ctx := context.Background()

	noSMTP := sender
	noSMTP.Config.SMTP = notify.SMTPConfig{}
	_, err := noSMTP.SendInvites(ctx, testInstance, nil, false)
	require.ErrorIs(t, err, ErrSMTPNotConfigured)

	_, err = sender.SendInvites(ctx, otherInstance, nil, false)
	require.ErrorIs(t, err, ErrInviteURLNotConfigured)

	_, err = sender.SendInvites(ctx, " ", nil, false)
	require.ErrorIs(t, err, ErrInvalidArgument)

	_, err = sender.SendInvites(ctx, testInstance, make([]string, MaxSendEmails+1), false)
	require.ErrorIs(t, err, ErrInvalidArgument)
	assert.EqualError(t, err, "invalid argument: 201 emails, at most 200")

	assert.Empty(t, mailer.recipients())
}

func TestSendInvites_FinishesAfterTheRequestEnds(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results, err := sender.SendInvites(ctx, testInstance, []string{"jean@example.com"}, false)
	require.NoError(t, err)
	assert.Equal(t, SendSent, results[0].Status)
	sent, err := memberinvite.NewPGStore(sender.Pool).Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, 1, sent["jean@example.com"].Sends, "the sent email is recorded")
}
