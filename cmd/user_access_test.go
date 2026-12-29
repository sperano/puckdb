package cmd

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/graph"
	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const accessTestRecipe = "just cloudflared"

// newMemberAccessAPI serves the real API router, with the real @admin
// directive accepting teamOfferAdminToken, over the members admin of pool
// gating instance, and returns its address.
func newMemberAccessAPI(t *testing.T, pool *pgxpool.Pool, instance string) string {
	t.Helper()
	passThrough := func(next http.Handler) http.Handler { return next }
	admin := memberadmin.NewService(pool, memberadmin.InviteConfig{}, memberadmin.AccessRecipes{instance: accessTestRecipe})
	router := setupAPIRouter(nil, &graph.Resolver{MauriceMembers: admin},
		appSessions{filter: passThrough, resolve: passThrough},
		apiAuth{admin: graph.AdminAuth{Token: teamOfferAdminToken}})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server.URL
}

func TestParseAccessEmails(t *testing.T) {
	emails, err := parseAccessEmails(strings.NewReader(`["a@example.com", "b@example.com"]` + "\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, emails)
	emails, err = parseAccessEmails(strings.NewReader(`[]`))
	require.NoError(t, err)
	assert.Equal(t, []string{}, emails, "an empty set is a set")

	for _, in := range []string{`null`, `{"a": 1}`, `[1]`, ``, `"a@example.com"`,
		`["a@example.com"] ["b@example.com"]`, `["a@example.com"]x`, `["a@example.com"] null`} {
		_, err := parseAccessEmails(strings.NewReader(in))
		require.ErrorIs(t, err, errAccessEmailsNotArray, in)
	}
}

func TestReadAccessEmails_FileOrStdin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "emails.json")
	require.NoError(t, os.WriteFile(path, []byte(`["file@example.com"]`), 0o600))
	stdin := strings.NewReader(`["stdin@example.com"]`)
	emails, err := readAccessEmails(path, stdin)
	require.NoError(t, err)
	assert.Equal(t, []string{"file@example.com"}, emails, "the file wins over stdin")
	emails, err = readAccessEmails("", stdin)
	require.NoError(t, err)
	assert.Equal(t, []string{"stdin@example.com"}, emails)
	_, err = readAccessEmails(filepath.Join(t.TempDir(), "missing.json"), stdin)
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.ErrorContains(t, err, "--access-emails-file: ")
}

// access-list's output, fed to record-access, puts the instance in sync,
// through the real API and the admin token alone.
func TestAccessListRecordAccess_RoundTrip(t *testing.T) {
	pool := pgtest.Open(t, "app_members", "app_member_access_grants", "app_member_access_applies")
	instance := fmt.Sprintf("access-%d", newMauriceTeamsLeagueID())
	storeMembers(t, pool, instance, "Zoe@Example.com: {active: true}\neric@example.com: {active: true}\noff@example.com: {}\n")
	api := newTeamOfferClient(newMemberAccessAPI(t, pool, instance), teamOfferAdminToken)
	ctx := context.Background()

	var list bytes.Buffer
	require.NoError(t, printAccessList(ctx, &list, api, instance))
	assert.Equal(t, `["eric@example.com","zoe@example.com"]`+"\n", list.String(), "active members only")

	emails, err := parseAccessEmails(&list)
	require.NoError(t, err)
	before := time.Now().Add(-time.Second)
	var out bytes.Buffer
	require.NoError(t, recordAccess(ctx, &out, api, instance, emails))
	assert.Regexp(t, fmt.Sprintf(`^Recorded Cloudflare Access on instance %q as applied at \S+Z with the 2 email\(s\) given.\n$`, instance), out.String())

	service := memberadmin.NewService(pool, memberadmin.InviteConfig{}, memberadmin.AccessRecipes{instance: accessTestRecipe})
	roster, err := service.Roster(ctx, instance)
	require.NoError(t, err)
	assert.Empty(t, roster.Access.Steps, "in sync once recorded")
	require.NotNil(t, roster.Grants.AppliedAt)
	assert.False(t, roster.Grants.AppliedAt.Before(before))

	var empty bytes.Buffer
	require.NoError(t, printAccessList(ctx, &empty, api, "access-no-members"))
	assert.Equal(t, "[]\n", empty.String())
}

func TestAccessCommands_RefuseWithoutAdmin(t *testing.T) {
	pool := pgtest.Open(t, "app_members")
	instance := fmt.Sprintf("access-%d", newMauriceTeamsLeagueID())
	api := newTeamOfferClient(newMemberAccessAPI(t, pool, instance), "wrong-token")
	ctx := context.Background()
	var out bytes.Buffer
	require.EqualError(t, printAccessList(ctx, &out, api, instance), "graphql error: access denied: admin privileges required")
	require.EqualError(t, recordAccess(ctx, &out, api, instance, []string{"a@example.com"}),
		"graphql error: access denied: admin privileges required")
	require.EqualError(t, setMemberActive(ctx, &out, api, instance, "a@example.com", true),
		"graphql error: access denied: admin privileges required")
	assert.Empty(t, out.String())
}

func TestGraphQLClient_MemberAccessMissingField(t *testing.T) {
	_, err := newStaticGraphQLServer(t, `{"data":{}}`).MauriceAccessList(context.Background(), "m")
	assert.EqualError(t, err, "parse mauriceAccessList: missing from the response")
	_, err = newStaticGraphQLServer(t, `{"data":{}}`).RecordMauriceAccess(context.Background(), "m", nil)
	assert.EqualError(t, err, "parse recordMauriceAccess: missing from the response")
	_, err = newStaticGraphQLServer(t, `{"data":{}}`).SetMauriceMemberActive(context.Background(), "m", "a@example.com", true)
	assert.EqualError(t, err, "parse setMauriceMemberActive: missing from the response")
}

// set-active through the real API: the member joins (and leaves) the
// access list, and an unknown member is refused.
func TestSetMemberActive_RoundTrip(t *testing.T) {
	pool := pgtest.Open(t, "app_members", "app_member_access_grants", "app_member_access_applies")
	instance := fmt.Sprintf("access-%d", newMauriceTeamsLeagueID())
	storeMembers(t, pool, instance, "eric@example.com: {name: Eric}\njean@example.com: {}\n")
	api := newTeamOfferClient(newMemberAccessAPI(t, pool, instance), teamOfferAdminToken)
	ctx := context.Background()

	var out bytes.Buffer
	require.NoError(t, setMemberActive(ctx, &out, api, instance, "Eric@Example.com", true))
	assert.Equal(t, fmt.Sprintf("Member Eric@Example.com of instance %q is active (was inactive).\n", instance), out.String())
	var list bytes.Buffer
	require.NoError(t, printAccessList(ctx, &list, api, instance))
	assert.Equal(t, `["eric@example.com"]`+"\n", list.String())

	out.Reset()
	require.NoError(t, setMemberActive(ctx, &out, api, instance, "eric@example.com", true))
	assert.Equal(t, fmt.Sprintf("Member eric@example.com of instance %q is active (was active).\n", instance), out.String())

	out.Reset()
	require.NoError(t, setMemberActive(ctx, &out, api, instance, "eric@example.com", false))
	assert.Equal(t, fmt.Sprintf("Member eric@example.com of instance %q is inactive (was active).\n", instance), out.String())
	list.Reset()
	require.NoError(t, printAccessList(ctx, &list, api, instance))
	assert.Equal(t, "[]\n", list.String())

	out.Reset()
	err := setMemberActive(ctx, &out, api, instance, "nobody@example.com", true)
	require.EqualError(t, err, fmt.Sprintf("graphql error: member not found: nobody@example.com on %s", instance))
	assert.Empty(t, out.String())
}
