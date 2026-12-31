package memberadmin

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
	seed.member(testInstance, appuser.MemberEntry{Email: "eric@example.com", Member: appuser.Member{Name: "Éric", Invite: true, Active: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{Invite: true, Active: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "zoe@example.com"})
	seed.invite(testInstance, "eric@example.com", t0.Add(-time.Hour), t0.Add(-time.Hour), 1)
	return Sender{Pool: store.pool, Config: readyConfig(), Mail: mailer.send, Now: func() time.Time { return t0 }}
}

func TestSendInvites_PendingByDefault(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	results, err := sender.SendInvites(context.Background(), testInstance, nil, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "eric@example.com", Status: SendSkipped, SkipReason: SkipAlreadySent, SentAt: t0.Add(-time.Hour), Sends: 1},
		{Email: "jean@example.com", Status: SendSent, SentAt: t0, Sends: 1},
	}, results, "zoe is not marked invite, so not listed")
	assert.Equal(t, []string{"jean@example.com"}, mailer.recipients())

	results, err = sender.SendInvites(context.Background(), testInstance, nil, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, SendSkipped, results[1].Status, "a second call sends nothing")
	assert.Len(t, mailer.recipients(), 1)
}

func TestSendInvites_NamedEmails(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	results, err := sender.SendInvites(context.Background(), testInstance,
		[]string{" Jean@Example.com", "zoe@example.com", "bob@example.com", "eric@example.com", "jean@example.com"}, false, memberinvite.ChoiceBoth)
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
	results, err := sender.SendInvites(context.Background(), testInstance, []string{"eric@example.com"}, true, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{{Email: "eric@example.com", Status: SendSent, SentAt: t0, Sends: 2}}, results)
	assert.Equal(t, []string{"eric@example.com"}, mailer.recipients(), "jean, not named, is not sent")

	_, err = sender.SendInvites(context.Background(), testInstance, nil, true, memberinvite.ChoiceBoth)
	require.ErrorIs(t, err, ErrInvalidArgument)
	assert.EqualError(t, err, "invalid argument: resend needs the emails to send again")
}

func TestSendInvites_FailedEmailIsReportedAndNotRecorded(t *testing.T) {
	mailer := &recordingMailer{fail: map[string]error{"jean@example.com": errors.New("550 mailbox unavailable")}}
	sender := newSender(t, mailer)
	results, err := sender.SendInvites(context.Background(), testInstance, []string{"jean@example.com", "eric@example.com"}, true, memberinvite.ChoiceBoth)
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
	_, err := noSMTP.SendInvites(ctx, testInstance, nil, false, memberinvite.ChoiceBoth)
	require.ErrorIs(t, err, ErrSMTPNotConfigured)

	_, err = sender.SendInvites(ctx, otherInstance, nil, false, memberinvite.ChoiceBoth)
	require.ErrorIs(t, err, ErrInviteURLNotConfigured)

	_, err = sender.SendInvites(ctx, " ", nil, false, memberinvite.ChoiceBoth)
	require.ErrorIs(t, err, ErrInvalidArgument)

	_, err = sender.SendInvites(ctx, testInstance, make([]string, MaxSendEmails+1), false, memberinvite.ChoiceBoth)
	require.ErrorIs(t, err, ErrInvalidArgument)
	assert.EqualError(t, err, "invalid argument: 201 emails, at most 200")

	assert.Empty(t, mailer.recipients())
}

func TestSendInvites_FinishesAfterTheRequestEnds(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results, err := sender.SendInvites(ctx, testInstance, []string{"jean@example.com"}, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, SendSent, results[0].Status)
	sent, err := memberinvite.NewPGStore(sender.Pool).Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, 1, sent["jean@example.com"].Sends, "the sent email is recorded")
}

func TestSendInvites_EmailsLimits(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	ctx := context.Background()

	_, err := sender.SendInvites(ctx, testInstance, []string{"jean@example.com", "  "}, false, memberinvite.ChoiceBoth)
	require.ErrorIs(t, err, ErrInvalidEmail)
	assert.EqualError(t, err, "invalid email: emails[1] is blank")

	emails := make([]string, MaxSendEmails)
	for i := range emails {
		emails[i] = fmt.Sprintf("nobody%d@example.com", i)
	}
	results, err := sender.SendInvites(ctx, testInstance, emails, false, memberinvite.ChoiceBoth)
	require.NoError(t, err, "exactly MaxSendEmails is accepted")
	require.Len(t, results, MaxSendEmails)
	assert.Equal(t, SendResult{Email: "nobody199@example.com", Status: SendSkipped, SkipReason: SkipNotMember}, results[MaxSendEmails-1])
	assert.Empty(t, mailer.recipients())
}

// newThreeInvitees seeds a, b and c, all marked invite, none invited.
func newThreeInvitees(t *testing.T) (Sender, seeder) {
	t.Helper()
	store, seed := openStore(t)
	for _, email := range []string{"a@example.com", "b@example.com", "c@example.com"} {
		seed.member(testInstance, appuser.MemberEntry{Email: email, Member: appuser.Member{Invite: true, Active: true}})
	}
	return Sender{Pool: store.pool, Config: readyConfig(), Now: func() time.Time { return t0 }}, seed
}

func TestSendInvites_DatabaseErrorKeepsEveryResult(t *testing.T) {
	sender, _ := newThreeInvitees(t)
	var to []string
	sender.Mail = func(ctx context.Context, e notify.Email) error {
		to = append(to, e.To...)
		if e.To[0] != "b@example.com" {
			return nil
		}
		// Kill b's transaction, waiting for this send, so its commit fails.
		_, err := sender.Pool.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid()
			AND state = 'idle in transaction' AND query ILIKE '%app_member_invites%'`)
		return err
	}
	results, err := sender.SendInvites(context.Background(), testInstance,
		[]string{"a@example.com", "b@example.com", "c@example.com"}, false, memberinvite.ChoiceBoth)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invite b@example.com: commit member invite (the email was sent)")
	assert.Equal(t, []SendResult{
		{Email: "a@example.com", Status: SendSent, SentAt: t0, Sends: 1},
		{Email: "b@example.com", Status: SendFailed, Error: errTextStopped},
		{Email: "c@example.com", Status: SendFailed, Error: errTextNotAttempted},
	}, results)
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, to, "c is never sent")
	sent, err := memberinvite.NewPGStore(sender.Pool).Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, []string{"a@example.com"}, slices.Sorted(maps.Keys(sent)), "a stays recorded")
}

func TestSendInvites_NoSendStartsOnceTheBudgetPassed(t *testing.T) {
	sender, _ := newThreeInvitees(t)
	mailer := &recordingMailer{}
	sender.Mail = mailer.send
	sender.Budget = time.Minute
	// Each reading of the clock is 30 s after the last: the deadline (t0 +
	// 1 min), a's check (t0 + 30 s), a's date (t0 + 1 min), b's check
	// (t0 + 90 s, past the deadline).
	tick := t0.Add(-30 * time.Second)
	sender.Now = func() time.Time { tick = tick.Add(30 * time.Second); return tick }
	results, err := sender.SendInvites(context.Background(), testInstance, nil, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "a@example.com", Status: SendSent, SentAt: t0.Add(time.Minute), Sends: 1},
		{Email: "b@example.com", Status: SendFailed, Error: errTextOverBudget},
		{Email: "c@example.com", Status: SendFailed, Error: errTextOverBudget},
	}, results)
	assert.Equal(t, []string{"a@example.com"}, mailer.recipients())
}

func TestSendInvites_ZeroBudgetIsTheDefault(t *testing.T) {
	sender, _ := newThreeInvitees(t)
	mailer := &recordingMailer{}
	sender.Mail = mailer.send
	sender.Budget = 0
	// The clock's readings, in order: the deadline (t0 + DefaultSendBudget),
	// a's check and date (a second before it), b's check (at it); the last
	// reading repeats.
	beforeDeadline := t0.Add(DefaultSendBudget - time.Second)
	readings := []time.Time{t0, beforeDeadline, beforeDeadline, t0.Add(DefaultSendBudget)}
	sender.Now = func() time.Time {
		now := readings[0]
		if len(readings) > 1 {
			readings = readings[1:]
		}
		return now
	}
	results, err := sender.SendInvites(context.Background(), testInstance, nil, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "a@example.com", Status: SendSent, SentAt: beforeDeadline, Sends: 1},
		{Email: "b@example.com", Status: SendFailed, Error: errTextOverBudget},
		{Email: "c@example.com", Status: SendFailed, Error: errTextOverBudget},
	}, results)
	assert.Equal(t, []string{"a@example.com"}, mailer.recipients())
}
