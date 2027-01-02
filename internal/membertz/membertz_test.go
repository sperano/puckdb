package membertz

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
)

func TestLoad(t *testing.T) {
	loc, name, err := Load(" America/Los_Angeles ")
	require.NoError(t, err)
	assert.Equal(t, "America/Los_Angeles", name)
	assert.Equal(t, "America/Los_Angeles", loc.String())

	for _, bad := range []string{"", "  ", "Local", "America/Nowhere", "../etc/passwd", "/etc/localtime",
		"EST+5"} {
		t.Run(bad, func(t *testing.T) {
			_, _, err := Load(bad)
			require.ErrorIs(t, err, ErrInvalidTimezone)
			assert.Contains(t, err.Error(), "is not an IANA time zone name")
		})
	}
}

// An over-long name is refused without being echoed in the error.
func TestLoad_TooLongIsNotEchoed(t *testing.T) {
	long := strings.Repeat("A", MaxNameLength+1)
	_, _, err := Load(long)
	require.ErrorIs(t, err, ErrInvalidTimezone)
	assert.Equal(t, "invalid time zone: a time zone name is at most 64 bytes", err.Error())
	assert.NotContains(t, err.Error(), long)
}

// A wrong-case name is refused where zone names are looked up exactly, as in
// the pod; a case-insensitive host file system (macOS, Windows) may load it
// from the system's zoneinfo.
func TestLoad_RefusesWrongCase(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("the host's zoneinfo is on a case-insensitive file system")
	}
	_, _, err := Load("america/new_york")
	require.ErrorIs(t, err, ErrInvalidTimezone)
}

func TestNormalize(t *testing.T) {
	name, err := Normalize(" ")
	require.NoError(t, err)
	assert.Equal(t, "", name, "blank clears")
	name, err = Normalize("Europe/Paris ")
	require.NoError(t, err)
	assert.Equal(t, "Europe/Paris", name)
	_, err = Normalize("Mars/Olympus")
	require.ErrorIs(t, err, ErrInvalidTimezone)
}

const (
	testInstance  = "maurice-test"
	otherInstance = "maurice-other"
)

func openStore(t *testing.T) (*PGStore, *pgxpool.Pool) {
	t.Helper()
	pool := pgtest.Open(t, "app_members", "app_users")
	return NewPGStore(pool), pool
}

func insertUser(t *testing.T, pool *pgxpool.Pool, instance, subject, email string) string {
	t.Helper()
	var id string
	require.NoError(t, pool.QueryRow(context.Background(), `
		INSERT INTO app_users (instance, auth_provider, auth_subject, username, email, first_seen_at, profile_updated_at)
		VALUES ($1, 'cloudflare', $2, $2, NULLIF($3, ''), now(), now()) RETURNING id::text`,
		instance, subject, email).Scan(&id))
	return id
}

func insertMember(t *testing.T, pool *pgxpool.Pool, instance, email, zone string) {
	t.Helper()
	_, err := pool.Exec(context.Background(),
		`INSERT INTO app_members (instance, email, timezone) VALUES ($1, $2, NULLIF($3, ''))`, instance, email, zone)
	require.NoError(t, err)
}

func storedZone(t *testing.T, pool *pgxpool.Pool, instance, email string) string {
	t.Helper()
	var zone *string
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT timezone FROM app_members WHERE instance = $1 AND email = $2`, instance, email).Scan(&zone))
	if zone == nil {
		return ""
	}
	return *zone
}

func TestForUser(t *testing.T) {
	store, pool := openStore(t)
	ctx := context.Background()
	jean := insertUser(t, pool, testInstance, "jean", "Jean@Example.com")
	marie := insertUser(t, pool, testInstance, "marie", "marie@example.com")
	stranger := insertUser(t, pool, testInstance, "stranger", "stranger@example.com")
	noEmail := insertUser(t, pool, testInstance, "anon", "")
	insertMember(t, pool, testInstance, "jean@example.com", "America/New_York")
	insertMember(t, pool, testInstance, "marie@example.com", "")
	insertMember(t, pool, otherInstance, "stranger@example.com", "Europe/Paris")

	for name, c := range map[string]struct{ user, want string }{
		"member with a zone, email compared lower-cased": {jean, "America/New_York"},
		"member without a zone":                          {marie, ""},
		"another instance's member row is not read":      {stranger, ""},
		"user without an email":                          {noEmail, ""},
	} {
		t.Run(name, func(t *testing.T) {
			zone, err := store.ForUser(ctx, c.user)
			require.NoError(t, err)
			assert.Equal(t, c.want, zone)
		})
	}
}

// TestSetForUser: a user sets, and clears, the zone of their own member row
// only; no other member's row (same instance, or the same email on another
// instance) changes, and a user without a member row or an invalid zone
// stores nothing.
func TestSetForUser(t *testing.T) {
	store, pool := openStore(t)
	ctx := context.Background()
	jean := insertUser(t, pool, testInstance, "jean", "jean@example.com")
	stranger := insertUser(t, pool, testInstance, "stranger", "stranger@example.com")
	insertMember(t, pool, testInstance, "jean@example.com", "")
	insertMember(t, pool, testInstance, "marie@example.com", "Europe/Paris")
	insertMember(t, pool, otherInstance, "jean@example.com", "Asia/Tokyo")

	zone, err := store.SetForUser(ctx, jean, " America/Los_Angeles")
	require.NoError(t, err)
	assert.Equal(t, "America/Los_Angeles", zone)
	assert.Equal(t, "America/Los_Angeles", storedZone(t, pool, testInstance, "jean@example.com"))
	assert.Equal(t, "Europe/Paris", storedZone(t, pool, testInstance, "marie@example.com"), "another member untouched")
	assert.Equal(t, "Asia/Tokyo", storedZone(t, pool, otherInstance, "jean@example.com"), "another instance untouched")

	_, err = store.SetForUser(ctx, jean, "America/Nowhere")
	require.ErrorIs(t, err, ErrInvalidTimezone)
	assert.Equal(t, "America/Los_Angeles", storedZone(t, pool, testInstance, "jean@example.com"), "refused: unchanged")

	_, err = store.SetForUser(ctx, stranger, "America/New_York")
	require.ErrorIs(t, err, ErrNotAMember)

	zone, err = store.SetForUser(ctx, jean, "")
	require.NoError(t, err)
	assert.Equal(t, "", zone)
	assert.Equal(t, "", storedZone(t, pool, testInstance, "jean@example.com"), "cleared")
}

func TestSetForUser_RefusesMalformedUserID(t *testing.T) {
	store := NewPGStore(nil)
	_, err := store.SetForUser(context.Background(), "not-a-uuid", "UTC")
	require.ErrorContains(t, err, `invalid user id "not-a-uuid"`)
	_, err = store.ForUser(context.Background(), "not-a-uuid")
	require.ErrorContains(t, err, `invalid user id "not-a-uuid"`)
}
