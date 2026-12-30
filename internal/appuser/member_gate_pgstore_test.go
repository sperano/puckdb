package appuser

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPGStore_ActiveMember(t *testing.T) {
	store, other, pool := openMemberStores(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `INSERT INTO app_members (instance, email, active) VALUES
		($1, 'eric@example.com', true), ($1, 'jean@example.com', false), ($2, 'zoe@example.com', true)`,
		testInstance, otherInstance)
	require.NoError(t, err)

	for email, want := range map[string]bool{
		"eric@example.com":   true,
		" Eric@Example.COM ": false, // compared lower-cased, not trimmed: the verifier trims
		"ERIC@example.com":   true,
		"jean@example.com":   false,
		"zoe@example.com":    false, // another instance's member
		"nobody@example.com": false,
	} {
		got, err := store.ActiveMember(ctx, email)
		require.NoError(t, err, email)
		assert.Equal(t, want, got, email)
	}
	got, err := other.ActiveMember(ctx, "zoe@example.com")
	require.NoError(t, err)
	assert.True(t, got)
}

// Deactivating a member refuses their very next request: nothing caches the
// lookup.
func TestRequireActiveMember_DeactivatedBetweenTwoRequests(t *testing.T) {
	store, _, pool := openMemberStores(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `INSERT INTO app_members (instance, email, active) VALUES ($1, $2, true)`, testInstance, testEmail)
	require.NoError(t, err)
	p, req := memberRequest(t)
	provider := RequireActiveMember(p, store)

	code, _, ran := gated(provider, req)
	assert.Equal(t, http.StatusNoContent, code, "active: admitted")
	assert.True(t, ran)

	_, err = pool.Exec(ctx, `UPDATE app_members SET active = false WHERE instance = $1 AND email = $2`, testInstance, testEmail)
	require.NoError(t, err)
	code, body, ran := gated(provider, req)
	assert.Equal(t, http.StatusForbidden, code, "deactivated: refused on the next request")
	assert.Equal(t, forbiddenBody+"\n", body)
	assert.False(t, ran)

	_, err = pool.Exec(ctx, `DELETE FROM app_members WHERE instance = $1`, testInstance)
	require.NoError(t, err)
	_, err = provider.Authenticate(ctx, req.Header)
	require.ErrorIs(t, err, ErrNotActiveMember, "deleted: no member row")
}
