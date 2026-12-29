package appuser

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rs/zerolog/log"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ImportStatus is what an import did to one member.
type ImportStatus string

const (
	// ImportAdded: the member was not stored.
	ImportAdded ImportStatus = "added"
	// ImportUpdated: the stored member had other values, now replaced.
	ImportUpdated ImportStatus = "updated"
	// ImportUnchanged: the stored member already had these values.
	ImportUnchanged ImportStatus = "unchanged"
)

// ImportedMember is one imported member and what the import did to it.
type ImportedMember struct {
	MemberEntry
	// ActiveGiven is false when the entry did not state active: a new
	// member was added inactive, a stored one kept its value.
	ActiveGiven bool
	Status      ImportStatus
}

// Members reads the store's instance's members from app_members, each row
// validated on its own as NewMembers validates an entry. A row it refuses
// (one the table's checks accept, such as a yahoo_email that is not an
// address) is logged and left out, so it never hides the instance's other
// members or their later edits.
func (s *PGStore) Members(ctx context.Context) (Members, error) {
	rows, err := sqlcdb.New(s.pool).ListAppMembers(ctx, s.instance)
	if err != nil {
		return Members{}, fmt.Errorf("list members: %w", err)
	}
	members := Members{byEmail: make(map[string]Member, len(rows))}
	for _, row := range rows {
		member := Member{Name: row.Name.String, YahooEmail: row.YahooEmail.String, Invite: row.Invite, Active: row.Active}
		if err := members.add(row.Email, member); err != nil {
			log.Warn().Str("instance", s.instance).Str("email", row.Email).Err(err).
				Msg("stored member refused; left out of the instance's members until fixed")
		}
	}
	return members, nil
}

// ImportMembers adds every member to the store's instance, or replaces the
// stored values of a member already there, in one transaction; members
// stored but not given stay. An entry that does not state active
// (Members.ActiveGiven) adds an inactive member and leaves a stored one's
// as it is. A member without a Yahoo email is stored with its login email
// as the Yahoo email (withDefaultYahooEmail). Importing the same members again changes
// nothing (every one ImportUnchanged).
func (s *PGStore) ImportMembers(ctx context.Context, members Members) ([]ImportedMember, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	// Rollback is a safe no-op after a successful Commit (documented in pgx).
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	entries := members.Entries()
	imported := make([]ImportedMember, 0, len(entries))
	for _, entry := range entries {
		activeGiven := members.ActiveGiven(entry.Email)
		entry = withDefaultYahooEmail(entry)
		status, err := upsertMember(ctx, q, s.instance, entry, activeGiven)
		if err != nil {
			return nil, fmt.Errorf("import member %s: %w", entry.Email, err)
		}
		imported = append(imported, ImportedMember{MemberEntry: entry, ActiveGiven: activeGiven, Status: status})
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return imported, nil
}

// withDefaultYahooEmail gives an entry with no Yahoo email its login email as
// one, so the import stores the Yahoo email of a member the file gives none
// for. An entry's own Yahoo email is kept. Only the import applies it:
// ParseMembers and the members admin leave the field empty.
func withDefaultYahooEmail(entry MemberEntry) MemberEntry {
	if entry.YahooEmail == "" {
		entry.YahooEmail = entry.Email
	}
	return entry
}

// upsertMember stores entry; its Active only when activeGiven.
func upsertMember(ctx context.Context, q *sqlcdb.Queries, instance string, entry MemberEntry, activeGiven bool) (ImportStatus, error) {
	inserted, err := q.UpsertAppMember(ctx, sqlcdb.UpsertAppMemberParams{
		Instance:   instance,
		Email:      entry.Email,
		Name:       optionalText(entry.Name),
		YahooEmail: optionalText(entry.YahooEmail),
		Invite:     entry.Invite,
		Active:     pgtype.Bool{Bool: entry.Active, Valid: activeGiven},
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ImportUnchanged, nil
	case err != nil:
		return "", err
	case inserted:
		return ImportAdded, nil
	default:
		return ImportUpdated, nil
	}
}
