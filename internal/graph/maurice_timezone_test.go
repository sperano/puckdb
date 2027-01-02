package graph

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/membertz"
)

// fakeTimezones records the user of each call and answers with its fields.
type fakeTimezones struct {
	zone  string
	err   error
	users []string
	set   []string
}

func (f *fakeTimezones) ForUser(_ context.Context, userID string) (string, error) {
	f.users = append(f.users, userID)
	return f.zone, f.err
}

func (f *fakeTimezones) SetForUser(_ context.Context, userID, name string) (string, error) {
	f.users = append(f.users, userID)
	f.set = append(f.set, name)
	// Trimmed as membertz.Normalize does, so a resolver echoing its argument
	// instead of the stored name is caught.
	return strings.TrimSpace(name), f.err
}

// mauriceSetTimezone needs the request's user, is scoped by it, passes null
// as a clear, and fails without a store.
func TestMauriceSetTimezone_RequiresAndScopesByUser(t *testing.T) {
	zones := &fakeTimezones{}
	r := &Resolver{MauriceTimezones: zones}

	_, err := r.mauriceSetTimezone(context.Background(), new("UTC"))
	require.ErrorIs(t, err, appuser.ErrUnauthenticated)
	assert.Empty(t, zones.users, "an unauthenticated request never reaches the store")

	ctx := appuser.WithUser(context.Background(), appuser.User{ID: "user-1", FirstName: "Jean"})
	me, err := r.mauriceSetTimezone(ctx, new(" America/New_York "))
	require.NoError(t, err)
	assert.Equal(t, "Jean", me.FirstName)
	assert.Equal(t, new("America/New_York"), me.Timezone, "the stored name, not the argument")
	me, err = r.mauriceSetTimezone(ctx, nil)
	require.NoError(t, err)
	assert.Nil(t, me.Timezone, "cleared")
	assert.Equal(t, []string{"user-1", "user-1"}, zones.users)
	assert.Equal(t, []string{" America/New_York ", ""}, zones.set)

	_, err = (&Resolver{}).mauriceSetTimezone(ctx, new("UTC"))
	require.ErrorIs(t, err, errTimezonesNotConfigured)
}

func TestMauriceTimezoneErrors(t *testing.T) {
	ctx := appuser.WithUser(context.Background(), appuser.User{ID: "user-1"})
	invalid := fmt.Errorf("%w: \"Mars/Olympus\" is not an IANA time zone name", membertz.ErrInvalidTimezone)
	cases := map[string]struct {
		err  error
		want any
	}{
		"invalid zone":  {invalid, map[string]any{"code": ErrorCodeInvalidArgument, "field": "timezone"}},
		"not a member":  {membertz.ErrNotAMember, map[string]any{"code": ErrorCodeMemberNotFound}},
		"storage fault": {errors.New("pq: relation app_members does not exist"), nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := (&Resolver{MauriceTimezones: &fakeTimezones{err: c.err}}).mauriceSetTimezone(ctx, new("x"))
			if c.want == nil {
				require.ErrorIs(t, err, errMauriceInternal, "no SQL text reaches the client")
				return
			}
			var gqlErr *gqlerror.Error
			require.ErrorAs(t, err, &gqlErr)
			assert.Equal(t, c.err.Error(), gqlErr.Message)
			assert.Equal(t, c.want, gqlErr.Extensions)
		})
	}
	_, err := (&Resolver{MauriceTimezones: &fakeTimezones{err: context.Canceled}}).mauriceMe(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

// TestMauriceTimezone_EndToEnd: through the real schema and membertz on
// PostgreSQL, a member reads and sets their own zone, an invalid zone fails
// with INVALID_ARGUMENT and field timezone, a user without a member row gets
// MEMBER_NOT_FOUND, no call changes another member's zone, and the mutation
// takes no argument naming another member.
func TestMauriceTimezone_EndToEnd(t *testing.T) {
	pool := pgtest.Open(t, "app_members")
	instance := fmt.Sprintf("tz-test-%d", rand.Int64())
	jean := seedTimezoneUser(t, pool, instance, "jean@example.com")
	marie := seedTimezoneUser(t, pool, instance, "marie@example.com")
	stranger := seedTimezoneUser(t, pool, instance, "stranger@example.com")
	for _, member := range []struct{ email, zone string }{{"jean@example.com", ""}, {"marie@example.com", "Europe/Paris"}} {
		_, err := pool.Exec(context.Background(),
			`INSERT INTO app_members (instance, email, timezone) VALUES ($1, $2, NULLIF($3, ''))`, instance, member.email, member.zone)
		require.NoError(t, err)
	}
	server := newTeamPickerServer(t, &Resolver{MauriceTimezones: membertz.NewPGStore(pool)})
	as := func(user string) http.Header { return http.Header{"X-Test-User": {user}} }

	resp := postGraphQL(t, server, as(marie), `{ mauriceMe { timezone } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceMe": {"timezone": "Europe/Paris"}}`, string(resp.Data))

	const set = `mutation($tz: String) { mauriceSetTimezone(timezone: $tz) { timezone } }`
	resp = postGraphQL(t, server, as(jean), set, map[string]any{"tz": "America/Los_Angeles"})
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceSetTimezone": {"timezone": "America/Los_Angeles"}}`, string(resp.Data))
	resp = postGraphQL(t, server, as(jean), `{ mauriceMe { timezone } }`, nil)
	assert.JSONEq(t, `{"mauriceMe": {"timezone": "America/Los_Angeles"}}`, string(resp.Data))

	resp = postGraphQL(t, server, as(jean), set, map[string]any{"tz": "Mars/Olympus"})
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, ErrorCodeInvalidArgument, resp.Errors[0].Extensions["code"])
	assert.Equal(t, "timezone", resp.Errors[0].Extensions["field"])

	resp = postGraphQL(t, server, as(stranger), set, map[string]any{"tz": "America/New_York"})
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, ErrorCodeMemberNotFound, resp.Errors[0].Extensions["code"])
	resp = postGraphQL(t, server, as(stranger), `{ mauriceMe { timezone } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceMe": {"timezone": null}}`, string(resp.Data))

	resp = postGraphQL(t, server, as(jean),
		`mutation { mauriceSetTimezone(timezone: "Asia/Tokyo", email: "marie@example.com") { timezone } }`, nil)
	require.Len(t, resp.Errors, 1, "no argument names another member")
	resp = postGraphQL(t, server, nil, set, map[string]any{"tz": "UTC"})
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, appuser.ErrUnauthenticated.Error(), resp.Errors[0].Message)

	assert.Equal(t, "America/Los_Angeles", memberZone(t, pool, instance, "jean@example.com"), "the refused calls changed nothing")
	assert.Equal(t, "Europe/Paris", memberZone(t, pool, instance, "marie@example.com"), "another member's zone never changes")

	resp = postGraphQL(t, server, as(jean), set, map[string]any{"tz": nil})
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceSetTimezone": {"timezone": null}}`, string(resp.Data))
	assert.Equal(t, "", memberZone(t, pool, instance, "jean@example.com"), "null clears")
}

func seedTimezoneUser(t *testing.T, pool *pgxpool.Pool, instance, email string) string {
	t.Helper()
	var id string
	require.NoError(t, pool.QueryRow(context.Background(), `
		INSERT INTO app_users (instance, auth_provider, auth_subject, username, email)
		VALUES ($1, 'cloudflare', $2, $2, $2) RETURNING id::text`, instance, email).Scan(&id))
	return id
}

func memberZone(t *testing.T, pool *pgxpool.Pool, instance, email string) string {
	t.Helper()
	var zone *string
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT timezone FROM app_members WHERE instance = $1 AND email = $2`, instance, email).Scan(&zone))
	if zone == nil {
		return ""
	}
	return *zone
}
