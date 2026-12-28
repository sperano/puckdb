// Package cfaccessfixtures serves a Cloudflare Access signing key set and
// signs tokens with it, so tests outside internal/appuser exercise the real
// CloudflareProvider (signature, issuer, audience, expiry). Test-only import.
package cfaccessfixtures

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/appuser"
)

const (
	// TeamDomain and Audience identify the fixture's Access application.
	TeamDomain = "crapettes.cloudflareaccess.com"
	Audience   = "aud-tag-of-maurice-crapettes"
	// Subject and Email are the identity of Token's claims.
	Subject = "7335d417-61da-459d-899c-0a01c76a2f94"
	Email   = "member@example.com"
	// issuer is the iss Cloudflare writes for TeamDomain.
	issuer = "https://" + TeamDomain
	// keyID names the served key.
	keyID = "fixture-key"
	// keyBits is the size of the generated keys (the provider's minimum).
	keyBits = 2048
	// TokenLifetime is how far from now Token's tokens expire, and how long
	// ago Expired's did: far beyond the provider's clock skew tolerance.
	TokenLifetime = time.Hour
)

var keys struct {
	once          sync.Once
	served, stray *rsa.PrivateKey
	err           error
}

// signingKeys returns the served key and a key the set does not serve,
// generated once per test binary (generation is slow).
func signingKeys(t testing.TB) (served, stray *rsa.PrivateKey) {
	t.Helper()
	keys.once.Do(func() {
		if keys.served, keys.err = rsa.GenerateKey(rand.Reader, keyBits); keys.err != nil {
			return
		}
		keys.stray, keys.err = rsa.GenerateKey(rand.Reader, keyBits)
	})
	require.NoError(t, keys.err)
	return keys.served, keys.stray
}

// Fixture is a provider for the fixture application and its key set.
type Fixture struct {
	Provider *appuser.CloudflareProvider
	served   *rsa.PrivateKey
	stray    *rsa.PrivateKey
}

// New serves the key set for the test's duration and returns a provider
// verifying against it.
func New(t testing.TB) *Fixture {
	t.Helper()
	served, stray := signingKeys(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": keyID, "kty": "RSA", "alg": "RS256", "use": "sig",
			"n": b64(served.N.Bytes()), "e": b64(big.NewInt(int64(served.E)).Bytes()),
		}}})
	}))
	t.Cleanup(srv.Close)
	provider, err := appuser.NewCloudflareProviderWithCerts(
		appuser.CloudflareAccessConfig{TeamDomain: TeamDomain, Audience: Audience}, srv.URL, srv.Client())
	require.NoError(t, err)
	return &Fixture{Provider: provider, served: served, stray: stray}
}

// Claims are the claims of a valid token for the application, expiring
// TokenLifetime from now.
func Claims() map[string]any {
	now := time.Now()
	return map[string]any{
		"iss": issuer, "aud": []string{Audience}, "sub": Subject, "email": Email,
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(TokenLifetime).Unix(),
		"type": "app",
	}
}

// Token returns a valid token for the application.
func (f *Fixture) Token(t testing.TB) string { return f.Sign(t, Claims()) }

// Expired returns a token that expired TokenLifetime ago.
func (f *Fixture) Expired(t testing.TB) string {
	claims := Claims()
	claims["exp"] = time.Now().Add(-TokenLifetime).Unix()
	claims["nbf"] = time.Now().Add(-2 * TokenLifetime).Unix()
	return f.Sign(t, claims)
}

// OtherAudience returns a token of another Access application.
func (f *Fixture) OtherAudience(t testing.TB) string {
	claims := Claims()
	claims["aud"] = []string{"aud-tag-of-another-application"}
	return f.Sign(t, claims)
}

// StrayKey returns a token with valid claims signed by a key the set does
// not serve, under the served key's id.
func (f *Fixture) StrayKey(t testing.TB) string { return sign(t, f.stray, Claims()) }

// Sign returns an RS256 token over claims signed by the served key.
func (f *Fixture) Sign(t testing.TB, claims map[string]any) string { return sign(t, f.served, claims) }

func sign(t testing.TB, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	header, err := json.Marshal(map[string]any{"alg": "RS256", "kid": keyID, "typ": "JWT"})
	require.NoError(t, err)
	payload, err := json.Marshal(claims)
	require.NoError(t, err)
	input := b64(header) + "." + b64(payload)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	require.NoError(t, err)
	return input + "." + b64(sig)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
