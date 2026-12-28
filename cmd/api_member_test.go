package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/fixtures/cfaccessfixtures"
	"github.com/sperano/puckdb/internal/graph"
)

// memberStore resolves every identity to one user, as PGStore would.
type memberStore struct{}

func (memberStore) Resolve(_ context.Context, req appuser.SessionRequest) (appuser.Resolution, error) {
	return appuser.Resolution{User: appuser.User{ID: "user-" + req.Identity.Subject, SessionID: "session-1"}}, nil
}

// newMemberRouter is the API router of a cloudflare (member) instance
// verifying the fixture's tokens.
func newMemberRouter(t *testing.T) (http.Handler, *cfaccessfixtures.Fixture) {
	t.Helper()
	fixture := cfaccessfixtures.New(t)
	hasher, err := appuser.NewHasher([]byte("test-key"))
	require.NoError(t, err)
	sessions := sessionsFor(fixture.Provider, memberStore{}, hasher)
	return setupAPIRouter(nil, &graph.Resolver{}, sessions, apiAuth{}), fixture
}

// memberPaths are the API's routes, the owner-only ones included, and a path
// no route serves.
var memberPaths = []struct{ method, path string }{
	{http.MethodGet, "/"},
	{http.MethodGet, buildPath},
	{http.MethodGet, metricsPath},
	{http.MethodGet, graphQLPath},
	{http.MethodGet, graphQLPath + "/"},
	{http.MethodGet, graphQLPath + "/query?query=%7BbuildNumber%7D"},
	{http.MethodPost, graphQLPath + "/query"},
	{http.MethodGet, "/yahoo/login"},
	{http.MethodGet, "/yahoo/authenticated"},
	{http.MethodGet, "/yahoo/landed"},
	{http.MethodGet, draftBoardPath + "/"},
	{http.MethodGet, replayPath + "/"},
	{http.MethodGet, documentaryPath + "/"},
	{http.MethodGet, documentaryPath + "/api/leagues"},
	{http.MethodGet, documentaryPath + "/api/story"},
	{http.MethodGet, pingPath + "/extra"},
	{http.MethodGet, "/no-such-path"},
}

func serveMember(router http.Handler, method, path, token string) *httptest.ResponseRecorder {
	var body *strings.Reader
	if method == http.MethodPost {
		body = strings.NewReader(`{"query":"{ buildNumber }"}`)
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(appuser.HeaderCfAccessJWT, token)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

// Every path of a member instance but the probes' answers 401 without a
// valid Cloudflare Access token, before any handler.
func TestMemberAPIRefusesEveryPathWithoutAValidToken(t *testing.T) {
	router, fixture := newMemberRouter(t)
	tokens := map[string]string{
		"no token":         "",
		"malformed token":  "not-a-jwt",
		"expired token":    fixture.Expired(t),
		"another audience": fixture.OtherAudience(t),
		"unserved key":     fixture.StrayKey(t),
	}
	for name, token := range tokens {
		for _, route := range memberPaths {
			t.Run(name+" "+route.method+" "+route.path, func(t *testing.T) {
				recorder := serveMember(router, route.method, route.path, token)
				assert.Equal(t, http.StatusUnauthorized, recorder.Code)
				assert.Equal(t, "authentication required\n", recorder.Body.String())
			})
		}
	}
}

// The probes' path needs no token.
func TestMemberAPIAnswersProbesWithoutAToken(t *testing.T) {
	router, _ := newMemberRouter(t)
	recorder := serveMember(router, http.MethodGet, pingPath, "")
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "pong", recorder.Body.String())
}

// With a valid token, a member instance still serves none of the owner's
// routes, while the owner's instance does.
func TestMemberAPIServesNoOwnerRoutes(t *testing.T) {
	router, fixture := newMemberRouter(t)
	owner := newTestAPIRouter()
	for _, path := range []string{metricsPath, graphQLPath + "/", "/yahoo/landed"} {
		recorder := serveMember(router, http.MethodGet, path, fixture.Token(t))
		assert.Equal(t, http.StatusNotFound, recorder.Code, path)

		recorder = serveMember(owner, http.MethodGet, path, "")
		assert.Equal(t, http.StatusOK, recorder.Code, "control: the owner's instance serves %s", path)
	}
	recorder := serveMember(router, http.MethodGet, buildPath, fixture.Token(t))
	assert.Equal(t, http.StatusOK, recorder.Code, "a valid token reaches the routes it serves")
}

type memberGraphQLResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string         `json:"message"`
		Extensions map[string]any `json:"extensions"`
	} `json:"errors"`
}

func postMemberGraphQL(t *testing.T, router http.Handler, token, query string) memberGraphQLResponse {
	t.Helper()
	body, err := json.Marshal(map[string]string{"query": query})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, graphQLPath+"/query", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(appuser.HeaderCfAccessJWT, token)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	var resp memberGraphQLResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp), recorder.Body.String())
	return resp
}

// A member's GraphQL request reaches only the Maurice fields, as the user of
// the verified token, and introspection is off.
func TestMemberAPIServesOnlyMemberFields(t *testing.T) {
	router, fixture := newMemberRouter(t)
	token := fixture.Token(t)

	resp := postMemberGraphQL(t, router, token, `{ mauriceMe { firstName } }`)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceMe":{"firstName":"`+cfaccessfixtures.Email+`"}}`, string(resp.Data))

	for _, query := range []string{
		`{ __schema { queryType { name } } }`,
		`{ buildNumber }`,
		`mutation { importSeasons }`,
		`mutation { dropDatabase }`,
		`{ mauriceReportingInstances { nextCursor } }`,
	} {
		resp := postMemberGraphQL(t, router, token, query)
		require.Len(t, resp.Errors, 1, query)
		assert.Equal(t, graph.ErrorCodeFieldNotServed, resp.Errors[0].Extensions["code"], query)
	}
}

// The cloudflare provider makes a member instance; authentik does not.
func TestNewAppSessionsMemberInstance(t *testing.T) {
	for provider, member := range map[string]bool{appuser.ProviderAuthentik: false, appuser.ProviderCloudflare: true} {
		t.Run(provider, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.Set(config.FlagInstance, "maurice-crapettes")
			viper.Set(config.FlagAuthProvider, provider)
			if provider == appuser.ProviderCloudflare {
				viper.Set(config.FlagCloudflareAccessTeamDomain, cfaccessfixtures.TeamDomain)
				viper.Set(config.FlagCloudflareAccessAUD, cfaccessfixtures.Audience)
			}
			sessions, err := newAppSessions(context.Background(), nil, noMembers)
			require.NoError(t, err)
			assert.Equal(t, member, sessions.member)
			assert.Equal(t, member, sessions.require != nil)
		})
	}
}
