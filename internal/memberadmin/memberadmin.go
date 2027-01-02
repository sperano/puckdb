// Package memberadmin manages the members of any API instance for the admin
// GraphQL fields (@mauriceMembersAdmin): listing them with their invitation
// and login tracking, adding, editing and deleting them (validated as the
// members file is, appuser.NewMembers), and sending their invitations from
// the api through memberinvite.Inviter.
package memberadmin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/memberinvite"
)

var (
	// ErrInvalidArgument: an empty instance, or send arguments it refuses.
	ErrInvalidArgument = errors.New("invalid argument")
	// ErrInvalidEmail: a login or Yahoo email that is not a bare address.
	ErrInvalidEmail = errors.New("invalid email")
	// ErrMemberExists: the instance already has a member with the login email.
	ErrMemberExists = errors.New("member already exists")
	// ErrMemberNotFound: the instance has no member with the login email.
	ErrMemberNotFound = errors.New("member not found")
	// ErrSMTPNotConfigured: the api has no usable SMTP settings to send with.
	ErrSMTPNotConfigured = errors.New("smtp is not configured")
	// ErrInviteURLNotConfigured: the api has no invite URL for the instance.
	ErrInviteURLNotConfigured = errors.New("no invite url for the instance")
)

// Login is the login tracking of one login email on an instance, over every
// user of the instance with that email (app_users, compared lower-cased).
type Login struct {
	// Users counts those users; zero when the email never logged in.
	Users int
	// FirstLoginAt is the earliest first_seen_at; nil without users.
	FirstLoginAt *time.Time
	// LastActivityAt is the latest app_sessions.last_activity_at; nil
	// without sessions.
	LastActivityAt *time.Time
}

// latest is the last time the email was seen: its last activity, or its
// first login when that is later (or the only one); nil when never.
func (l Login) latest() *time.Time {
	switch {
	case l.LastActivityAt == nil:
		return l.FirstLoginAt
	case l.FirstLoginAt != nil && l.FirstLoginAt.After(*l.LastActivityAt):
		return l.FirstLoginAt
	}
	return l.LastActivityAt
}

// Member is one member of an instance with its invitation and login
// tracking.
type Member struct {
	appuser.MemberEntry
	// Timezone is the member's IANA time zone (internal/membertz); "":
	// none stored, the instance's default.
	Timezone  string
	CreatedAt time.Time
	UpdatedAt time.Time
	// Invitation is the member's invitation record; nil when never sent.
	Invitation *memberinvite.Record
	Login      Login
}

// LoggedInSinceLastInvite reports whether the member was seen after their
// last invitation; nil when they were never invited.
func (m Member) LoggedInSinceLastInvite() *bool {
	if m.Invitation == nil {
		return nil
	}
	latest := m.Login.latest()
	since := latest != nil && latest.After(m.Invitation.LastSentAt)
	return &since
}

// User is a user of an instance whose login email has no member row (or who
// has no email).
type User struct {
	ID           string
	AuthProvider string
	Username     string
	DisplayName  string
	Email        string
	FirstSeenAt  time.Time
	// LastActivityAt is the user's latest session activity; nil without
	// sessions.
	LastActivityAt *time.Time
}

// Roster is an instance's members, by login email, and its users without a
// member row, by first login.
type Roster struct {
	Members  []Member
	Unlisted []User
	// Grants is the set Cloudflare Access was last applied with.
	Grants Grants
	// Access compares Members with Grants on a gated instance; empty on
	// one --maurice-access-recipes does not list (Service.Roster sets it).
	Access AccessReport
}

// accessMembers lists the members' login emails and whether each is
// active, in order.
func (r Roster) accessMembers() []AccessMember {
	members := make([]AccessMember, 0, len(r.Members))
	for _, member := range r.Members {
		members = append(members, AccessMember{Email: member.Email, Active: member.Active})
	}
	return members
}

// Patch is an edit of a member: a nil field is left as it is; an empty Name,
// YahooEmail or Timezone clears it.
type Patch struct {
	Name       *string
	YahooEmail *string
	Invite     *bool
	Active     *bool
	// Timezone is validated by membertz.Normalize.
	Timezone *string
}

// apply returns member with p's fields set.
func (p Patch) apply(member appuser.Member) appuser.Member {
	if p.Name != nil {
		member.Name = *p.Name
	}
	if p.YahooEmail != nil {
		member.YahooEmail = *p.YahooEmail
	}
	if p.Invite != nil {
		member.Invite = *p.Invite
	}
	if p.Active != nil {
		member.Active = *p.Active
	}
	return member
}

// normalize validates entry as the members file's entries are (a bare login
// email, an optional bare Yahoo email; surrounding spaces of the login email
// ignored) and returns it with the login email lower-cased and the name and
// Yahoo email trimmed.
func normalize(entry appuser.MemberEntry) (appuser.MemberEntry, error) {
	entry.Email = strings.TrimSpace(entry.Email)
	members, err := appuser.NewMembers([]appuser.MemberEntry{entry})
	if err != nil {
		return appuser.MemberEntry{}, fmt.Errorf("%w: %w", ErrInvalidEmail, err)
	}
	return members.Entries()[0], nil
}

// normalizeEmail validates email as a login email (normalize) and returns
// it lower-cased.
func normalizeEmail(email string) (string, error) {
	entry, err := normalize(appuser.MemberEntry{Email: email})
	if err != nil {
		return "", err
	}
	return entry.Email, nil
}

// instanceName trims instance, refusing an empty one.
func instanceName(instance string) (string, error) {
	instance = strings.TrimSpace(instance)
	if instance == "" {
		return "", fmt.Errorf("%w: instance must not be empty", ErrInvalidArgument)
	}
	return instance, nil
}

// emailKey is how a member's login email is looked up: trimmed, lower-cased.
func emailKey(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// Service is the members admin: the store and the invitation sender, with
// the instances whose Cloudflare Access is gated by a recipe.
type Service struct {
	*PGStore
	Sender
	Recipes AccessRecipes
}

// NewService returns the members admin over pool, sending with invites and
// holding invitations back while recipes' instances' access is pending.
func NewService(pool *pgxpool.Pool, invites InviteConfig, recipes AccessRecipes) Service {
	return Service{
		PGStore: NewPGStore(pool),
		Sender:  Sender{Pool: pool, Config: invites, Recipes: recipes},
		Recipes: recipes,
	}
}

// Roster reads instance's roster (PGStore.Roster) and, on a gated instance,
// compares its members with the applied set.
func (s Service) Roster(ctx context.Context, instance string) (Roster, error) {
	roster, err := s.PGStore.Roster(ctx, instance)
	if err != nil {
		return Roster{}, err
	}
	recipe, _ := s.Recipes.Recipe(strings.TrimSpace(instance))
	roster.Access = BuildAccessReport(recipe, roster.accessMembers(), roster.Grants)
	return roster, nil
}
