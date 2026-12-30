package appuser

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGate answers from a fixed map of lower-case emails to active, or err.
type fakeGate struct {
	active map[string]bool
	err    error
	asked  []string
}

func (g *fakeGate) ActiveMember(_ context.Context, email string) (bool, error) {
	g.asked = append(g.asked, email)
	if g.err != nil {
		return false, g.err
	}
	return g.active[strings.ToLower(email)], nil
}

// memberRequest is a request carrying a valid token for testEmail.
func memberRequest(t *testing.T) (*CloudflareProvider, *http.Request) {
	t.Helper()
	p, key := testCloudflareProvider(t)
	req := httptest.NewRequest(http.MethodPost, "/graphql/query", nil)
	req.Header.Set(HeaderCfAccessJWT, signToken(t, key, kidA, validClaims()))
	return p, req
}

func TestRequireActiveMember_AdmitsAnActiveMember(t *testing.T) {
	p, req := memberRequest(t)
	gate := &fakeGate{active: map[string]bool{testEmail: true}}

	id, err := RequireActiveMember(p, gate).Authenticate(context.Background(), req.Header)
	require.NoError(t, err)
	assert.Equal(t, Identity{Provider: ProviderCloudflare, Subject: testSubject, Username: testEmail, Email: testEmail}, id)
	assert.Equal(t, []string{testEmail}, gate.asked, "the token's email is looked up")

	code, _, ran := gated(RequireActiveMember(p, gate), req)
	assert.Equal(t, http.StatusNoContent, code)
	assert.True(t, ran)
}

func TestRequireActiveMember_RefusesNoActiveMember(t *testing.T) {
	for name, active := range map[string]map[string]bool{
		"inactive member": {testEmail: false},
		"no member row":   {"someone-else@example.com": true},
	} {
		t.Run(name, func(t *testing.T) {
			p, req := memberRequest(t)
			provider := RequireActiveMember(p, &fakeGate{active: active})

			_, err := provider.Authenticate(context.Background(), req.Header)
			require.ErrorIs(t, err, ErrNotActiveMember)
		})
	}
}

func TestRequireIdentity_NoActiveMemberIs403(t *testing.T) {
	p, req := memberRequest(t)
	code, body, ran := gated(RequireActiveMember(p, &fakeGate{active: map[string]bool{testEmail: false}}), req)
	assert.Equal(t, http.StatusForbidden, code)
	assert.Equal(t, forbiddenBody+"\n", body)
	assert.False(t, ran, "no handler runs")
}

// A token that fails verification is refused before any member lookup.
func TestRequireActiveMember_InvalidTokenIsNotLookedUp(t *testing.T) {
	p, _ := testCloudflareProvider(t)
	gate := &fakeGate{active: map[string]bool{testEmail: true}}
	h := http.Header{}
	h.Set(HeaderCfAccessJWT, "not-a-token")

	_, err := RequireActiveMember(p, gate).Authenticate(context.Background(), h)
	require.ErrorIs(t, err, ErrInvalidToken)
	assert.Empty(t, gate.asked)
}

// A lookup that fails refuses the request as unavailable, never admits it.
func TestRequireActiveMember_LookupFailureIs503(t *testing.T) {
	p, req := memberRequest(t)
	lookupErr := errors.New("database down")
	provider := RequireActiveMember(p, &fakeGate{err: lookupErr})

	_, err := provider.Authenticate(context.Background(), req.Header)
	require.ErrorIs(t, err, lookupErr)
	code, _, ran := gated(provider, req)
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.False(t, ran)
}

// emaillessProvider authenticates every request as an identity with no email.
type emaillessProvider struct{ AuthentikProvider }

func (emaillessProvider) Authenticate(context.Context, http.Header) (Identity, error) {
	return Identity{Subject: "subject-without-email"}, nil
}

// An identity without an email is refused without asking the gate.
func TestRequireActiveMember_RefusesAnIdentityWithoutEmail(t *testing.T) {
	gate := &fakeGate{active: map[string]bool{"": true}}
	_, err := RequireActiveMember(emaillessProvider{}, gate).Authenticate(context.Background(), http.Header{})
	require.ErrorIs(t, err, ErrNotActiveMember)
	assert.Empty(t, gate.asked)
}
