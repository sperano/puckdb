package cmd

import (
	"context"
	"net/http"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/fixtures/cfaccessfixtures"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/graph"
)

// gateTestInstance is the instance of the member gate tests.
const gateTestInstance = "maurice-gate-test"

// A member instance serves a valid token only while its email is an active
// member of the instance, refusing it with 403 otherwise.
func TestMemberAPIServesOnlyActiveMembers(t *testing.T) {
	pool := pgtest.Open(t, "app_members")
	ctx := context.Background()
	store, err := appuser.NewPGStore(pool, gateTestInstance, appuser.SessionIdleTimeout)
	require.NoError(t, err)
	fixture := cfaccessfixtures.New(t)
	hasher, err := appuser.NewHasher([]byte("test-key"))
	require.NoError(t, err)
	router := setupAPIRouter(nil, &graph.Resolver{}, sessionsFor(gateMembers(fixture.Provider, store), memberStore{}, hasher), apiAuth{})
	token := fixture.Token(t)

	refused := serveMember(router, http.MethodGet, buildPath, token)
	assert.Equal(t, http.StatusForbidden, refused.Code, "no member row")
	assert.Equal(t, "access denied\n", refused.Body.String())

	_, err = pool.Exec(ctx, `INSERT INTO app_members (instance, email, active) VALUES ($1, $2, false)`, gateTestInstance, cfaccessfixtures.Email)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, serveMember(router, http.MethodGet, buildPath, token).Code, "inactive member")

	_, err = pool.Exec(ctx, `UPDATE app_members SET active = true WHERE instance = $1`, gateTestInstance)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, serveMember(router, http.MethodGet, buildPath, token).Code, "active member")

	assert.Equal(t, http.StatusUnauthorized, serveMember(router, http.MethodGet, buildPath, "").Code,
		"a missing token is still 401")
}

// The sessions the api builds for a member instance (buildAppSessions: the
// members wrapper around the gate, then the session wiring) refuse a valid
// token of an inactive member with 403 and serve it once the member is
// active.
func TestBuildAppSessionsGatesInactiveMembers(t *testing.T) {
	pool := pgtest.Open(t, "app_members")
	t.Cleanup(viper.Reset)
	viper.Reset()
	ctx := context.Background()
	fixture := cfaccessfixtures.New(t)
	_, err := pool.Exec(ctx, `INSERT INTO app_members (instance, email, active) VALUES ($1, $2, false)`, gateTestInstance, cfaccessfixtures.Email)
	require.NoError(t, err)
	sessions, err := buildAppSessions(ctx, pool, storedMembers, appLogin{instance: gateTestInstance, provider: fixture.Provider})
	require.NoError(t, err)
	router := setupAPIRouter(nil, &graph.Resolver{}, sessions, apiAuth{})
	token := fixture.Token(t)

	refused := serveMember(router, http.MethodGet, buildPath, token)
	assert.Equal(t, http.StatusForbidden, refused.Code, "inactive member")
	assert.Equal(t, "access denied\n", refused.Body.String())

	_, err = pool.Exec(ctx, `UPDATE app_members SET active = true WHERE instance = $1`, gateTestInstance)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, serveMember(router, http.MethodGet, buildPath, token).Code, "active member")
}

// The Authentik instance is not gated: an identity with no member row is
// served.
func TestGateMembersLeavesAuthentikUnchanged(t *testing.T) {
	pool := pgtest.Open(t, "app_members")
	store, err := appuser.NewPGStore(pool, gateTestInstance, appuser.SessionIdleTimeout)
	require.NoError(t, err)
	provider := gateMembers(appuser.AuthentikProvider{}, store)
	assert.Equal(t, appuser.Provider(appuser.AuthentikProvider{}), provider)

	h := http.Header{}
	h.Set(appuser.HeaderUID, "uid-1")
	id, err := provider.Authenticate(context.Background(), h)
	require.NoError(t, err)
	assert.Equal(t, "uid-1", id.Subject)
}
