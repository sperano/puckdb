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
	// StatusAlreadySent: an earlier run sent it; nothing was sent.
	StatusAlreadySent Status = "already_sent"
	// StatusPending: not sent yet (Preview only).
	StatusPending Status = "pending"
	// StatusFailed: the email could not be sent; nothing was recorded.
	StatusFailed Status = "failed"
)

// Outcome is one invitee's status, with the invite's time (sent or already
// sent) or the send error (failed).
type Outcome struct {
	Invitee appuser.Invitee
	Status  Status
	SentAt  time.Time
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
}

// Validate refuses an inviter that cannot send: no instance, an invalid URL
// or sender.
func (in Inviter) Validate() error {
	if in.Instance == "" {
		return errors.New("instance name is empty")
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

// Preview lists each invitee as already sent or pending, sending nothing.
func (in Inviter) Preview(ctx context.Context, invitees []appuser.Invitee) ([]Outcome, error) {
	sent, err := in.Store.Sent(ctx, in.Instance)
	if err != nil {
		return nil, err
	}
	outcomes := make([]Outcome, 0, len(invitees))
	for _, invitee := range invitees {
		outcome := Outcome{Invitee: invitee, Status: StatusPending}
		if at, ok := sent[invitee.Email]; ok {
			outcome.Status, outcome.SentAt = StatusAlreadySent, at
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

// Send invites every invitee not invited yet, in order. A failed email is
// that invitee's StatusFailed outcome and the others are still tried; any
// other error (validation, the database) stops the run and is returned
// with the outcomes so far.
func (in Inviter) Send(ctx context.Context, invitees []appuser.Invitee) ([]Outcome, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	outcomes := make([]Outcome, 0, len(invitees))
	for _, invitee := range invitees {
		outcome, err := in.invite(ctx, invitee)
		if err != nil {
			return outcomes, fmt.Errorf("invite %s: %w", invitee.Email, err)
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

func (in Inviter) invite(ctx context.Context, invitee appuser.Invitee) (Outcome, error) {
	at := in.Now().UTC().Truncate(time.Microsecond) // PostgreSQL's precision
	email := Message(invitee, in.URL, in.From, at)
	sentAt, delivered, err := in.Store.Deliver(ctx, in.Instance, invitee.Email, at,
		func(ctx context.Context) error { return in.Mail(ctx, email) })
	if sendErr, ok := errors.AsType[*SendError](err); ok {
		return Outcome{Invitee: invitee, Status: StatusFailed, Err: sendErr.Err}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	if !delivered {
		return Outcome{Invitee: invitee, Status: StatusAlreadySent, SentAt: sentAt}, nil
	}
	return Outcome{Invitee: invitee, Status: StatusSent, SentAt: sentAt}, nil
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
