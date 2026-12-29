package memberadmin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// MaxAccessEmails bounds the emails one RecordAccess call records.
const MaxAccessEmails = 10000

// readGrants reads instance's applied set and last apply through q.
func readGrants(ctx context.Context, q *sqlcdb.Queries, instance string) (Grants, error) {
	emails, err := q.ListAppMemberAccessGrants(ctx, instance)
	if err != nil {
		return Grants{}, fmt.Errorf("list access grants: %w", err)
	}
	// Sorted in Go: Grants.Has searches by byte order, which the
	// database's collation need not follow.
	slices.Sort(emails)
	grants := Grants{Emails: emails}
	apply, err := q.GetAppMemberAccessApply(ctx, instance)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return grants, nil
	case err != nil:
		return Grants{}, fmt.Errorf("read access apply: %w", err)
	}
	grants.AppliedAt = optionalTime(apply.AppliedAt)
	return grants, nil
}

// AccessGrants reads the set Cloudflare Access was last applied with on
// instance.
func (s *PGStore) AccessGrants(ctx context.Context, instance string) (Grants, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return Grants{}, err
	}
	return readGrants(ctx, sqlcdb.New(s.pool), instance)
}

// AccessList returns instance's active member login emails, lower-cased and
// sorted: the list Cloudflare Access is to be applied with.
func (s *PGStore) AccessList(ctx context.Context, instance string) ([]string, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return nil, err
	}
	emails, err := sqlcdb.New(s.pool).ListActiveAppMemberEmails(ctx, instance)
	if err != nil {
		return nil, fmt.Errorf("list active member emails: %w", err)
	}
	slices.Sort(emails)
	return emails, nil
}

// RecordAccess records emails (validated as login emails, lower-cased,
// each once; none is allowed) as the set Cloudflare Access was applied with
// on instance at at, replacing the instance's whole set and last apply in
// one transaction. The set need not match the current members: a member
// added during the apply stays pending. It returns the apply time.
func (s *PGStore) RecordAccess(ctx context.Context, instance string, emails []string, at time.Time) (time.Time, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return time.Time{}, err
	}
	if len(emails) > MaxAccessEmails {
		return time.Time{}, fmt.Errorf("%w: %d emails, at most %d", ErrInvalidArgument, len(emails), MaxAccessEmails)
	}
	emails, err = normalizeAccessEmails(emails)
	if err != nil {
		return time.Time{}, err
	}
	// At the database's precision, so the time returned is the one read.
	at = at.UTC().Truncate(time.Microsecond)
	appliedAt := pgtype.Timestamptz{Time: at, Valid: true}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		// First: the upsert locks the instance's row, so a concurrent
		// record waits here and replaces the set after this one.
		if err := q.UpsertAppMemberAccessApply(ctx, sqlcdb.UpsertAppMemberAccessApplyParams{
			Instance: instance, AppliedAt: appliedAt, Emails: int32(len(emails)),
		}); err != nil {
			return fmt.Errorf("record access apply: %w", err)
		}
		if err := q.DeleteAppMemberAccessGrants(ctx, instance); err != nil {
			return fmt.Errorf("delete access grants: %w", err)
		}
		if err := q.InsertAppMemberAccessGrants(ctx, sqlcdb.InsertAppMemberAccessGrantsParams{
			Instance: instance, Emails: emails, AppliedAt: appliedAt,
		}); err != nil {
			return fmt.Errorf("insert access grants: %w", err)
		}
		return nil
	})
	if err != nil {
		return time.Time{}, err
	}
	return at, nil
}
