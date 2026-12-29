package memberadmin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseAccessRecipes(t *testing.T) {
	t.Parallel()
	recipes, err := ParseAccessRecipes(" maurice-crapettes = just cloudflared , ,other=just other-recipe")
	require.NoError(t, err)
	assert.Equal(t, AccessRecipes{"maurice-crapettes": "just cloudflared", "other": "just other-recipe"}, recipes)
	recipe, gated := recipes.Recipe("maurice-crapettes")
	assert.True(t, gated)
	assert.Equal(t, "just cloudflared", recipe)
	_, gated = recipes.Recipe("maurice")
	assert.False(t, gated, "an unlisted instance is not gated")

	empty, err := ParseAccessRecipes("")
	require.NoError(t, err)
	assert.Empty(t, empty)

	for list, want := range map[string]string{
		"maurice-crapettes":  `"maurice-crapettes" is not instance=recipe`,
		"=just cloudflared":  `"=just cloudflared" is not instance=recipe`,
		"maurice-crapettes=": `"maurice-crapettes=" is not instance=recipe`,
		"a=just x,a=just y":  "instance a is listed twice",
	} {
		_, err := ParseAccessRecipes(list)
		assert.EqualError(t, err, want, list)
	}
}

func TestGrantsHas(t *testing.T) {
	t.Parallel()
	g := Grants{Emails: []string{"a@example.com", "c@example.com"}}
	assert.True(t, g.Has("a@example.com"))
	assert.True(t, g.Has("c@example.com"))
	assert.False(t, g.Has("b@example.com"))
	assert.False(t, Grants{}.Has("a@example.com"))
}

func TestBuildAccessReport(t *testing.T) {
	t.Parallel()
	applied := t0
	const recipe = "just cloudflared"
	tests := []struct {
		name    string
		recipe  string
		members []AccessMember
		grants  Grants
		want    AccessReport
	}{
		{
			name: "in sync", recipe: recipe,
			members: active("a@example.com", "b@example.com"),
			grants:  Grants{Emails: []string{"a@example.com", "b@example.com"}, AppliedAt: &applied},
			want: AccessReport{Recipe: recipe, Members: map[string]Access{
				"a@example.com": AccessGranted, "b@example.com": AccessGranted}},
		},
		{
			name: "member added", recipe: recipe,
			members: active("a@example.com", "new@example.com"),
			grants:  Grants{Emails: []string{"a@example.com"}, AppliedAt: &applied},
			want: AccessReport{Recipe: recipe,
				Members: map[string]Access{"a@example.com": AccessGranted, "new@example.com": AccessPendingGrant},
				Steps: []AccessStep{{Recipe: recipe, Reason: "1 active member(s) not admitted yet: new@example.com",
					Grant: []string{"new@example.com"}}}},
		},
		{
			name: "member deleted", recipe: recipe,
			members: active("a@example.com"),
			grants:  Grants{Emails: []string{"a@example.com", "gone@example.com"}, AppliedAt: &applied},
			want: AccessReport{Recipe: recipe,
				Members:            map[string]Access{"a@example.com": AccessGranted},
				PendingRevocations: []string{"gone@example.com"},
				Steps: []AccessStep{{Recipe: recipe, Reason: "1 removed or inactive member(s) still admitted: gone@example.com",
					Revoke: []string{"gone@example.com"}}}},
		},
		{
			name: "never applied", recipe: recipe,
			members: active("b@example.com", "a@example.com"),
			want: AccessReport{Recipe: recipe,
				Members: map[string]Access{"a@example.com": AccessPendingGrant, "b@example.com": AccessPendingGrant},
				Steps: []AccessStep{{Recipe: recipe,
					Reason: "Cloudflare Access was never applied from the members; 2 active member(s) not admitted yet: a@example.com, b@example.com",
					Grant:  []string{"a@example.com", "b@example.com"}}}},
		},
		{
			name: "inactive members", recipe: recipe,
			members: []AccessMember{
				{Email: "a@example.com", Active: true},
				{Email: "off@example.com"},
				{Email: "off-granted@example.com"},
			},
			grants: Grants{Emails: []string{"a@example.com", "off-granted@example.com"}, AppliedAt: &applied},
			want: AccessReport{Recipe: recipe,
				Members: map[string]Access{"a@example.com": AccessGranted,
					"off@example.com": AccessInactive, "off-granted@example.com": AccessInactive},
				PendingRevocations: []string{"off-granted@example.com"},
				Steps: []AccessStep{{Recipe: recipe,
					Reason: "1 removed or inactive member(s) still admitted: off-granted@example.com",
					Revoke: []string{"off-granted@example.com"}}}},
		},
		{
			name: "inactive members only, nothing applied", recipe: recipe,
			members: []AccessMember{{Email: "off@example.com"}},
			want: AccessReport{Recipe: recipe, Members: map[string]Access{"off@example.com": AccessInactive},
				Steps: nil},
		},
		{
			name: "no members, nothing applied", recipe: recipe,
			want: AccessReport{Recipe: recipe, Members: map[string]Access{}},
		},
		{
			name: "unlisted instance", recipe: "",
			members: active("new@example.com"),
			grants:  Grants{Emails: []string{"gone@example.com"}, AppliedAt: &applied},
			want:    AccessReport{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, BuildAccessReport(tt.recipe, tt.members, tt.grants))
		})
	}
}

func TestAccessReportLookups(t *testing.T) {
	t.Parallel()
	report := BuildAccessReport("just cloudflared",
		append(active("a@example.com", "b@example.com"), AccessMember{Email: "off@example.com"}),
		Grants{Emails: []string{"a@example.com"}})
	access, gated := report.Access("b@example.com")
	assert.True(t, gated)
	assert.Equal(t, AccessPendingGrant, access)
	assert.True(t, report.Pending("b@example.com"))
	assert.False(t, report.Pending("a@example.com"))
	assert.False(t, report.Pending("stranger@example.com"), "not a member")
	assert.False(t, report.Pending("off@example.com"), "inactive: not pending")
	_, gated = AccessReport{}.Access("a@example.com")
	assert.False(t, gated)
}

func TestNormalizeAccessEmails(t *testing.T) {
	t.Parallel()
	emails, err := normalizeAccessEmails([]string{" B@Example.com", "a@example.com", "b@example.com"})
	require.NoError(t, err)
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, emails, "lower-cased, sorted, each once")
	emails, err = normalizeAccessEmails(nil)
	require.NoError(t, err)
	assert.Empty(t, emails)
	_, err = normalizeAccessEmails([]string{"a@example.com", "Eric <e@example.com>"})
	require.ErrorIs(t, err, ErrInvalidEmail)
	assert.Contains(t, err.Error(), "emails[1]: ")
}

// active lists the emails as active members.
func active(emails ...string) []AccessMember {
	members := make([]AccessMember, 0, len(emails))
	for _, email := range emails {
		members = append(members, AccessMember{Email: email, Active: true})
	}
	return members
}
