package memberadmin

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/notify"
)

// MaxSendEmails bounds the emails one SendInvites call names.
const MaxSendEmails = 200

// DefaultSendBudget bounds how long one SendInvites call starts new sends:
// once it has passed, the invitees left are not attempted (SendFailed, so
// the next call tries them). A send under way always finishes.
const DefaultSendBudget = 5 * time.Minute

// Errors of the results of the invitees a call did not send.
const (
	errTextStopped      = "internal error: the call stopped here; the invitation may have been sent without being recorded"
	errTextNotAttempted = "not attempted: an earlier invitation stopped the call"
	errTextOverBudget   = "not attempted: the call's time limit was reached; send again"
)

// SendStatus is what became of one email of a SendInvites call.
type SendStatus string

const (
	// SendSent: the invitation was sent (again, with resend) and recorded.
	SendSent SendStatus = "sent"
	// SendSkipped: nothing was sent (SkipReason says why).
	SendSkipped SendStatus = "skipped"
	// SendFailed: the email could not be sent; nothing was recorded.
	SendFailed SendStatus = "failed"
)

// SkipReason is why an email was skipped.
type SkipReason string

const (
	// SkipAlreadySent: an invitation was sent before and resend was off.
	SkipAlreadySent SkipReason = "already_sent"
	// SkipNotMember: the instance has no member with the email.
	SkipNotMember SkipReason = "not_a_member"
	// SkipNotMarkedInvite: the member is not marked invite.
	SkipNotMarkedInvite SkipReason = "not_marked_invite"
	// SkipAccessPending: the member is marked invite, but Cloudflare Access
	// does not admit them yet on the gated instance (AccessPendingGrant),
	// so the invitation would lead to a refused login.
	SkipAccessPending SkipReason = "access_pending"
	// SkipInactive: the member is marked invite but inactive, so Access is
	// not to admit them and the invitation would lead to a refused login.
	SkipInactive SkipReason = "inactive"
)

// SendResult is one email's outcome: its status, why it was skipped or
// failed, and, for a sent or already sent invitation only, the member's
// invitation record (zero for every other result).
type SendResult struct {
	Email      string
	Status     SendStatus
	SkipReason SkipReason
	Error      string
	SentAt     time.Time
	Sends      int
}

// InviteConfig is how the api sends invitations: the SMTP settings and
// sender (--smtp-*), and each instance's address the invitation links to
// (--invite-urls).
type InviteConfig struct {
	SMTP notify.SMTPConfig
	From string
	URLs map[string]string
}

// ready refuses settings that cannot send to instance and returns the
// instance's URL.
func (c InviteConfig) ready(instance string) (string, error) {
	if err := c.SMTP.Validate(); err != nil {
		return "", fmt.Errorf("%w: %w", ErrSMTPNotConfigured, err)
	}
	if c.From == "" {
		return "", fmt.Errorf("%w: no sender address (--smtp-from)", ErrSMTPNotConfigured)
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return "", fmt.Errorf("%w: sender %q: %w", ErrSMTPNotConfigured, c.From, err)
	}
	url, ok := c.URLs[instance]
	if !ok {
		return "", fmt.Errorf("%w: %s (--invite-urls)", ErrInviteURLNotConfigured, instance)
	}
	return url, nil
}

// ParseInviteURLs reads a comma-separated list of instance=url pairs, blank
// items skipped. It refuses an item without "=", an empty instance, a URL
// memberinvite.ValidateURL refuses and an instance listed twice.
func ParseInviteURLs(list string) (map[string]string, error) {
	urls := map[string]string{}
	for item := range strings.SplitSeq(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		instance, url, ok := strings.Cut(item, "=")
		instance, url = strings.TrimSpace(instance), strings.TrimSpace(url)
		if !ok || instance == "" {
			return nil, fmt.Errorf("%q is not instance=url", item)
		}
		if err := memberinvite.ValidateURL(url); err != nil {
			return nil, fmt.Errorf("instance %s: %w", instance, err)
		}
		if _, dup := urls[instance]; dup {
			return nil, fmt.Errorf("instance %s is listed twice", instance)
		}
		urls[instance] = url
	}
	return urls, nil
}

// Sender sends members' invitations from the api.
type Sender struct {
	Pool   *pgxpool.Pool
	Config InviteConfig
	// Mail submits one email; nil sends through Config.SMTP (notify.Send).
	Mail memberinvite.Mailer
	// Now dates the invitations and measures Budget; nil is time.Now.
	Now func() time.Time
	// Budget is how long a call starts new sends; 0 is DefaultSendBudget.
	Budget time.Duration
	// Recipes lists the gated instances, whose members are not invited
	// while their access is pending.
	Recipes AccessRecipes
}

// SendInvites invites instance's members marked invite. Without emails, it
// sends to every one not invited yet (the others skipped as already sent);
// an inactive member is skipped (SkipInactive) and, on an instance
// s.Recipes gates, a member Access does not admit yet (SkipAccessPending),
// both even with resend; with emails (at most MaxSendEmails, none blank, compared
// case-insensitively, repeats once), only to those, and again to an already
// invited one only with resend, which requires emails. Each sent invitation
// is recorded in the same transaction as its send
// (memberinvite.PGStore.Deliver). The sends run to the end even when ctx is
// cancelled, so an email sent is recorded, but no send starts once Budget
// has passed. A refused email is that email's failure; a database error
// stops the call and is returned with every email's result, the invitee it
// stopped at and those after it failed. language is the invitation's
// language (French, English, or both composed; the zero Choice is both,
// and an unknown one memberinvite.ErrUnknownLanguage).
func (s Sender) SendInvites(ctx context.Context, instance string, emails []string, resend bool,
	language memberinvite.Choice,
) ([]SendResult, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return nil, err
	}
	if language.Languages() == nil {
		return nil, fmt.Errorf("%w: %q", memberinvite.ErrUnknownLanguage, language)
	}
	if err := checkEmails(emails, resend); err != nil {
		return nil, err
	}
	url, err := s.Config.ready(instance)
	if err != nil {
		return nil, err
	}
	ctx = context.WithoutCancel(ctx)
	members, err := s.members(ctx, instance)
	if err != nil {
		return nil, err
	}
	pending, err := s.pendingAccess(ctx, instance, members)
	if err != nil {
		return nil, err
	}
	plan := planSend(members, emails, resend, pending)
	run := s.run(ctx, s.inviter(instance, url, language), plan)
	return plan.results(run), run.err
}

// checkEmails refuses a call's emails: resend without emails, more than
// MaxSendEmails, a blank one.
func checkEmails(emails []string, resend bool) error {
	if resend && len(emails) == 0 {
		return fmt.Errorf("%w: resend needs the emails to send again", ErrInvalidArgument)
	}
	if len(emails) > MaxSendEmails {
		return fmt.Errorf("%w: %d emails, at most %d", ErrInvalidArgument, len(emails), MaxSendEmails)
	}
	for i, email := range emails {
		if emailKey(email) == "" {
			return fmt.Errorf("%w: emails[%d] is blank", ErrInvalidEmail, i)
		}
	}
	return nil
}

// sendRun is what a call's sends did: the outcomes in order, and why it
// stopped early, if it did: the database error and the invitee it stopped
// at, or the budget.
type sendRun struct {
	outcomes   []memberinvite.Outcome
	stoppedAt  string
	err        error
	overBudget bool
}

// run reads the instance's invitation text once, then sends plan's invitees with
// it one at a time until one stops with an error or the budget has passed;
// a template read error stops the run at the first invitee.
func (s Sender) run(ctx context.Context, in memberinvite.Inviter, plan sendPlan) sendRun {
	var run sendRun
	if len(plan.invitees) == 0 {
		return run
	}
	template, err := in.Template(ctx)
	if err != nil {
		run.stoppedAt, run.err = plan.invitees[0].Email, err
		return run
	}
	budget := s.Budget
	if budget == 0 {
		budget = DefaultSendBudget
	}
	deadline := in.Now().Add(budget)
	for _, invitee := range plan.invitees {
		if !in.Now().Before(deadline) {
			run.overBudget = true
			return run
		}
		outcomes, err := in.SendWith(ctx, template, []appuser.Invitee{invitee}, plan.resend)
		run.outcomes = append(run.outcomes, outcomes...)
		if err != nil {
			run.stoppedAt, run.err = invitee.Email, err
			return run
		}
	}
	return run
}

func (s Sender) members(ctx context.Context, instance string) (appuser.Members, error) {
	store, err := appuser.NewPGStore(s.Pool, instance, appuser.SessionIdleTimeout)
	if err != nil {
		return appuser.Members{}, err
	}
	return store.Members(ctx)
}

// pendingAccess reads, on an instance s.Recipes gates, which members Access
// does not admit yet; nil on another instance.
func (s Sender) pendingAccess(ctx context.Context, instance string, members appuser.Members) (map[string]bool, error) {
	recipe, gated := s.Recipes.Recipe(instance)
	if !gated {
		return nil, nil
	}
	grants, err := NewPGStore(s.Pool).AccessGrants(ctx, instance)
	if err != nil {
		return nil, err
	}
	return PendingAccess(recipe, members, grants), nil
}

// PendingAccess gives the lower-case login emails of members Access does
// not admit yet on an instance gated by recipe (BuildAccessReport).
func PendingAccess(recipe string, members appuser.Members, grants Grants) map[string]bool {
	entries := members.Entries()
	accessMembers := make([]AccessMember, 0, len(entries))
	for _, entry := range entries {
		accessMembers = append(accessMembers, AccessMember{Email: entry.Email, Active: entry.Active})
	}
	report := BuildAccessReport(recipe, accessMembers, grants)
	pending := map[string]bool{}
	for email := range report.Members {
		if report.Pending(email) {
			pending[email] = true
		}
	}
	return pending
}

func (s Sender) inviter(instance, url string, language memberinvite.Choice) memberinvite.Inviter {
	mailer := s.Mail
	if mailer == nil {
		smtp := s.Config.SMTP
		mailer = func(ctx context.Context, e notify.Email) error { return notify.Send(ctx, smtp, e) }
	}
	now := s.Now
	if now == nil {
		now = time.Now
	}
	return memberinvite.Inviter{
		Store:    memberinvite.NewPGStore(s.Pool),
		Mail:     mailer,
		Instance: instance,
		URL:      url,
		From:     s.Config.From,
		Language: language,
		Now:      now,
	}
}

// sendPlan is who a call invites and the result of every email it names.
type sendPlan struct {
	// order lists the result emails, in the call's order.
	order    []string
	skipped  map[string]SkipReason
	invitees []appuser.Invitee
	resend   map[string]bool
}

// planSend picks the invitees of a call: every invitee without emails, else
// the named members marked invite (resent with resend), the others skipped;
// an inactive invitee (SkipInactive) or one in pending (SkipAccessPending) is
// skipped either way.
func planSend(members appuser.Members, emails []string, resend bool, pending map[string]bool) sendPlan {
	invitees := members.Invitees()
	plan := sendPlan{skipped: map[string]SkipReason{}, resend: map[string]bool{}}
	if len(emails) == 0 {
		for _, invitee := range invitees {
			plan.order = append(plan.order, invitee.Email)
			if reason, held := heldBack(members, pending, invitee.Email); held {
				plan.skipped[invitee.Email] = reason
				continue
			}
			plan.invitees = append(plan.invitees, invitee)
		}
		return plan
	}
	byEmail := make(map[string]appuser.Invitee, len(invitees))
	for _, invitee := range invitees {
		byEmail[invitee.Email] = invitee
	}
	seen := map[string]bool{}
	for _, email := range emails {
		key := emailKey(email)
		if seen[key] {
			continue
		}
		seen[key] = true
		plan.order = append(plan.order, key)
		invitee, invited := byEmail[key]
		reason, held := heldBack(members, pending, key)
		switch _, member := members.Lookup(key); {
		case invited && held:
			plan.skipped[key] = reason
		case invited:
			plan.invitees = append(plan.invitees, invitee)
			plan.resend[key] = resend
		case member:
			plan.skipped[key] = SkipNotMarkedInvite
		default:
			plan.skipped[key] = SkipNotMember
		}
	}
	return plan
}

// heldBack reports why the invitee with the lower-case email is not to be
// invited even though marked invite: inactive, or Access pending.
func heldBack(members appuser.Members, pending map[string]bool, email string) (SkipReason, bool) {
	if member, _ := members.Lookup(email); !member.Active {
		return SkipInactive, true
	}
	if pending[email] {
		return SkipAccessPending, true
	}
	return "", false
}

// results gives every email of the plan its result, in order; an invitee
// run did not send is failed, saying why.
func (p sendPlan) results(run sendRun) []SendResult {
	byEmail := make(map[string]memberinvite.Outcome, len(run.outcomes))
	for _, o := range run.outcomes {
		byEmail[o.Invitee.Email] = o
	}
	results := make([]SendResult, 0, len(p.order))
	for _, email := range p.order {
		if reason, ok := p.skipped[email]; ok {
			results = append(results, SendResult{Email: email, Status: SendSkipped, SkipReason: reason})
			continue
		}
		if o, ok := byEmail[email]; ok {
			results = append(results, resultOf(o))
			continue
		}
		results = append(results, SendResult{Email: email, Status: SendFailed, Error: run.unsent(email)})
	}
	return results
}

// unsent says why run did not send to email.
func (r sendRun) unsent(email string) string {
	switch {
	case r.err != nil && email == r.stoppedAt:
		return errTextStopped
	case r.overBudget:
		return errTextOverBudget
	}
	return errTextNotAttempted
}

func resultOf(o memberinvite.Outcome) SendResult {
	result := SendResult{Email: o.Invitee.Email, SentAt: o.SentAt, Sends: o.Sends}
	switch o.Status {
	case memberinvite.StatusSent, memberinvite.StatusResent:
		result.Status = SendSent
	case memberinvite.StatusAlreadySent:
		result.Status, result.SkipReason = SendSkipped, SkipAlreadySent
	default:
		result.Status = SendFailed
		if o.Err != nil {
			result.Error = o.Err.Error()
		}
	}
	return result
}
