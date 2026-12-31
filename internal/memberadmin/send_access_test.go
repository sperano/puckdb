package memberadmin

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gatedSender is newSender on an instance gated by testRecipe, where
// Access was applied with eric's email only: jean is pending.
func gatedSender(t *testing.T, mailer *recordingMailer) Sender {
	t.Helper()
	sender := newSender(t, mailer)
	sender.Recipes = AccessRecipes{testInstance: testRecipe}
	_, err := NewPGStore(sender.Pool).RecordAccess(context.Background(), testInstance, []string{"eric@example.com"}, t0.Add(-time.Hour))
	require.NoError(t, err)
	return sender
}

func TestSendInvites_AccessPendingSkipped(t *testing.T) {
	mailer := &recordingMailer{}
	sender := gatedSender(t, mailer)
	ctx := context.Background()
	results, err := sender.SendInvites(ctx, testInstance, nil, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "eric@example.com", Status: SendSkipped, SkipReason: SkipAlreadySent, SentAt: t0.Add(-time.Hour), Sends: 1},
		{Email: "jean@example.com", Status: SendSkipped, SkipReason: SkipAccessPending},
	}, results)
	assert.Empty(t, mailer.recipients(), "no invitation before Access admits jean")

	results, err = sender.SendInvites(ctx, testInstance, []string{"jean@example.com", "zoe@example.com"}, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "jean@example.com", Status: SendSkipped, SkipReason: SkipAccessPending},
		{Email: "zoe@example.com", Status: SendSkipped, SkipReason: SkipNotMarkedInvite},
	}, results, "named: pending only for an invitee")
	assert.Empty(t, mailer.recipients())
}

// A gated instance Access was never recorded for admits nobody yet, so
// every invitee is held back.
func TestSendInvites_NeverAppliedHoldsEveryoneBack(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	sender.Recipes = AccessRecipes{testInstance: testRecipe}
	results, err := sender.SendInvites(context.Background(), testInstance, nil, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "eric@example.com", Status: SendSkipped, SkipReason: SkipAccessPending},
		{Email: "jean@example.com", Status: SendSkipped, SkipReason: SkipAccessPending},
	}, results)
	assert.Empty(t, mailer.recipients())
}

func TestSendInvites_AccessPendingEvenWithResend(t *testing.T) {
	mailer := &recordingMailer{}
	sender := gatedSender(t, mailer)
	ctx := context.Background()
	// eric invited once already; then removed from the applied set.
	_, err := NewPGStore(sender.Pool).RecordAccess(ctx, testInstance, nil, t0)
	require.NoError(t, err)
	results, err := sender.SendInvites(ctx, testInstance, []string{"eric@example.com"}, true, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{{Email: "eric@example.com", Status: SendSkipped, SkipReason: SkipAccessPending}}, results)
	assert.Empty(t, mailer.recipients())
}

func TestSendInvites_SentOnceAccessRecorded(t *testing.T) {
	mailer := &recordingMailer{}
	sender := gatedSender(t, mailer)
	ctx := context.Background()
	_, err := NewPGStore(sender.Pool).RecordAccess(ctx, testInstance, []string{"eric@example.com", "JEAN@example.com"}, t0)
	require.NoError(t, err)
	results, err := sender.SendInvites(ctx, testInstance, nil, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, SendResult{Email: "jean@example.com", Status: SendSent, SentAt: t0, Sends: 1}, results[1])
	assert.Equal(t, []string{"jean@example.com"}, mailer.recipients())
}

func TestSendInvites_UnlistedInstanceNotHeldBack(t *testing.T) {
	mailer := &recordingMailer{}
	sender := gatedSender(t, mailer)
	sender.Recipes = AccessRecipes{otherInstance: testRecipe}
	results, err := sender.SendInvites(context.Background(), testInstance, []string{"jean@example.com"}, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{{Email: "jean@example.com", Status: SendSent, SentAt: t0, Sends: 1}}, results)
	assert.Equal(t, []string{"jean@example.com"}, mailer.recipients())
}

// An inactive member marked invite is never invited, on any instance and
// even resent; making them active lets the invitation go.
func TestSendInvites_InactiveSkipped(t *testing.T) {
	mailer := &recordingMailer{}
	sender := newSender(t, mailer)
	ctx := context.Background()
	store := NewPGStore(sender.Pool)
	_, err := store.SetActive(ctx, testInstance, "jean@example.com", false)
	require.NoError(t, err)

	results, err := sender.SendInvites(ctx, testInstance, nil, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "eric@example.com", Status: SendSkipped, SkipReason: SkipAlreadySent, SentAt: t0.Add(-time.Hour), Sends: 1},
		{Email: "jean@example.com", Status: SendSkipped, SkipReason: SkipInactive},
	}, results, "ungated instance: inactive still held back")

	results, err = sender.SendInvites(ctx, testInstance, []string{"jean@example.com", "zoe@example.com"}, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{
		{Email: "jean@example.com", Status: SendSkipped, SkipReason: SkipInactive},
		{Email: "zoe@example.com", Status: SendSkipped, SkipReason: SkipNotMarkedInvite},
	}, results, "named: inactive only for an invitee")

	results, err = sender.SendInvites(ctx, testInstance, []string{"eric@example.com"}, true, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, SendSent, results[0].Status, "an active member is resent")
	_, err = store.SetActive(ctx, testInstance, "eric@example.com", false)
	require.NoError(t, err)
	results, err = sender.SendInvites(ctx, testInstance, []string{"eric@example.com"}, true, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{{Email: "eric@example.com", Status: SendSkipped, SkipReason: SkipInactive}}, results,
		"not resent once inactive")
	assert.Equal(t, []string{"eric@example.com"}, mailer.recipients(), "only the resend while active")

	_, err = store.SetActive(ctx, testInstance, "jean@example.com", true)
	require.NoError(t, err)
	results, err = sender.SendInvites(ctx, testInstance, []string{"jean@example.com"}, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{{Email: "jean@example.com", Status: SendSent, SentAt: t0, Sends: 1}}, results,
		"sent once active")
}

// On a gated instance an inactive member is INACTIVE, not ACCESS_PENDING,
// even though Access does not admit them.
func TestSendInvites_InactiveBeforeAccessPending(t *testing.T) {
	mailer := &recordingMailer{}
	sender := gatedSender(t, mailer)
	ctx := context.Background()
	_, err := NewPGStore(sender.Pool).SetActive(ctx, testInstance, "jean@example.com", false)
	require.NoError(t, err)
	results, err := sender.SendInvites(ctx, testInstance, []string{"jean@example.com"}, false, memberinvite.ChoiceBoth)
	require.NoError(t, err)
	assert.Equal(t, []SendResult{{Email: "jean@example.com", Status: SendSkipped, SkipReason: SkipInactive}}, results)
	assert.Empty(t, mailer.recipients())
}
