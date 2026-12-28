package memberinvite

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// PGStore records sent invites in app_member_invites.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore returns a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// SendError is a failure of the send function Deliver runs: nothing was
// recorded, and the next run tries the member again.
type SendError struct {
	Err error
}

func (e *SendError) Error() string { return "send invite: " + e.Err.Error() }
func (e *SendError) Unwrap() error { return e.Err }

// Record is what app_member_invites holds of one member's invitations
// (UTC times).
type Record struct {
	FirstSentAt time.Time
	LastSentAt  time.Time
	Sends       int
}

func recordOf(first, last pgtype.Timestamptz, sends int32) Record {
	return Record{FirstSentAt: first.Time.UTC(), LastSentAt: last.Time.UTC(), Sends: int(sends)}
}

// Sent returns each invited member of instance's record, by lower-case email.
func (s *PGStore) Sent(ctx context.Context, instance string) (map[string]Record, error) {
	rows, err := sqlcdb.New(s.pool).ListMemberInvites(ctx, instance)
	if err != nil {
		return nil, fmt.Errorf("list member invites: %w", err)
	}
	sent := make(map[string]Record, len(rows))
	for _, row := range rows {
		sent[row.Email] = recordOf(row.FirstSentAt, row.LastSentAt, row.SendCount)
	}
	return sent, nil
}

// Deliver runs send and records the invite of email (lower-case) to
// instance at at, returning the record with delivered true. Without resend,
// a member already recorded is not sent again: Deliver returns their record
// with delivered false and does not call send. With resend, it is sent
// again, and the record keeps its first send, takes at as its last and
// counts one more. The record and send share one transaction, so a
// concurrent Deliver of the same member waits for this one (and, without
// resend, finds the record); a failed send records nothing (*SendError). A
// commit failing after the send leaves the email sent but unrecorded, so a
// later run sends it again.
func (s *PGStore) Deliver(ctx context.Context, instance, email string, at time.Time, resend bool,
	send func(context.Context) error,
) (record Record, delivered bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Record{}, false, fmt.Errorf("begin tx: %w", err)
	}
	// Rollback is a safe no-op after a successful Commit (documented in pgx).
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	record, claimed, err := claim(ctx, q, instance, email, at, resend)
	if err != nil {
		return Record{}, false, err
	}
	if !claimed {
		return record, false, nil
	}
	if err := send(ctx); err != nil {
		return Record{}, false, &SendError{Err: err}
	}
	if err := tx.Commit(ctx); err != nil {
		return Record{}, false, fmt.Errorf("commit member invite (the email was sent): %w", err)
	}
	return record, true, nil
}

// claim records one invite of email at at, locking its row; claimed is false
// (and record the stored one) when, without resend, one was recorded already.
func claim(ctx context.Context, q *sqlcdb.Queries, instance, email string, at time.Time, resend bool) (record Record, claimed bool, err error) {
	sentAt := pgtype.Timestamptz{Time: at, Valid: true}
	if resend {
		row, err := q.ClaimMemberResend(ctx, sqlcdb.ClaimMemberResendParams{Instance: instance, Email: email, FirstSentAt: sentAt})
		if err != nil {
			return Record{}, false, fmt.Errorf("record member invite: %w", err)
		}
		return recordOf(row.FirstSentAt, row.LastSentAt, row.SendCount), true, nil
	}
	row, err := q.ClaimMemberInvite(ctx, sqlcdb.ClaimMemberInviteParams{Instance: instance, Email: email, FirstSentAt: sentAt})
	if errors.Is(err, pgx.ErrNoRows) {
		stored, err := q.GetMemberInvite(ctx, sqlcdb.GetMemberInviteParams{Instance: instance, Email: email})
		if err != nil {
			return Record{}, false, fmt.Errorf("read member invite: %w", err)
		}
		return recordOf(stored.FirstSentAt, stored.LastSentAt, stored.SendCount), false, nil
	}
	if err != nil {
		return Record{}, false, fmt.Errorf("record member invite: %w", err)
	}
	return recordOf(row.FirstSentAt, row.LastSentAt, row.SendCount), true, nil
}
