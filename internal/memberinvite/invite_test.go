package memberinvite

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/notify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testInstance = "maurice-test"
	testURL      = "https://maurice.example.com"
	testFrom     = "maurice@example.com"
)

var (
	zoe  = appuser.Invitee{Email: "zoe@example.com", Name: "Zoé"}
	eric = appuser.Invitee{Email: "eric@example.com", Name: "Eric"}
)

// recordingMailer records every email it is given and fails those to the
// addresses in fail.
type recordingMailer struct {
	mu   sync.Mutex
	sent []notify.Email
	fail map[string]error
}

func (m *recordingMailer) send(_ context.Context, e notify.Email) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail[e.To[0]]; err != nil {
		return err
	}
	m.sent = append(m.sent, e)
	return nil
}

func (m *recordingMailer) recipients() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var to []string
	for _, e := range m.sent {
		to = append(to, e.To...)
	}
	return to
}

func openStore(t *testing.T) (*pgxpool.Pool, *PGStore) {
	t.Helper()
	pool := pgtest.Open(t, "app_member_invites", "app_member_invite_templates")
	return pool, NewPGStore(pool)
}

func fixedClock(at time.Time) func() time.Time { return func() time.Time { return at } }

func newInviter(store *PGStore, mailer *recordingMailer, at time.Time) Inviter {
	return Inviter{Store: store, Mail: mailer.send, Instance: testInstance, URL: testURL, From: testFrom, Now: fixedClock(at)}
}

func TestInviter_SendsOnceAndRecords(t *testing.T) {
	_, store := openStore(t)
	mailer := &recordingMailer{}
	first := time.Date(2026, 12, 27, 18, 0, 0, 123456789, time.UTC)
	inviter := newInviter(store, mailer, first)

	outcomes, err := inviter.Send(context.Background(), []appuser.Invitee{eric}, nil)
	require.NoError(t, err)
	wantAt := first.Truncate(time.Microsecond)
	assert.Equal(t, []Outcome{{Invitee: eric, Status: StatusSent, SentAt: wantAt, Sends: 1}}, outcomes)
	require.Len(t, mailer.sent, 1)
	assert.Equal(t, Message(bilingualDefault(), eric, testURL, testFrom, wantAt), mailer.sent[0])

	second := wantAt.Add(time.Hour)
	inviter.Now = fixedClock(second)
	outcomes, err = inviter.Send(context.Background(), []appuser.Invitee{eric, zoe}, nil)
	require.NoError(t, err)
	assert.Equal(t, []Outcome{
		{Invitee: eric, Status: StatusAlreadySent, SentAt: wantAt, Sends: 1},
		{Invitee: zoe, Status: StatusSent, SentAt: second, Sends: 1},
	}, outcomes)
	assert.Equal(t, []string{"eric@example.com", "zoe@example.com"}, mailer.recipients(), "eric is not sent twice")

	sent, err := store.Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, map[string]Record{
		"eric@example.com": {FirstSentAt: wantAt, LastSentAt: wantAt, Sends: 1},
		"zoe@example.com":  {FirstSentAt: second, LastSentAt: second, Sends: 1},
	}, sent)
}

func TestInviter_InvitesArePerInstance(t *testing.T) {
	_, store := openStore(t)
	mailer := &recordingMailer{}
	at := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	inviter := newInviter(store, mailer, at)
	_, err := inviter.Send(context.Background(), []appuser.Invitee{eric}, nil)
	require.NoError(t, err)

	other := inviter
	other.Instance = "puckdb"
	outcomes, err := other.Send(context.Background(), []appuser.Invitee{eric}, nil)
	require.NoError(t, err)
	assert.Equal(t, StatusSent, outcomes[0].Status, "an invite to another instance does not count")
	assert.Len(t, mailer.sent, 2)
}

func TestInviter_FailedSendRecordsNothingAndGoesOn(t *testing.T) {
	_, store := openStore(t)
	refused := errors.New("554 recipient not verified")
	mailer := &recordingMailer{fail: map[string]error{"eric@example.com": refused}}
	at := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	inviter := newInviter(store, mailer, at)

	outcomes, err := inviter.Send(context.Background(), []appuser.Invitee{eric, zoe}, nil)
	require.NoError(t, err)
	assert.Equal(t, []Outcome{
		{Invitee: eric, Status: StatusFailed, Err: refused},
		{Invitee: zoe, Status: StatusSent, SentAt: at, Sends: 1},
	}, outcomes)
	assert.Equal(t, 1, Failed(outcomes))

	sent, err := store.Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, map[string]Record{"zoe@example.com": {FirstSentAt: at, LastSentAt: at, Sends: 1}}, sent,
		"the failed invite is not recorded")

	mailer.fail = nil
	outcomes, err = inviter.Send(context.Background(), []appuser.Invitee{eric}, nil)
	require.NoError(t, err)
	assert.Equal(t, StatusSent, outcomes[0].Status, "the next run tries the failed invitee again")
}

func TestInviter_Preview(t *testing.T) {
	_, store := openStore(t)
	mailer := &recordingMailer{}
	at := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	inviter := newInviter(store, mailer, at)
	_, err := inviter.Send(context.Background(), []appuser.Invitee{eric}, nil)
	require.NoError(t, err)

	outcomes, err := inviter.Preview(context.Background(), []appuser.Invitee{eric, zoe}, nil)
	require.NoError(t, err)
	assert.Equal(t, []Outcome{
		{Invitee: eric, Status: StatusAlreadySent, SentAt: at, Sends: 1},
		{Invitee: zoe, Status: StatusPending},
	}, outcomes)
	assert.Len(t, mailer.sent, 1, "a preview sends nothing")

	outcomes, err = inviter.Preview(context.Background(), []appuser.Invitee{eric, zoe}, map[string]bool{eric.Email: true})
	require.NoError(t, err)
	assert.Equal(t, []Outcome{
		{Invitee: eric, Status: StatusPending, SentAt: at, Sends: 1},
		{Invitee: zoe, Status: StatusPending},
	}, outcomes, "a resend is pending, with the last invite")
	assert.Len(t, mailer.sent, 1, "a preview of a resend sends nothing")
}

func TestInviter_ValidateRefusesBeforeSending(t *testing.T) {
	_, store := openStore(t)
	cases := map[string]struct {
		edit func(*Inviter)
		want string
	}{
		"no instance":    {func(in *Inviter) { in.Instance = "" }, "instance name is empty"},
		"relative url":   {func(in *Inviter) { in.URL = "maurice.example.com" }, "not an absolute http(s) URL"},
		"no sender":      {func(in *Inviter) { in.From = "" }, "no sender address"},
		"invalid sender": {func(in *Inviter) { in.From = "maurice" }, `sender "maurice"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mailer := &recordingMailer{}
			inviter := newInviter(store, mailer, time.Now())
			tc.edit(&inviter)
			_, err := inviter.Send(context.Background(), []appuser.Invitee{eric}, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.Empty(t, mailer.sent)
		})
	}
}

// concurrentDeliverTimeout bounds each wait of the concurrent Deliver test.
const concurrentDeliverTimeout = 10 * time.Second

func TestDeliver_ConcurrentDeliverWaitsAndSendsOnce(t *testing.T) {
	pool, store := openStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	inSend, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	// A failed assertion below still releases the first Deliver, so its row
	// lock never outlives the test and blocks the harness's cleanup.
	t.Cleanup(unblock)
	firstDone := make(chan error, 1)
	go func() {
		_, _, err := store.Deliver(ctx, testInstance, eric.Email, at, false, func(context.Context) error {
			close(inSend)
			<-release
			return nil
		})
		firstDone <- err
	}()
	select {
	case <-inSend:
	case err := <-firstDone:
		t.Fatalf("the first Deliver returned before sending: %v", err)
	case <-time.After(concurrentDeliverTimeout):
		t.Fatal("the first Deliver never reached its send")
	}

	type result struct {
		record    Record
		delivered bool
		err       error
	}
	secondDone := make(chan result, 1)
	var secondSends int
	go func() {
		record, delivered, err := store.Deliver(ctx, testInstance, eric.Email, at.Add(time.Hour), false, func(context.Context) error {
			secondSends++
			return nil
		})
		secondDone <- result{record, delivered, err}
	}()
	require.Eventually(t, func() bool {
		var waiting int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&waiting)
		return err == nil && waiting > 0
	}, concurrentDeliverTimeout, 10*time.Millisecond, "the second Deliver waits for the first's record")

	unblock()
	require.NoError(t, <-firstDone)
	second := <-secondDone
	require.NoError(t, second.err)
	assert.False(t, second.delivered)
	assert.Equal(t, Record{FirstSentAt: at, LastSentAt: at, Sends: 1}, second.record, "the first invite's record")
	assert.Zero(t, secondSends)
}

func TestInviter_DatabaseErrorStopsTheRun(t *testing.T) {
	_, store := openStore(t)
	mailer := &recordingMailer{}
	at := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inviter := newInviter(store, mailer, at)
	calls := 0
	inviter.Now = func() time.Time {
		// The second invite starts with a cancelled context, so its Deliver
		// fails in the database before any email.
		if calls++; calls == 2 {
			cancel()
		}
		return at
	}

	outcomes, err := inviter.Send(ctx, []appuser.Invitee{eric, zoe, {Email: "jean@example.com"}}, nil)
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "invite zoe@example.com: ")
	assert.Equal(t, []Outcome{{Invitee: eric, Status: StatusSent, SentAt: at, Sends: 1}}, outcomes, "the outcomes before the error")
	assert.Equal(t, []string{"eric@example.com"}, mailer.recipients(), "no invitee after the error is tried")

	sent, err := store.Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, map[string]Record{"eric@example.com": {FirstSentAt: at, LastSentAt: at, Sends: 1}}, sent)
}

func TestInviter_ResendSendsAgainAndCounts(t *testing.T) {
	_, store := openStore(t)
	mailer := &recordingMailer{}
	first := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	inviter := newInviter(store, mailer, first)
	_, err := inviter.Send(context.Background(), []appuser.Invitee{eric}, nil)
	require.NoError(t, err)

	second := first.Add(time.Hour)
	inviter.Now = fixedClock(second)
	resend := map[string]bool{eric.Email: true, zoe.Email: true}
	outcomes, err := inviter.Send(context.Background(), []appuser.Invitee{eric, zoe}, resend)
	require.NoError(t, err)
	assert.Equal(t, []Outcome{
		{Invitee: eric, Status: StatusResent, SentAt: second, Sends: 2},
		{Invitee: zoe, Status: StatusSent, SentAt: second, Sends: 1},
	}, outcomes, "a resend of a member never invited is their first invite")
	assert.Equal(t, []string{"eric@example.com", "eric@example.com", "zoe@example.com"}, mailer.recipients())
	assert.Equal(t, Message(bilingualDefault(), eric, testURL, testFrom, second), mailer.sent[1], "the resent invitation carries its own date")

	sent, err := store.Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, Record{FirstSentAt: first, LastSentAt: second, Sends: 2}, sent[eric.Email])

	third := second.Add(time.Hour)
	inviter.Now = fixedClock(third)
	outcomes, err = inviter.Send(context.Background(), []appuser.Invitee{eric}, nil)
	require.NoError(t, err)
	assert.Equal(t, []Outcome{{Invitee: eric, Status: StatusAlreadySent, SentAt: second, Sends: 2}}, outcomes,
		"without a resend, the last invite stands")
	assert.Len(t, mailer.sent, 3)
}

func TestInviter_FailedResendKeepsTheRecord(t *testing.T) {
	_, store := openStore(t)
	mailer := &recordingMailer{}
	first := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	inviter := newInviter(store, mailer, first)
	_, err := inviter.Send(context.Background(), []appuser.Invitee{eric}, nil)
	require.NoError(t, err)

	refused := errors.New("554 recipient not verified")
	mailer.fail = map[string]error{eric.Email: refused}
	inviter.Now = fixedClock(first.Add(time.Hour))
	outcomes, err := inviter.Send(context.Background(), []appuser.Invitee{eric}, map[string]bool{eric.Email: true})
	require.NoError(t, err)
	assert.Equal(t, []Outcome{{Invitee: eric, Status: StatusFailed, Err: refused}}, outcomes)

	sent, err := store.Sent(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, Record{FirstSentAt: first, LastSentAt: first, Sends: 1}, sent[eric.Email], "a failed resend records nothing")
}
