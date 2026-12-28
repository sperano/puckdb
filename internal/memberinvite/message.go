// Package memberinvite emails the members of an instance marked invite
// (app_members) an invitation to the instance, once each unless resent, and
// records every invite sent in app_member_invites (`puckdb user
// send-invites`).
package memberinvite

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/notify"
)

// Subject is the subject of every invitation.
const Subject = "Invitation à Maurice / Invitation to Maurice"

// ValidateURL refuses an instance URL that is not an absolute http(s) URL:
// the invitation's link must open the instance.
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invite url %q: %w", raw, err)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("invite url %q is not an absolute http(s) URL", raw)
	}
	return nil
}

// Message is the invitation of invitee to the instance at instanceURL, in
// Québec French then English, from sender, dated at.
func Message(invitee appuser.Invitee, instanceURL, sender string, at time.Time) notify.Email {
	return notify.Email{
		From:    sender,
		To:      []string{invitee.Email},
		Subject: Subject,
		Body:    body(invitee, instanceURL),
		Date:    at,
	}
}

func body(invitee appuser.Invitee, instanceURL string) string {
	bonjour, hi := "Bonjour,", "Hi,"
	if invitee.Name != "" {
		bonjour, hi = "Bonjour "+invitee.Name+",", "Hi "+invitee.Name+","
	}
	lines := []string{
		bonjour,
		"",
		"Tu es invité·e à essayer Maurice, l'assistant hockey du pool :",
		instanceURL,
		"",
		"Connecte-toi avec cette adresse courriel (" + invitee.Email + ").",
		"",
		"--",
		"",
		hi,
		"",
		"You are invited to try Maurice, the pool's hockey assistant:",
		instanceURL,
		"",
		"Sign in with this email address (" + invitee.Email + ").",
		"",
	}
	return strings.Join(lines, "\n")
}

// errNoSender is returned for an invitation without a sender address.
var errNoSender = errors.New("no sender address (--smtp-from)")
