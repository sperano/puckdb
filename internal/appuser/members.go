package appuser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Member is one member of an instance (app_members, or an entry of the
// legacy members file): who a login email belongs to. Every field is
// optional.
type Member struct {
	// Name is the person's first name, used as their display name and
	// greeting instead of what the login provider gives (Cloudflare Access
	// gives none).
	Name string
	// YahooEmail is the email of the person's Yahoo account, when it differs
	// from the login email: Yahoo team managers with that email are linked
	// to them too (yahoolink.SyncEmailLinks).
	YahooEmail string
	// Invite asks `puckdb user send-invites` to email the person an
	// invitation to the instance, once unless resent (internal/memberinvite);
	// the members file's send_invite.
	Invite bool
}

// MemberEntry is one member with its login email.
type MemberEntry struct {
	Email string
	Member
}

// Invitee is a member to invite: their login email, lower-cased, and name.
type Invitee struct {
	Email string
	Name  string
}

// Members maps login emails, compared case-insensitively, to their Member.
// The zero value has no entries.
type Members struct {
	byEmail map[string]Member
}

// memberEntry is one entry of the members file, as written.
type memberEntry struct {
	Name       string     `yaml:"name"`
	YahooEmail string     `yaml:"yahoo_email"`
	SendInvite strictBool `yaml:"send_invite"`
}

// strictBool is a YAML boolean written as one: the core schema's true or
// false (any case), never the YAML 1.1 words (yes, no, on, off, y, n) that
// yaml.v3 otherwise decodes into a bool, so a typo cannot send an invite.
type strictBool bool

// UnmarshalYAML implements yaml.Unmarshaler.
func (b *strictBool) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!bool" {
		return fmt.Errorf("line %d: send_invite must be true or false, not %q", node.Line, node.Value)
	}
	var v bool
	if err := node.Decode(&v); err != nil {
		return err
	}
	*b = strictBool(v)
	return nil
}

// LoadMembers reads and parses the members file at path (ParseMembers).
func LoadMembers(path string) (Members, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Members{}, fmt.Errorf("read members file: %w", err)
	}
	members, err := ParseMembers(data)
	if err != nil {
		return Members{}, fmt.Errorf("members file %s: %w", path, err)
	}
	return members, nil
}

// ParseMembers parses a members file: a YAML mapping of login emails to
// entries with an optional name, yahoo_email and send_invite (true or
// false, default false), for example
//
//	friend@gmail.com:
//	  name: Jean
//	  yahoo_email: jean.t@yahoo.ca
//	  send_invite: true
//	you@example.com:
//
// It refuses a key or yahoo_email that is not a bare email address, an
// unknown field, two keys naming the same email in different case, a root
// that is not a mapping (null included) and a second YAML document. An
// empty or comment-only file has no entries.
func ParseMembers(data []byte) (Members, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var entries map[string]*memberEntry
	switch err := dec.Decode(&entries); {
	case errors.Is(err, io.EOF):
		return Members{byEmail: map[string]Member{}}, nil
	case err != nil:
		return Members{}, fmt.Errorf("parse: %w", err)
	case entries == nil:
		return Members{}, errors.New("parse: the file is not a mapping of login emails")
	}
	switch err := dec.Decode(new(yaml.Node)); {
	case err == nil:
		return Members{}, errors.New("parse: the file holds more than one YAML document")
	case !errors.Is(err, io.EOF):
		return Members{}, fmt.Errorf("parse: %w", err)
	}
	members := Members{byEmail: make(map[string]Member, len(entries))}
	for email, entry := range entries {
		if err := members.add(email, memberFromEntry(entry)); err != nil {
			return Members{}, err
		}
	}
	return members, nil
}

// NewMembers validates entries as ParseMembers does a file's (bare
// addresses, no login email listed twice in any case; names and Yahoo emails
// trimmed) and returns them as Members.
func NewMembers(entries []MemberEntry) (Members, error) {
	members := Members{byEmail: make(map[string]Member, len(entries))}
	for _, entry := range entries {
		if err := members.add(entry.Email, entry.Member); err != nil {
			return Members{}, err
		}
	}
	return members, nil
}

// add validates member and adds it under email.
func (m *Members) add(email string, member Member) error {
	key, err := memberEmail(email)
	if err != nil {
		return fmt.Errorf("login email %q: %w", email, err)
	}
	if _, dup := m.byEmail[key]; dup {
		return fmt.Errorf("login email %q is listed twice (emails are compared case-insensitively)", email)
	}
	member.Name = strings.TrimSpace(member.Name)
	written := member.YahooEmail
	if member.YahooEmail = strings.TrimSpace(written); member.YahooEmail != "" {
		if _, err := memberEmail(member.YahooEmail); err != nil {
			return fmt.Errorf("login email %q: yahoo_email %q: %w", email, written, err)
		}
	}
	m.byEmail[key] = member
	return nil
}

// memberFromEntry converts one entry; a nil entry (a key with no value) is
// a member with no field set.
func memberFromEntry(entry *memberEntry) Member {
	if entry == nil {
		return Member{}
	}
	return Member{Name: entry.Name, YahooEmail: entry.YahooEmail, Invite: bool(entry.SendInvite)}
}

// memberEmail returns the lookup key of email: its lower-case form. It
// refuses anything but a bare address (no display name, no angle brackets).
func memberEmail(email string) (string, error) {
	addr, err := mail.ParseAddress(email)
	if err != nil {
		return "", fmt.Errorf("not an email address: %w", err)
	}
	if addr.Name != "" || addr.Address != email {
		return "", errors.New("not a bare email address")
	}
	return strings.ToLower(email), nil
}

// Entries lists the members, by lower-case login email.
func (m Members) Entries() []MemberEntry {
	entries := make([]MemberEntry, 0, len(m.byEmail))
	for email, member := range m.byEmail {
		entries = append(entries, MemberEntry{Email: email, Member: member})
	}
	slices.SortFunc(entries, func(a, b MemberEntry) int { return strings.Compare(a.Email, b.Email) })
	return entries
}

// Invitees lists the members to invite (Invite), by email.
func (m Members) Invitees() []Invitee {
	var invitees []Invitee
	for email, member := range m.byEmail {
		if member.Invite {
			invitees = append(invitees, Invitee{Email: email, Name: member.Name})
		}
	}
	slices.SortFunc(invitees, func(a, b Invitee) int { return strings.Compare(a.Email, b.Email) })
	return invitees
}

// Len is the number of entries.
func (m Members) Len() int { return len(m.byEmail) }

// Lookup returns the entry of email, compared case-insensitively; ok is
// false for an empty email or one without an entry.
func (m Members) Lookup(email string) (member Member, ok bool) {
	if email == "" {
		return Member{}, false
	}
	member, ok = m.byEmail[strings.ToLower(strings.TrimSpace(email))]
	return member, ok
}

// apply returns id with its login email's entry applied: the entry's name
// becomes the display name and first name, its Yahoo email the member Yahoo
// email. id is unchanged without an entry.
func (m Members) apply(id Identity) Identity {
	member, ok := m.Lookup(id.Email)
	if !ok {
		return id
	}
	if member.Name != "" {
		id.DisplayName = member.Name
		id.FirstName = member.Name
	}
	id.MemberYahooEmail = member.YahooEmail
	return id
}

// MemberDirectory gives the members to apply to a request's identity: a
// fixed Members, or a MemberCache over app_members.
type MemberDirectory interface {
	Current(ctx context.Context) Members
}

// Current implements MemberDirectory: m itself.
func (m Members) Current(context.Context) Members { return m }

// WithMembers returns p with the members dir gives at each request applied
// to the identity it authenticates (the entry of the identity's login
// email); p itself when dir is a Members without entries.
func WithMembers(p Provider, dir MemberDirectory) Provider {
	if members, ok := dir.(Members); ok && members.Len() == 0 {
		return p
	}
	return memberProvider{Provider: p, members: dir}
}

// memberProvider is a Provider whose identities carry their member entry.
type memberProvider struct {
	Provider
	members MemberDirectory
}

// Authenticate implements Provider.
func (p memberProvider) Authenticate(ctx context.Context, h http.Header) (Identity, error) {
	id, err := p.Provider.Authenticate(ctx, h)
	if err != nil {
		return Identity{}, err
	}
	return p.members.Current(ctx).apply(id), nil
}
