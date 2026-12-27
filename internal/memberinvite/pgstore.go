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

// Sent returns when (UTC) each member of instance was invited, by lower-case email.
func (s *PGStore) Sent(ctx context.Context, instance string) (map[string]time.Time, error) {
	rows, err := sqlcdb.New(s.pool).ListMemberInvites(ctx, instance)
	if err != nil {
		return nil, fmt.Errorf("list member invites: %w", err)
	}
	sent := make(map[string]time.Time, len(rows))
	for _, row := range rows {
		sent[row.Email] = row.SentAt.Time.UTC()
	}
	return sent, nil
}

// Deliver runs send and records the invite of email (lower-case) to
// instance at at, unless it is already recorded: then it returns the
// recorded time with delivered false and does not call send. The record and
// send share one transaction, so a concurrent Deliver of the same member
// waits for this one and finds the record; a failed send records nothing
// (*SendError). A commit failing after the send leaves the email sent but
// unrecorded, so a later run sends it again.
func (s *PGStore) Deliver(ctx context.Context, instance, email string, at time.Time,
	send func(context.Context) error,
) (sentAt time.Time, delivered bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("begin tx: %w", err)
	}
	// Rollback is a safe no-op after a successful Commit (documented in pgx).
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	claimed, err := q.ClaimMemberInvite(ctx, sqlcdb.ClaimMemberInviteParams{
		Instance: instance,
		Email:    email,
		SentAt:   pgtype.Timestamptz{Time: at, Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		recorded, err := q.GetMemberInviteSentAt(ctx, sqlcdb.GetMemberInviteSentAtParams{Instance: instance, Email: email})
		if err != nil {
			return time.Time{}, false, fmt.Errorf("read member invite: %w", err)
		}
		return recorded.Time.UTC(), false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("record member invite: %w", err)
	}
	if err := send(ctx); err != nil {
		return time.Time{}, false, &SendError{Err: err}
	}
	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, false, fmt.Errorf("commit member invite (the email was sent): %w", err)
	}
	return claimed.Time.UTC(), true, nil
}
