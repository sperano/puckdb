package memberadmin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/membertz"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// PGStore reads and edits every instance's members (app_members) and reads
// their invitations and users.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore returns a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Roster reads instance's members, its users without a member row and the
// set Cloudflare Access was last applied with in one repeatable-read
// snapshot; Roster.Access stays empty (Service.Roster fills it).
func (s *PGStore) Roster(ctx context.Context, instance string) (Roster, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return Roster{}, err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Roster{}, fmt.Errorf("begin tx: %w", err)
	}
	// A read-only transaction has nothing to commit.
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	memberRows, err := q.ListAdminMembers(ctx, instance)
	if err != nil {
		return Roster{}, fmt.Errorf("list members: %w", err)
	}
	userRows, err := q.ListUnlistedAppUsers(ctx, instance)
	if err != nil {
		return Roster{}, fmt.Errorf("list users without a member row: %w", err)
	}
	grants, err := readGrants(ctx, q, instance)
	if err != nil {
		return Roster{}, err
	}
	roster := Roster{
		Members:  make([]Member, 0, len(memberRows)),
		Unlisted: make([]User, 0, len(userRows)),
		Grants:   grants,
	}
	for _, row := range memberRows {
		roster.Members = append(roster.Members, memberOf(row))
	}
	for _, row := range userRows {
		roster.Unlisted = append(roster.Unlisted, userOf(row))
	}
	return roster, nil
}

func memberOf(row sqlcdb.ListAdminMembersRow) Member {
	member := Member{
		MemberEntry: appuser.MemberEntry{Email: row.Email, Member: appuser.Member{
			Name: row.Name.String, YahooEmail: row.YahooEmail.String, Invite: row.Invite, Active: row.Active,
		}},
		Timezone:  row.Timezone.String,
		CreatedAt: row.CreatedAt.Time.UTC(),
		UpdatedAt: row.UpdatedAt.Time.UTC(),
		Login: Login{
			Users:          int(row.LoginUsers),
			FirstLoginAt:   optionalTime(row.FirstLoginAt),
			LastActivityAt: optionalTime(row.LastActivityAt),
		},
	}
	if row.SendCount.Valid {
		member.Invitation = &memberinvite.Record{
			FirstSentAt: row.FirstSentAt.Time.UTC(),
			LastSentAt:  row.LastSentAt.Time.UTC(),
			Sends:       int(row.SendCount.Int32),
		}
	}
	return member
}

func userOf(row sqlcdb.ListUnlistedAppUsersRow) User {
	return User{
		ID:             row.ID.String(),
		AuthProvider:   row.AuthProvider,
		Username:       row.Username,
		DisplayName:    row.DisplayName.String,
		Email:          row.Email.String,
		FirstSeenAt:    row.FirstSeenAt.Time.UTC(),
		LastActivityAt: optionalTime(row.LastActivityAt),
	}
}

func optionalTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	utc := t.Time.UTC()
	return &utc
}

func optionalText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

// member reads instance's member with the lower-case login email email,
// with its invitation and login tracking.
func (s *PGStore) member(ctx context.Context, instance, email string) (Member, error) {
	roster, err := s.Roster(ctx, instance)
	if err != nil {
		return Member{}, err
	}
	for _, member := range roster.Members {
		if member.Email == email {
			return member, nil
		}
	}
	return Member{}, fmt.Errorf("%w: %s on %s", ErrMemberNotFound, email, instance)
}

// Create adds entry (normalize) to instance and returns the stored member;
// ErrMemberExists when the instance has the login email already.
func (s *PGStore) Create(ctx context.Context, instance string, entry appuser.MemberEntry) (Member, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return Member{}, err
	}
	entry, err = normalize(entry)
	if err != nil {
		return Member{}, err
	}
	_, err = sqlcdb.New(s.pool).InsertAppMember(ctx, sqlcdb.InsertAppMemberParams{
		Instance:   instance,
		Email:      entry.Email,
		Name:       optionalText(entry.Name),
		YahooEmail: optionalText(entry.YahooEmail),
		Invite:     entry.Invite,
		Active:     entry.Active,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, fmt.Errorf("%w: %s on %s", ErrMemberExists, entry.Email, instance)
	}
	if err != nil {
		return Member{}, fmt.Errorf("insert member: %w", err)
	}
	return s.member(ctx, instance, entry.Email)
}

// Update applies patch to instance's member with the login email email
// (compared case-insensitively), validated as Create validates (the time
// zone by membertz.Normalize, membertz.ErrInvalidTimezone), and returns the
// stored member; ErrMemberNotFound when there is none.
func (s *PGStore) Update(ctx context.Context, instance, email string, patch Patch) (Member, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return Member{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Member{}, fmt.Errorf("begin tx: %w", err)
	}
	// Rollback is a safe no-op after a successful Commit (documented in pgx).
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	key := emailKey(email)
	row, err := q.GetAppMemberForUpdate(ctx, sqlcdb.GetAppMemberForUpdateParams{Instance: instance, Email: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, fmt.Errorf("%w: %s on %s", ErrMemberNotFound, key, instance)
	}
	if err != nil {
		return Member{}, fmt.Errorf("read member: %w", err)
	}
	stored := appuser.Member{Name: row.Name.String, YahooEmail: row.YahooEmail.String, Invite: row.Invite, Active: row.Active}
	entry, err := normalize(appuser.MemberEntry{Email: row.Email, Member: patch.apply(stored)})
	if err != nil {
		return Member{}, err
	}
	timezone := row.Timezone.String
	if patch.Timezone != nil {
		if timezone, err = membertz.Normalize(*patch.Timezone); err != nil {
			return Member{}, err
		}
	}
	if err := q.UpdateAppMember(ctx, sqlcdb.UpdateAppMemberParams{
		Instance:   instance,
		Email:      entry.Email,
		Name:       optionalText(entry.Name),
		YahooEmail: optionalText(entry.YahooEmail),
		Invite:     entry.Invite,
		Active:     entry.Active,
		Timezone:   optionalText(timezone),
	}); err != nil {
		return Member{}, fmt.Errorf("update member: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Member{}, fmt.Errorf("commit tx: %w", err)
	}
	return s.member(ctx, instance, entry.Email)
}

// SetActive sets whether instance's member with the login email email
// (compared case-insensitively) is active, and returns whether they were
// before; a member whose value does not change is left as it is (updated_at
// included). ErrMemberNotFound when there is none.
func (s *PGStore) SetActive(ctx context.Context, instance, email string, active bool) (bool, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return false, err
	}
	key := emailKey(email)
	var was bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		row, err := q.GetAppMemberForUpdate(ctx, sqlcdb.GetAppMemberForUpdateParams{Instance: instance, Email: key})
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: %s on %s", ErrMemberNotFound, key, instance)
		}
		if err != nil {
			return fmt.Errorf("read member: %w", err)
		}
		if was = row.Active; was == active {
			return nil
		}
		if err := q.SetAppMemberActive(ctx, sqlcdb.SetAppMemberActiveParams{
			Instance: instance, Email: key, Active: active,
		}); err != nil {
			return fmt.Errorf("set member active: %w", err)
		}
		return nil
	})
	return was, err
}

// Delete removes instance's member with the login email email (compared
// case-insensitively); its users, sessions and invitation record stay.
// ErrMemberNotFound when there is none.
func (s *PGStore) Delete(ctx context.Context, instance, email string) error {
	instance, err := instanceName(instance)
	if err != nil {
		return err
	}
	key := emailKey(email)
	_, err = sqlcdb.New(s.pool).DeleteAppMember(ctx, sqlcdb.DeleteAppMemberParams{Instance: instance, Email: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %s on %s", ErrMemberNotFound, key, instance)
	}
	if err != nil {
		return fmt.Errorf("delete member: %w", err)
	}
	return nil
}
