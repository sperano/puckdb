package appuser

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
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
	Status ImportStatus
}

// Members reads the store's instance's members from app_members, validated
// as NewMembers does.
func (s *PGStore) Members(ctx context.Context) (Members, error) {
	rows, err := sqlcdb.New(s.pool).ListAppMembers(ctx, s.instance)
	if err != nil {
		return Members{}, fmt.Errorf("list members: %w", err)
	}
	entries := make([]MemberEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, MemberEntry{Email: row.Email, Member: Member{
			Name: row.Name.String, YahooEmail: row.YahooEmail.String, Invite: row.Invite,
		}})
	}
	members, err := NewMembers(entries)
	if err != nil {
		return Members{}, fmt.Errorf("instance %s members: %w", s.instance, err)
	}
	return members, nil
}

// ImportMembers adds every member to the store's instance, or replaces the
// stored values of a member already there, in one transaction; members
// stored but not given stay. Importing the same members again changes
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
		status, err := upsertMember(ctx, q, s.instance, entry)
		if err != nil {
			return nil, fmt.Errorf("import member %s: %w", entry.Email, err)
		}
		imported = append(imported, ImportedMember{MemberEntry: entry, Status: status})
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return imported, nil
}

func upsertMember(ctx context.Context, q *sqlcdb.Queries, instance string, entry MemberEntry) (ImportStatus, error) {
	inserted, err := q.UpsertAppMember(ctx, sqlcdb.UpsertAppMemberParams{
		Instance:   instance,
		Email:      entry.Email,
		Name:       optionalText(entry.Name),
		YahooEmail: optionalText(entry.YahooEmail),
		Invite:     entry.Invite,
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
