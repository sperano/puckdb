package memberadmin

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testRecipe = "just cloudflared"

func gatedService(store *PGStore) Service {
	return Service{PGStore: store, Recipes: AccessRecipes{testInstance: testRecipe}}
}

func TestRecordAccess_ReplacesTheSet(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()
	at, err := store.RecordAccess(ctx, testInstance, []string{"B@Example.com", "a@example.com", "b@example.com"}, t0.Add(123*time.Nanosecond))
	require.NoError(t, err)
	assert.Equal(t, t0, at, "UTC, at the database's precision")
	_, err = store.RecordAccess(ctx, otherInstance, []string{"other@example.com"}, t0)
	require.NoError(t, err)

	grants, err := store.AccessGrants(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, Grants{Emails: []string{"a@example.com", "b@example.com"}, AppliedAt: &at}, grants)

	later := t0.Add(time.Hour)
	_, err = store.RecordAccess(ctx, testInstance, []string{"c@example.com"}, later)
	require.NoError(t, err)
	grants, err = store.AccessGrants(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, Grants{Emails: []string{"c@example.com"}, AppliedAt: &later}, grants, "the whole set replaced")

	_, err = store.RecordAccess(ctx, testInstance, nil, later.Add(time.Hour))
	require.NoError(t, err)
	grants, err = store.AccessGrants(ctx, testInstance)
	require.NoError(t, err)
	assert.Empty(t, grants.Emails, "an empty apply revokes every email")
	require.NotNil(t, grants.AppliedAt)
	assert.Equal(t, later.Add(time.Hour), *grants.AppliedAt, "and still has a time")

	other, err := store.AccessGrants(ctx, otherInstance)
	require.NoError(t, err)
	assert.Equal(t, []string{"other@example.com"}, other.Emails, "another instance's set stays")
}

func TestRecordAccess_Refusals(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()
	_, err := store.RecordAccess(ctx, testInstance, []string{"ok@example.com"}, t0)
	require.NoError(t, err)

	_, err = store.RecordAccess(ctx, testInstance, []string{"new@example.com", "not an email"}, t0.Add(time.Hour))
	require.ErrorIs(t, err, ErrInvalidEmail)
	_, err = store.RecordAccess(ctx, " ", nil, t0)
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = store.RecordAccess(ctx, testInstance, make([]string, MaxAccessEmails+1), t0)
	require.ErrorIs(t, err, ErrInvalidArgument)

	grants, err := store.AccessGrants(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, []string{"ok@example.com"}, grants.Emails, "a refused record changes nothing")
	assert.Equal(t, t0, *grants.AppliedAt)
}

func TestAccessGrants_NeverApplied(t *testing.T) {
	store, _ := openStore(t)
	grants, err := store.AccessGrants(context.Background(), testInstance)
	require.NoError(t, err)
	assert.Equal(t, Grants{Emails: []string{}}, grants)
}

func TestAccessList(t *testing.T) {
	store, seed := openStore(t)
	ctx := context.Background()
	seed.member(testInstance, appuser.MemberEntry{Email: "Zoe@Example.com", Member: appuser.Member{Active: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "eric@example.com", Member: appuser.Member{Active: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "off@example.com"})
	seed.member(otherInstance, appuser.MemberEntry{Email: "other@example.com", Member: appuser.Member{Active: true}})
	emails, err := store.AccessList(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, []string{"eric@example.com", "zoe@example.com"}, emails,
		"active members only, lower-cased, sorted, this instance only")
	emails, err = store.AccessList(ctx, "empty-instance")
	require.NoError(t, err)
	assert.Empty(t, emails)
	_, err = store.AccessList(ctx, "")
	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestServiceRoster_Access(t *testing.T) {
	store, seed := openStore(t)
	ctx := context.Background()
	service := gatedService(store)
	seed.member(testInstance, appuser.MemberEntry{Email: "eric@example.com", Member: appuser.Member{Active: true}})
	seed.member(testInstance, appuser.MemberEntry{Email: "jean@example.com", Member: appuser.Member{Active: true}})
	emails, err := store.AccessList(ctx, testInstance)
	require.NoError(t, err)
	_, err = store.RecordAccess(ctx, testInstance, emails, t0)
	require.NoError(t, err)

	roster, err := service.Roster(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, AccessReport{Recipe: testRecipe, Members: map[string]Access{
		"eric@example.com": AccessGranted, "jean@example.com": AccessGranted}}, roster.Access, "in sync")
	assert.Equal(t, t0, *roster.Grants.AppliedAt)

	seed.member(testInstance, appuser.MemberEntry{Email: "New@Example.com", Member: appuser.Member{Active: true}})
	require.NoError(t, store.Delete(ctx, testInstance, "JEAN@example.com"))
	roster, err = service.Roster(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, AccessReport{
		Recipe:             testRecipe,
		Members:            map[string]Access{"eric@example.com": AccessGranted, "new@example.com": AccessPendingGrant},
		PendingRevocations: []string{"jean@example.com"},
		Steps: []AccessStep{{Recipe: testRecipe,
			Reason: "1 active member(s) not admitted yet: new@example.com; 1 removed or inactive member(s) still admitted: jean@example.com",
			Grant:  []string{"new@example.com"}, Revoke: []string{"jean@example.com"}}},
	}, roster.Access, "added member pending, deleted member's grant pending revocation")

	_, err = store.SetActive(ctx, testInstance, "eric@example.com", false)
	require.NoError(t, err)
	roster, err = service.Roster(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, AccessInactive, roster.Access.Members["eric@example.com"])
	assert.Equal(t, []string{"eric@example.com", "jean@example.com"}, roster.Access.PendingRevocations,
		"a granted member made inactive is to be revoked")

	ungated, err := Service{PGStore: store}.Roster(ctx, testInstance)
	require.NoError(t, err)
	assert.Equal(t, AccessReport{}, ungated.Access, "an unlisted instance reports nothing")
	assert.Equal(t, []string{"eric@example.com", "jean@example.com"}, ungated.Grants.Emails, "the applied set is still read")
}
