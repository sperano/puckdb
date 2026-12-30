package appuser

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ErrNotActiveMember is returned for a verified identity whose login email
// is no active member of the instance: no app_members row, or one with
// active = false (RequireActiveMember).
var ErrNotActiveMember = errors.New("not an active member of this instance")

// MemberGate tells whether a login email is an active member of the
// instance.
type MemberGate interface {
	// ActiveMember reports whether email is a member of the instance whose
	// row is active; false, with no error, for an email that is no member.
	ActiveMember(ctx context.Context, email string) (bool, error)
}

// ActiveMember implements MemberGate over the store's instance's
// app_members: one primary key lookup, never cached, so a member made
// inactive is refused from their next request.
func (s *PGStore) ActiveMember(ctx context.Context, email string) (bool, error) {
	active, err := sqlcdb.New(s.pool).GetAppMemberActive(ctx, sqlcdb.GetAppMemberActiveParams{
		Instance: s.instance,
		Email:    email,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read member: %w", err)
	}
	return active, nil
}

// RequireActiveMember returns p refusing, with ErrNotActiveMember, every
// identity whose login email gate does not report as an active member, on
// each request it authenticates. A gate that cannot answer fails the
// request with its error (503 under RequireIdentity), never admitting it.
func RequireActiveMember(p Provider, gate MemberGate) Provider {
	return gatedProvider{Provider: p, gate: gate}
}

// gatedProvider is a Provider admitting only active members.
type gatedProvider struct {
	Provider
	gate MemberGate
}

// Authenticate implements Provider.
func (p gatedProvider) Authenticate(ctx context.Context, h http.Header) (Identity, error) {
	id, err := p.Provider.Authenticate(ctx, h)
	if err != nil {
		return Identity{}, err
	}
	if id.Email == "" {
		return Identity{}, ErrNotActiveMember
	}
	active, err := p.gate.ActiveMember(ctx, id.Email)
	if err != nil {
		return Identity{}, err
	}
	if !active {
		return Identity{}, ErrNotActiveMember
	}
	return id, nil
}
