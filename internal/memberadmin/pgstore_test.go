package memberadmin

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/membertz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testInstance  = "maurice-test"
	otherInstance = "maurice-other"
	testURL       = "https://maurice.example.com"
)

// seeder inserts users, sessions, members and invites.
type seeder struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func openStore(t *testing.T) (*PGStore, seeder) {
	t.Helper()
	pool := pgtest.Open(t, "app_members", "app_member_invites", "app_users", "app_member_access_grants", "app_member_access_applies",
		"app_member_invite_templates")
	return NewPGStore(pool), seeder{t: t, pool: pool}
}

// user inserts a user of instance with email (empty: none) first seen at
// seen and returns its ID.
func (s seeder) user(instance, subject, email string, seen time.Time) string {
	s.t.Helper()
	var id string
	require.NoError(s.t, s.pool.QueryRow(context.Background(), `
		INSERT INTO app_users (instance, auth_provider, auth_subject, username, email, first_seen_at, profile_updated_at)
		VALUES ($1, 'authentik', $2, $2, NULLIF($3, ''), $4, $4) RETURNING id::text`,
		instance, subject, email, seen).Scan(&id))
	return id
}

// session inserts a session of user from started to lastActivity.
func (s seeder) session(user string, started, lastActivity time.Time) {
	s.t.Helper()
	_, err := s.pool.Exec(context.Background(), `
		INSERT INTO app_sessions (user_id, session_key_hash, started_at, last_activity_at)
		VALUES ($1, convert_to(gen_random_uuid()::text, 'UTF8'), $2, $3)`, user, started, lastActivity)
	require.NoError(s.t, err)
}

func (s seeder) invite(instance, email string, first, last time.Time, sends int) {
	s.t.Helper()
	_, err := s.pool.Exec(context.Background(), `
		INSERT INTO app_member_invites (instance, email, first_sent_at, last_sent_at, send_count)
		VALUES ($1, $2, $3, $4, $5)`, instance, email, first, last, sends)
	require.NoError(s.t, err)
}

func (s seeder) member(instance string, entry appuser.MemberEntry) {
	s.t.Helper()
	_, err := NewPGStore(s.pool).Create(context.Background(), instance, entry)
	require.NoError(s.t, err)
}

func TestRoster_JoinsInvitesAndLogins(t *testing.T) {
	store, seed := openStore(t)
	ctx := context.Background()
	seed.member(testInstance, appuser.MemberEntry{Email: "eric@example.com", Member: appuser.Member{Name: "Éric", Invite: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{YahooEmail: "j@yahoo.ca", Invite: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "zoe@example.com"})
	seed.member(otherInstance, appuser.MemberEntry{Email: "other@example.com"})

	// Éric: invited, then two login subjects with his email in another
	// case, the later activity after the invite.
	seed.invite(testInstance, "eric@example.com", t0, t0.Add(time.Hour), 2)
	first := seed.user(testInstance, "eric-a", "Eric@Example.com", t0.Add(-24*time.Hour))
	second := seed.user(testInstance, "eric-b", "eric@example.com", t0.Add(2*time.Hour))
	seed.session(first, t0.Add(-24*time.Hour), t0.Add(-23*time.Hour))
	seed.session(second, t0.Add(2*time.Hour), t0.Add(3*time.Hour))
	// Éric on another instance is not his login here.
	other := seed.user(otherInstance, "eric-a", "eric@example.com", t0.Add(10*time.Hour))
	seed.session(other, t0.Add(10*time.Hour), t0.Add(11*time.Hour))
	// Jean: invited, logged in before the invite only.
	seed.invite(testInstance, "jean@example.com", t0, t0, 1)
	jean := seed.user(testInstance, "jean", "jean@example.com", t0.Add(-2*time.Hour))
	seed.session(jean, t0.Add(-2*time.Hour), t0.Add(-time.Hour))
	// Users without a member row: one with an unknown email, one with none.
	bob := seed.user(testInstance, "bob", "Bob@example.com", t0.Add(5*time.Hour))
	seed.session(bob, t0.Add(5*time.Hour), t0.Add(6*time.Hour))
	seed.user(testInstance, "anon", "", t0.Add(4*time.Hour))

	roster, err := store.Roster(ctx, " "+testInstance+" ")
	require.NoError(t, err)
	require.Len(t, roster.Members, 3)

	eric := roster.Members[0]
	assert.Equal(t, appuser.MemberEntry{Email: "eric@example.com", Member: appuser.Member{Name: "Éric", Invite: true}}, eric.MemberEntry)
	assert.Equal(t, &memberinvite.Record{FirstSentAt: t0, LastSentAt: t0.Add(time.Hour), Sends: 2}, eric.Invitation)
	assert.Equal(t, Login{Users: 2, FirstLoginAt: at(-24 * time.Hour), LastActivityAt: at(3 * time.Hour)}, eric.Login)
	assert.Equal(t, new(true), eric.LoggedInSinceLastInvite())
	assert.False(t, eric.CreatedAt.IsZero())

	jeanMember := roster.Members[1]
	assert.Equal(t, "jean@example.com", jeanMember.Email)
	assert.Equal(t, Login{Users: 1, FirstLoginAt: at(-2 * time.Hour), LastActivityAt: at(-time.Hour)}, jeanMember.Login)
	assert.Equal(t, new(false), jeanMember.LoggedInSinceLastInvite())

	zoe := roster.Members[2]
	assert.Equal(t, "zoe@example.com", zoe.Email)
	assert.Nil(t, zoe.Invitation)
	assert.Equal(t, Login{}, zoe.Login, "never logged in")
	assert.Nil(t, zoe.LoggedInSinceLastInvite())

	require.Len(t, roster.Unlisted, 2)
	assert.Equal(t, User{ID: roster.Unlisted[0].ID, AuthProvider: "authentik", Username: "anon", FirstSeenAt: t0.Add(4 * time.Hour)},
		roster.Unlisted[0], "a user without email, by first login")
	assert.Equal(t, User{ID: bob, AuthProvider: "authentik", Username: "bob", Email: "Bob@example.com",
		FirstSeenAt: t0.Add(5 * time.Hour), LastActivityAt: at(6 * time.Hour)}, roster.Unlisted[1])

	_, err = store.Roster(ctx, "")
	assert.ErrorIs(t, err, ErrInvalidArgument)
}

func TestCreate(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()
	member, err := store.Create(ctx, testInstance, appuser.MemberEntry{Email: " Jean@Example.com", Member: appuser.Member{
		Name: " Jean ", YahooEmail: "j@yahoo.ca", Invite: true, Active: true,
	}})
	require.NoError(t, err)
	assert.Equal(t, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{
		Name: "Jean", YahooEmail: "j@yahoo.ca", Invite: true, Active: true}},
		member.MemberEntry)
	assert.Nil(t, member.Invitation)

	_, err = store.Create(ctx, testInstance, appuser.MemberEntry{Email: "JEAN@example.com"})
	require.ErrorIs(t, err, ErrMemberExists)
	assert.EqualError(t, err, "member already exists: jean@example.com on maurice-test")

	other, err := store.Create(ctx, otherInstance, appuser.MemberEntry{Email: "jean@example.com"})
	require.NoError(t, err, "members belong to one instance")
	assert.False(t, other.Active, "inactive unless given")

	_, err = store.Create(ctx, testInstance, appuser.MemberEntry{Email: "not-an-email"})
	require.ErrorIs(t, err, ErrInvalidEmail)
	_, err = store.Create(ctx, "", appuser.MemberEntry{Email: "a@example.com"})
	require.ErrorIs(t, err, ErrInvalidArgument)

	members, err := appuserMembers(t, store, testInstance)
	require.NoError(t, err)
	assert.Equal(t, 1, members.Len(), "refused creates stored nothing")
}

func appuserMembers(t *testing.T, store *PGStore, instance string) (appuser.Members, error) {
	t.Helper()
	users, err := appuser.NewPGStore(store.pool, instance, appuser.SessionIdleTimeout)
	require.NoError(t, err)
	return users.Members(context.Background())
}

func TestUpdate(t *testing.T) {
	store, seed := openStore(t)
	ctx := context.Background()
	seed.member(testInstance, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{Name: "Jean", YahooEmail: "j@yahoo.ca"}})

	member, err := store.Update(ctx, testInstance, " JEAN@example.com ", Patch{Invite: new(true)})
	require.NoError(t, err)
	assert.Equal(t, appuser.Member{Name: "Jean", YahooEmail: "j@yahoo.ca", Invite: true}, member.Member, "omitted fields stay")

	member, err = store.Update(ctx, testInstance, "jean@example.com", Patch{Name: new(" Jean-Luc "), YahooEmail: new("")})
	require.NoError(t, err)
	assert.Equal(t, appuser.Member{Name: "Jean-Luc", Invite: true}, member.Member, "trimmed name, cleared Yahoo email")
	assert.False(t, member.UpdatedAt.Before(member.CreatedAt))

	_, err = store.Update(ctx, testInstance, "jean@example.com", Patch{YahooEmail: new("yahoo")})
	require.ErrorIs(t, err, ErrInvalidEmail)
	members, err := appuserMembers(t, store, testInstance)
	require.NoError(t, err)
	stored, _ := members.Lookup("jean@example.com")
	assert.Equal(t, appuser.Member{Name: "Jean-Luc", Invite: true}, stored, "a refused edit changes nothing")

	member, err = store.Update(ctx, testInstance, "jean@example.com", Patch{Active: new(true)})
	require.NoError(t, err)
	assert.Equal(t, appuser.Member{Name: "Jean-Luc", Invite: true, Active: true}, member.Member, "made active")
	member, err = store.Update(ctx, testInstance, "jean@example.com", Patch{Name: new("Jean")})
	require.NoError(t, err)
	assert.True(t, member.Active, "omitted active stays")
	member, err = store.Update(ctx, testInstance, "jean@example.com", Patch{Active: new(false)})
	require.NoError(t, err)
	assert.False(t, member.Active, "made inactive")

	_, err = store.Update(ctx, otherInstance, "jean@example.com", Patch{Invite: new(true)})
	require.ErrorIs(t, err, ErrMemberNotFound)
	assert.EqualError(t, err, "member not found: jean@example.com on maurice-other")
}

// TestUpdate_Timezone: the admin edit sets, keeps, clears and refuses a
// member's time zone, and the roster reads it back.
func TestUpdate_Timezone(t *testing.T) {
	store, seed := openStore(t)
	ctx := context.Background()
	seed.member(testInstance, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{Name: "Jean"}})

	member, err := store.Update(ctx, testInstance, "jean@example.com", Patch{Timezone: new(" America/New_York ")})
	require.NoError(t, err)
	assert.Equal(t, "America/New_York", member.Timezone, "trimmed and stored")

	member, err = store.Update(ctx, testInstance, "jean@example.com", Patch{Invite: new(true)})
	require.NoError(t, err)
	assert.Equal(t, "America/New_York", member.Timezone, "omitted time zone stays")

	_, err = store.Update(ctx, testInstance, "jean@example.com", Patch{Timezone: new("America/Nowhere"), Name: new("Jacques")})
	require.ErrorIs(t, err, membertz.ErrInvalidTimezone)
	roster, err := store.Roster(ctx, testInstance)
	require.NoError(t, err)
	require.Len(t, roster.Members, 1)
	assert.Equal(t, "America/New_York", roster.Members[0].Timezone, "a refused edit changes nothing")
	assert.Equal(t, "Jean", roster.Members[0].Name, "a refused edit changes nothing")

	member, err = store.Update(ctx, testInstance, "jean@example.com", Patch{Timezone: new("")})
	require.NoError(t, err)
	assert.Equal(t, "", member.Timezone, "cleared")
}

func TestSetActive(t *testing.T) {
	store, seed := openStore(t)
	ctx := context.Background()
	seed.member(testInstance, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{Name: "Jean"}})
	seed.member(otherInstance, appuser.MemberEntry{Email: "jean@example.com"})
	before, err := store.member(ctx, testInstance, "jean@example.com")
	require.NoError(t, err)

	was, err := store.SetActive(ctx, testInstance, "nobody@example.com", true)
	require.ErrorIs(t, err, ErrMemberNotFound)
	assert.False(t, was)

	was, err = store.SetActive(ctx, testInstance, "jean@example.com", false)
	require.NoError(t, err)
	assert.False(t, was)
	same, err := store.member(ctx, testInstance, "jean@example.com")
	require.NoError(t, err)
	assert.Equal(t, before.UpdatedAt, same.UpdatedAt, "no change, updated_at kept")

	was, err = store.SetActive(ctx, testInstance, " JEAN@Example.com ", true)
	require.NoError(t, err)
	assert.False(t, was, "was inactive")
	after, err := store.member(ctx, testInstance, "jean@example.com")
	require.NoError(t, err)
	assert.Equal(t, appuser.Member{Name: "Jean", Active: true}, after.Member, "only active changed")
	assert.True(t, after.UpdatedAt.After(before.UpdatedAt), "updated_at moved")
	others, err := appuserMembers(t, store, otherInstance)
	require.NoError(t, err)
	stored, _ := others.Lookup("jean@example.com")
	assert.False(t, stored.Active, "another instance's member is untouched")

	was, err = store.SetActive(ctx, testInstance, "jean@example.com", true)
	require.NoError(t, err)
	assert.True(t, was, "already active")
	was, err = store.SetActive(ctx, testInstance, "jean@example.com", false)
	require.NoError(t, err)
	assert.True(t, was)

	_, err = store.SetActive(ctx, "", "jean@example.com", true)
	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestDelete(t *testing.T) {
	store, seed := openStore(t)
	ctx := context.Background()
	seed.member(testInstance, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{Invite: true}})
	seed.invite(testInstance, "jean@example.com", t0, t0, 1)
	user := seed.user(testInstance, "jean", "jean@example.com", t0)

	require.ErrorIs(t, store.Delete(ctx, otherInstance, "jean@example.com"), ErrMemberNotFound)
	require.NoError(t, store.Delete(ctx, testInstance, "Jean@Example.com"))
	require.ErrorIs(t, store.Delete(ctx, testInstance, "jean@example.com"), ErrMemberNotFound, "already gone")

	roster, err := store.Roster(ctx, testInstance)
	require.NoError(t, err)
	assert.Empty(t, roster.Members)
	require.Len(t, roster.Unlisted, 1, "the user stays, now without a member row")
	assert.Equal(t, user, roster.Unlisted[0].ID)

	sent, err := memberinvite.NewPGStore(store.pool).Sent(ctx, testInstance)
	require.NoError(t, err)
	assert.Contains(t, sent, "jean@example.com", "the invitation record stays")
}
