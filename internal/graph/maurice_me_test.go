package graph

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/graph/generated"
)

// mauriceMe answers the request user's greeting name, and needs a user.
func TestMauriceMe(t *testing.T) {
	schema := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: &Resolver{}}))
	schema.AddTransport(transport.POST{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if name := req.Header.Get("X-Test-First-Name"); name != "" {
			req = req.WithContext(appuser.WithUser(req.Context(), appuser.User{ID: "user-1", FirstName: name}))
		}
		schema.ServeHTTP(w, req)
	}))
	t.Cleanup(server.Close)
	const query = `{ mauriceMe { firstName } }`

	resp := postGraphQL(t, server, http.Header{"X-Test-First-Name": {"Éric"}}, query, nil)
	require.Empty(t, resp.Errors)
	var data struct {
		MauriceMe struct {
			FirstName string `json:"firstName"`
		} `json:"mauriceMe"`
	}
	require.NoError(t, json.Unmarshal(resp.Data, &data))
	assert.Equal(t, "Éric", data.MauriceMe.FirstName)

	resp = postGraphQL(t, server, nil, query, nil)
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, appuser.ErrUnauthenticated.Error(), resp.Errors[0].Message)
}

// mauriceMe answers the caller's stored zone, null without one, and keeps
// the greeting name with a null zone when the lookup fails.
func TestMauriceMe_Timezone(t *testing.T) {
	cases := map[string]struct {
		zones *fakeTimezones
		want  string
	}{
		"stored zone":  {&fakeTimezones{zone: "Europe/Paris"}, `{"mauriceMe": {"firstName": "Jean", "timezone": "Europe/Paris"}}`},
		"no zone":      {&fakeTimezones{}, `{"mauriceMe": {"firstName": "Jean", "timezone": null}}`},
		"lookup fails": {&fakeTimezones{err: errors.New("database down")}, `{"mauriceMe": {"firstName": "Jean", "timezone": null}}`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			schema := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: &Resolver{MauriceTimezones: c.zones}}))
			schema.AddTransport(transport.POST{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				req = req.WithContext(appuser.WithUser(req.Context(), appuser.User{ID: "user-1", FirstName: "Jean"}))
				schema.ServeHTTP(w, req)
			}))
			t.Cleanup(server.Close)

			resp := postGraphQL(t, server, nil, `{ mauriceMe { firstName timezone } }`, nil)
			require.Empty(t, resp.Errors)
			assert.JSONEq(t, c.want, string(resp.Data))
			assert.Equal(t, []string{"user-1"}, c.zones.users)
		})
	}
}
