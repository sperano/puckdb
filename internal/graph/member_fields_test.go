package graph

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/graph/generated"
)

// countingStore counts user resolutions: a Maurice field that ran resolved
// the caller.
type countingStore struct{ resolves atomic.Int32 }

func (s *countingStore) Resolve(context.Context, appuser.SessionRequest) (appuser.Resolution, error) {
	s.resolves.Add(1)
	return appuser.Resolution{User: appuser.User{ID: "user-1", SessionID: "session-1"}}, nil
}

// memberServer serves the real schema behind MemberRootFields, resolving an
// Authentik caller through store.
func memberServer(t *testing.T, store appuser.Store) *httptest.Server {
	t.Helper()
	return memberServerWith(t, store, &Resolver{})
}

// memberServerWith is memberServer over resolver.
func memberServerWith(t *testing.T, store appuser.Store, resolver *Resolver) *httptest.Server {
	t.Helper()
	schema := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: resolver}))
	schema.AddTransport(transport.POST{})
	schema.Use(NewRootFieldAllowlist(MemberRootFields))
	hasher, err := appuser.NewHasher([]byte("test-key"))
	require.NoError(t, err)
	server := httptest.NewServer(appuser.Middleware(appuser.AuthentikProvider{}, store, hasher)(schema))
	t.Cleanup(server.Close)
	return server
}

var memberCaller = http.Header{appuser.HeaderUID: {"member-1"}, appuser.HeaderUsername: {"member"}}

func TestRootFieldAllowlist_RefusesUnlistedFields(t *testing.T) {
	store := &countingStore{}
	server := memberServer(t, store)
	for name, query := range map[string]string{
		"query field":          `{ buildNumber }`,
		"aliased":              `{ me: buildNumber }`,
		"named fragment":       `query { ...F } fragment F on Query { buildNumber }`,
		"inline fragment":      `{ ... on Query { buildNumber } }`,
		"introspection":        `{ __schema { queryType { name } } }`,
		"type introspection":   `{ __type(name: "Query") { name } }`,
		"admin mutation":       `mutation { flushRedisDB }`,
		"workflow mutation":    `mutation { importSeasons }`,
		"reporting":            `{ mauriceReportingInstances { nextCursor } }`,
		"listed with unlisted": `{ mauriceMe { firstName } buildNumber }`,
	} {
		t.Run(name, func(t *testing.T) {
			resp := postGraphQL(t, server, memberCaller, query, nil)
			require.Len(t, resp.Errors, 1, string(resp.Data))
			assert.Equal(t, ErrorCodeFieldNotServed, resp.Errors[0].Extensions["code"])
			assert.Contains(t, []string{"", "null"}, string(resp.Data), "nothing ran")
		})
	}
	assert.Zero(t, store.resolves.Load(), "a refused operation runs none of its fields, listed ones included")
}

func TestRootFieldAllowlist_ServesListedFields(t *testing.T) {
	store := &countingStore{}
	server := memberServer(t, store)

	resp := postGraphQL(t, server, memberCaller, `{ __typename mauriceMe { firstName } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"__typename":"Query","mauriceMe":{"firstName":"member"}}`, string(resp.Data))
	assert.Equal(t, int32(1), store.resolves.Load())

	resp = postGraphQL(t, server, memberCaller, `{ buildNumber @skip(if: true) mauriceMe { firstName } }`, nil)
	assert.Empty(t, resp.Errors, "a skipped field is not selected")
}

// A listed mutation is looked up under the mutation operation and runs.
func TestRootFieldAllowlist_ServesListedMutations(t *testing.T) {
	store := &countingStore{}
	picker := &fakeTeamPicker{}
	server := memberServerWith(t, store, &Resolver{MauriceTeams: picker})

	resp := postGraphQL(t, server, memberCaller, `mutation { mauriceDismissTeamOffer }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceDismissTeamOffer":true}`, string(resp.Data))
	assert.Equal(t, int32(1), store.resolves.Load())
	assert.Equal(t, []string{"user-1"}, picker.users, "the picker ran for the caller")
}

// A member instance serves the member's own time zone mutation.
func TestRootFieldAllowlist_ServesOwnTimezone(t *testing.T) {
	store := &countingStore{}
	zones := &fakeTimezones{}
	server := memberServerWith(t, store, &Resolver{MauriceTimezones: zones})

	resp := postGraphQL(t, server, memberCaller, `mutation { mauriceSetTimezone(timezone: "America/New_York") { timezone } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceSetTimezone":{"timezone":"America/New_York"}}`, string(resp.Data))
	assert.Equal(t, []string{"user-1"}, zones.users, "set for the caller")
}

func TestRootFieldAllowlist_Validate(t *testing.T) {
	schema := generated.NewExecutableSchema(generated.Config{Resolvers: &Resolver{}})
	require.NoError(t, NewRootFieldAllowlist(MemberRootFields).Validate(schema))

	err := NewRootFieldAllowlist(map[ast.Operation][]string{ast.Query: {"noSuchField"}}).Validate(schema)
	require.EqualError(t, err, `root field allowlist: Query has no field "noSuchField"`)

	err = NewRootFieldAllowlist(map[ast.Operation][]string{ast.Subscription: {"anything"}}).Validate(schema)
	require.EqualError(t, err, "root field allowlist: the schema has no subscription type")
}
