package memberinvite

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/notify"
)

// Status is what became of one invitee.
type Status string

const (
	// StatusSent: the invitation was sent by this run.
	StatusSent Status = "sent"
	// StatusResent: the invitation was sent again by this run, on request.
	StatusResent Status = "resent"
	// StatusAlreadySent: an earlier run sent it; nothing was sent.
	StatusAlreadySent Status = "already_sent"
	// StatusPending: not sent yet (Preview only).
	StatusPending Status = "pending"
	// StatusFailed: the email could not be sent; nothing was recorded.
	StatusFailed Status = "failed"
)

// Outcome is one invitee's status, with the time of their last invite and
// how many were sent (zero before the first), or the send error (failed).
type Outcome struct {
	Invitee appuser.Invitee
	Status  Status
	SentAt  time.Time
	Sends   int
	Err     error
}

// Mailer submits one email (notify.Send in production).
type Mailer func(ctx context.Context, e notify.Email) error

// Inviter sends the invitations of one instance.
type Inviter struct {
	Store    *PGStore
	Mail     Mailer
	Instance string
	// URL is the instance's address, linked in the invitation.
	URL string
	// From is the sender address.
	From string
	// Now gives each invitation's date and recorded time.
	Now func() time.Time
	// Language is the invitation's language: French, English or, the
	// zero value, both (Compose).
	Language Choice
}

// Validate refuses an inviter that cannot send: no instance, an unknown
// language, an invalid URL or sender.
func (in Inviter) Validate() error {
	if in.Instance == "" {
		return errors.New("instance name is empty")
	}
	if in.Language.Languages() == nil {
		return fmt.Errorf("%w: %q", ErrUnknownLanguage, in.Language)
	}
	if err := ValidateURL(in.URL); err != nil {
		return err
	}
	if in.From == "" {
		return errNoSender
	}
	if _, err := mail.ParseAddress(in.From); err != nil {
		return fmt.Errorf("sender %q: %w", in.From, err)
	}
	return nil
}

// Preview lists each invitee as already sent or pending (to be sent, or
// sent again for an email in resend), sending nothing.
func (in Inviter) Preview(ctx context.Context, invitees []appuser.Invitee, resend map[string]bool) ([]Outcome, error) {
	sent, err := in.Store.Sent(ctx, in.Instance)
	if err != nil {
		return nil, err
	}
	outcomes := make([]Outcome, 0, len(invitees))
	for _, invitee := range invitees {
		outcome := Outcome{Invitee: invitee, Status: StatusPending}
		if record, ok := sent[invitee.Email]; ok {
			outcome.SentAt, outcome.Sends = record.LastSentAt, record.Sends
			if !resend[invitee.Email] {
				outcome.Status = StatusAlreadySent
			}
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

// Send invites every invitee not invited yet, and again those whose
// lower-case email is in resend, in order, with the instance's invitation
// text in in.Language read once at the start (Template). A failed email is that invitee's
// StatusFailed outcome and the others are still tried; any other error
// (validation, the database) stops the run and is returned with the
// outcomes so far.
func (in Inviter) Send(ctx context.Context, invitees []appuser.Invitee, resend map[string]bool) ([]Outcome, error) {
	template, err := in.Template(ctx)
	if err != nil {
		return nil, err
	}
	return in.SendWith(ctx, template, invitees, resend)
}

// Template validates the inviter and reads the instance's invitation text
// in in.Language (PGStore.Templates), for a caller sending through SendWith.
func (in Inviter) Template(ctx context.Context) (Template, error) {
	if err := in.Validate(); err != nil {
		return Template{}, err
	}
	return in.Store.Templates(ctx, in.Instance, in.Language)
}

// SendWith is Send with template, already read, as the invitation text.
func (in Inviter) SendWith(ctx context.Context, template Template, invitees []appuser.Invitee, resend map[string]bool) ([]Outcome, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	outcomes := make([]Outcome, 0, len(invitees))
	for _, invitee := range invitees {
		outcome, err := in.invite(ctx, template, invitee, resend[invitee.Email])
		if err != nil {
			return outcomes, fmt.Errorf("invite %s: %w", invitee.Email, err)
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

func (in Inviter) invite(ctx context.Context, template Template, invitee appuser.Invitee, resend bool) (Outcome, error) {
	at := in.Now().UTC().Truncate(time.Microsecond) // PostgreSQL's precision
	email := Message(template, invitee, in.URL, in.From, at)
	record, delivered, err := in.Store.Deliver(ctx, in.Instance, invitee.Email, at, resend,
		func(ctx context.Context) error { return in.Mail(ctx, email) })
	if sendErr, ok := errors.AsType[*SendError](err); ok {
		return Outcome{Invitee: invitee, Status: StatusFailed, Err: sendErr.Err}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	outcome := Outcome{Invitee: invitee, Status: StatusSent, SentAt: record.LastSentAt, Sends: record.Sends}
	switch {
	case !delivered:
		outcome.Status = StatusAlreadySent
	case record.Sends > 1:
		outcome.Status = StatusResent
	}
	return outcome, nil
}

// Failed counts the failed outcomes.
func Failed(outcomes []Outcome) int {
	n := 0
	for _, o := range outcomes {
		if o.Status == StatusFailed {
			n++
		}
	}
	return n
}
