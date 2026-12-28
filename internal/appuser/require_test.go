package appuser

import (
	"bytes"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// probePath is the open path of the RequireIdentity tests.
const probePath = "/ping"

// outageRequests is how many requests the key set outage test sends.
const outageRequests = 2

// gated runs req through RequireIdentity(p, probePath) and reports the status
// and whether the handler ran.
func gated(p Provider, req *http.Request) (int, string, bool) {
	ran := false
	handler := RequireIdentity(p, probePath)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String(), ran
}

func TestRequireIdentity_RefusesWithoutAValidToken(t *testing.T) {
	p, key := testCloudflareProvider(t)
	_, stray := signingKeys(t)
	expired := validClaims()
	expired["exp"] = testNow.Add(-testTokenLifetime).Unix()
	otherAudience := validClaims()
	otherAudience["aud"] = []string{"another-application"}
	otherIssuer := validClaims()
	otherIssuer["iss"] = "https://other.cloudflareaccess.com"
	for name, token := range map[string]string{
		"no token":       "",
		"not a JWT":      "not-a-token",
		"expired":        signToken(t, key, kidA, expired),
		"other audience": signToken(t, key, kidA, otherAudience),
		"other issuer":   signToken(t, key, kidA, otherIssuer),
		"unserved key":   signToken(t, stray, kidA, validClaims()),
		"unknown key id": signToken(t, key, kidB, validClaims()),
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/graphql/query", nil)
			if token != "" {
				req.Header.Set(HeaderCfAccessJWT, token)
			}
			code, body, ran := gated(p, req)
			assert.Equal(t, http.StatusUnauthorized, code)
			assert.Equal(t, unauthenticatedBody+"\n", body, "the reason stays in the log")
			assert.False(t, ran, "no handler runs")
		})
	}
}

func TestRequireIdentity_RefusesBothProvidersHeaders(t *testing.T) {
	p, key := testCloudflareProvider(t)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderCfAccessJWT, signToken(t, key, kidA, validClaims()))
	req.Header.Set(HeaderUID, "forged")
	code, _, ran := gated(p, req)
	assert.Equal(t, http.StatusUnauthorized, code)
	assert.False(t, ran)
}

func TestRequireIdentity_OpenPathNeedsNoToken(t *testing.T) {
	p, _ := testCloudflareProvider(t)
	code, _, ran := gated(p, httptest.NewRequest(http.MethodGet, probePath, nil))
	assert.Equal(t, http.StatusNoContent, code)
	assert.True(t, ran)

	code, _, ran = gated(p, httptest.NewRequest(http.MethodGet, probePath+"/x", nil))
	assert.Equal(t, http.StatusUnauthorized, code, "open paths match exactly")
	assert.False(t, ran)
}

func TestRequireIdentity_UnavailableKeysAre503(t *testing.T) {
	a, _ := signingKeys(t)
	srv := newJWKSServer(t, nil)
	srv.set(nil, http.StatusBadGateway)
	p := &CloudflareProvider{verifier: testVerifier(srv, newClock())}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderCfAccessJWT, signToken(t, a, kidA, validClaims()))
	var logs bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logs).Level(zerolog.DebugLevel)
	t.Cleanup(func() { log.Logger = previous })

	for range outageRequests {
		code, _, ran := gated(p, req)
		assert.Equal(t, http.StatusServiceUnavailable, code, "an outage is not the caller's missing login")
		assert.False(t, ran)
	}
	assert.Equal(t, int32(1), srv.fetches.Load(), "the second request reuses the failed fetch")
	assert.Equal(t, 1, strings.Count(logs.String(), `"level":"warn"`), "one warning per failed fetch, not per request")
	assert.Equal(t, outageRequests, strings.Count(logs.String(), `"level":"debug"`), "each refusal at debug")
}

// The identity the gate verified is the one Middleware resolves, without
// verifying the token again.
func TestRequireIdentity_MiddlewareReusesTheIdentity(t *testing.T) {
	a, _ := signingKeys(t)
	srv := newJWKSServer(t, map[string]*rsa.PublicKey{kidA: &a.PublicKey})
	p := &CloudflareProvider{verifier: testVerifier(srv, newClock())}
	store := &fakeStore{res: Resolution{User: User{ID: "u1", SessionID: "s1"}}}
	hasher, err := NewHasher([]byte("test-key"))
	require.NoError(t, err)
	var user User
	var userErr error
	handler := RequireIdentity(p)(Middleware(p, store, hasher)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, userErr = Current(r.Context())
	})))
	req := httptest.NewRequest(http.MethodPost, "/graphql/query", nil)
	req.Header.Set(HeaderCfAccessJWT, signToken(t, a, kidA, validClaims()))
	handler.ServeHTTP(httptest.NewRecorder(), req)

	require.NoError(t, userErr)
	assert.Equal(t, "u1", user.ID)
	require.Len(t, store.requests, 1)
	assert.Equal(t, Identity{Provider: ProviderCloudflare, Subject: testSubject, Username: testEmail, Email: testEmail}, store.requests[0].Identity)
	assert.Equal(t, int32(1), srv.fetches.Load(), "one key fetch")
}
