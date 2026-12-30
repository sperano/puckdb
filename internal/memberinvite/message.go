// Package memberinvite emails the members of an instance marked invite
// (app_members) an invitation to the instance, once each unless resent, and
// records every invite sent in app_member_invites (`puckdb user
// send-invites`).
package memberinvite

import (
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/notify"
)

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

// Message is the invitation of invitee to the instance at instanceURL,
// rendered from template (Template.Render), from sender, dated at.
func Message(template Template, invitee appuser.Invitee, instanceURL, sender string, at time.Time) notify.Email {
	subject, body := template.Render(invitee, instanceURL)
	return notify.Email{
		From:    sender,
		To:      []string{invitee.Email},
		Subject: subject,
		Body:    body,
		Date:    at,
	}
}

// errNoSender is returned for an invitation without a sender address.
var errNoSender = errors.New("no sender address (--smtp-from)")
