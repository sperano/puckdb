package graph

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/graph/generated"
	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

// accessFieldOps is one operation per Cloudflare Access field, which carry
// @admin only.
var accessFieldOps = map[string]string{
	"mauriceAccessList":      `{ mauriceAccessList(instance: "m") }`,
	"recordMauriceAccess":    `mutation { recordMauriceAccess(instance: "m", emails: ["a@example.com"]) }`,
	"setMauriceMemberActive": `mutation { setMauriceMemberActive(instance: "m", email: "a@example.com", active: true) }`,
}

func tokenHeaders() http.Header { return http.Header{"X-Admin-Token": {testAdminToken}} }

// The access fields carry @admin and not @mauriceMembersAdmin, so the
// recipe calls them with the admin token, and no member instance serves
// them.
func TestAccessFieldsCarryOnlyAdmin(t *testing.T) {
	t.Parallel()
	schema := generated.NewExecutableSchema(generated.Config{}).Schema()
	for _, op := range []ast.Operation{ast.Query, ast.Mutation} {
		root := schema.Query
		if op == ast.Mutation {
			root = schema.Mutation
		}
		for name := range accessFieldOps {
			field := root.Fields.ForName(name)
			if field == nil {
				continue
			}
			assert.NotNil(t, field.Directives.ForName("admin"), "%s lacks @admin", name)
			assert.Nil(t, field.Directives.ForName("mauriceMembersAdmin"), "%s must not need the members admin", name)
			assert.NotContains(t, MemberRootFields[op], name, "a member instance must not serve %s", name)
		}
	}
	var found []string
	for name := range accessFieldOps {
		if schema.Query.Fields.ForName(name) != nil || schema.Mutation.Fields.ForName(name) != nil {
			found = append(found, name)
		}
	}
	assert.ElementsMatch(t, slices.Collect(maps.Keys(accessFieldOps)), found)
}

func TestAccessFieldsAuthorization(t *testing.T) {
	t.Parallel()
	disabled := enabledMembersAdmin
	disabled.Enabled = false
	tests := []struct {
		name    string
		headers http.Header
		wantErr string
	}{
		{"admin token, members admin off", tokenHeaders(), ""},
		{"Authentik admin, members admin off", adminHeaders(), ""},
		{"unauthenticated", nil, errAdminAccessDenied.Error()},
		{"not an admin", http.Header{"X-Authentik-Uid": {"bob-uid"}, "X-Authentik-Groups": {"users"}}, errAdminAccessDenied.Error()},
		{"wrong token", http.Header{"X-Admin-Token": {"nope"}}, errAdminAccessDenied.Error()},
	}
	for _, tt := range tests {
		for field, op := range accessFieldOps {
			t.Run(tt.name+"/"+field, func(t *testing.T) {
				t.Parallel()
				admin := &fakeMembersAdmin{access: []string{}, recordedAt: membersT0}
				if tt.wantErr != "" {
					admin.t = t
				}
				resp := postGraphQL(t, newMembersServer(t, disabled, admin), tt.headers, op, nil)
				if tt.wantErr == "" {
					require.Empty(t, resp.Errors)
					assert.Len(t, admin.calls, 1)
					return
				}
				require.Len(t, resp.Errors, 1)
				assert.Equal(t, tt.wantErr, resp.Errors[0].Message)
			})
		}
	}
}

func TestAccessFieldsErrorCodes(t *testing.T) {
	t.Parallel()
	errs := map[error]string{
		memberadmin.ErrInvalidArgument: ErrorCodeInvalidArgument,
		memberadmin.ErrInvalidEmail:    ErrorCodeInvalidEmail,
	}
	for sentinel, code := range errs {
		for field, op := range accessFieldOps {
			t.Run(code+"/"+field, func(t *testing.T) {
				t.Parallel()
				err := fmt.Errorf("%w: detail", sentinel)
				resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, &fakeMembersAdmin{err: err}), tokenHeaders(), op, nil)
				require.Len(t, resp.Errors, 1)
				assert.Equal(t, err.Error(), resp.Errors[0].Message)
				assert.Equal(t, code, resp.Errors[0].Extensions["code"])
			})
		}
	}
	server := newMembersServer(t, enabledMembersAdmin, nil)
	for field, op := range accessFieldOps {
		resp := postGraphQL(t, server, tokenHeaders(), op, nil)
		require.Len(t, resp.Errors, 1, field)
		assert.Equal(t, errMembersAdminNotConfigured.Error(), resp.Errors[0].Message, field)
	}
}

func TestMauriceAccessList(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{access: []string{"a@example.com", "b@example.com"}}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	resp := postGraphQL(t, server, tokenHeaders(), `{ mauriceAccessList(instance: "maurice-crapettes") }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceAccessList": ["a@example.com", "b@example.com"]}`, string(resp.Data))
	assert.Equal(t, []string{"AccessList maurice-crapettes"}, admin.calls)

	admin.access = nil
	resp = postGraphQL(t, server, tokenHeaders(), `{ mauriceAccessList(instance: "m") }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceAccessList": []}`, string(resp.Data), "no members: an empty list, never null")
}

func TestRecordMauriceAccess(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{recordedAt: membersT0}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	before := time.Now()
	resp := postGraphQL(t, server, tokenHeaders(),
		`mutation { recordMauriceAccess(instance: "maurice-crapettes", emails: ["A@example.com", "b@example.com"]) }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"recordMauriceAccess": "2026-12-20T18:00:00Z"}`, string(resp.Data))
	assert.Equal(t, []string{"A@example.com", "b@example.com"}, admin.emails, "passed as given; the store normalizes")
	assert.False(t, admin.at.Before(before), "recorded at the request's time")
	assert.Equal(t, []string{"RecordAccess maurice-crapettes"}, admin.calls)

	resp = postGraphQL(t, server, tokenHeaders(), `mutation { recordMauriceAccess(instance: "m", emails: []) }`, nil)
	require.Empty(t, resp.Errors)
	assert.Empty(t, admin.emails, "an empty set is recorded")
}

func TestMauriceMembersAccess(t *testing.T) {
	t.Parallel()
	member := func(email string) memberadmin.Member {
		return memberadmin.Member{MemberEntry: appuser.MemberEntry{Email: email}, CreatedAt: membersT0, UpdatedAt: membersT0}
	}
	grants := memberadmin.Grants{Emails: []string{"a@example.com", "gone@example.com"}, AppliedAt: membersAt(time.Hour)}
	members := []memberadmin.Member{member("a@example.com"), member("new@example.com")}
	for i := range members {
		members[i].Active = true
	}
	const query = `{ mauriceMembers(instance: "maurice-crapettes") { members { email access } pendingRevocations
		accessAppliedAt pendingSteps { recipe reason grant revoke } } }`
	t.Run("gated", func(t *testing.T) {
		t.Parallel()
		roster := memberadmin.Roster{Members: members, Grants: grants,
			Access: memberadmin.BuildAccessReport("just cloudflared", accessMembers("a@example.com", "new@example.com"), grants)}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, &fakeMembersAdmin{roster: roster}), adminHeaders(), query, nil)
		require.Empty(t, resp.Errors)
		assert.JSONEq(t, `{"mauriceMembers": {
			"members": [{"email": "a@example.com", "access": "GRANTED"}, {"email": "new@example.com", "access": "PENDING_GRANT"}],
			"pendingRevocations": ["gone@example.com"],
			"accessAppliedAt": "2026-12-20T19:00:00Z",
			"pendingSteps": [{"recipe": "just cloudflared",
				"reason": "1 active member(s) not admitted yet: new@example.com; 1 removed or inactive member(s) still admitted: gone@example.com",
				"grant": ["new@example.com"], "revoke": ["gone@example.com"]}]}}`, string(resp.Data))
	})
	// A one-sided step still serializes its other list as [], never null.
	oneSided := []struct {
		name, steps string
		members     []string
		grants      memberadmin.Grants
	}{
		{"grant only", `[{"recipe": "just cloudflared", "reason": "1 active member(s) not admitted yet: new@example.com",
			"grant": ["new@example.com"], "revoke": []}]`,
			[]string{"a@example.com", "new@example.com"}, memberadmin.Grants{Emails: []string{"a@example.com"}, AppliedAt: membersAt(time.Hour)}},
		{"revoke only", `[{"recipe": "just cloudflared", "reason": "1 removed or inactive member(s) still admitted: gone@example.com",
			"grant": [], "revoke": ["gone@example.com"]}]`,
			[]string{"a@example.com"}, memberadmin.Grants{Emails: []string{"a@example.com", "gone@example.com"}, AppliedAt: membersAt(time.Hour)}},
	}
	for _, tt := range oneSided {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var rows []memberadmin.Member
			for _, email := range tt.members {
				rows = append(rows, member(email))
			}
			roster := memberadmin.Roster{Members: rows, Grants: tt.grants,
				Access: memberadmin.BuildAccessReport("just cloudflared", accessMembers(tt.members...), tt.grants)}
			resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, &fakeMembersAdmin{roster: roster}), adminHeaders(),
				`{ mauriceMembers(instance: "maurice-crapettes") { pendingSteps { recipe reason grant revoke } } }`, nil)
			require.Empty(t, resp.Errors)
			assert.JSONEq(t, `{"mauriceMembers": {"pendingSteps": `+tt.steps+`}}`, string(resp.Data))
		})
	}
	t.Run("inactive member", func(t *testing.T) {
		t.Parallel()
		off := member("off@example.com")
		rows := []memberadmin.Member{members[0], off}
		access := []memberadmin.AccessMember{{Email: "a@example.com", Active: true}, {Email: "off@example.com"}}
		applied := memberadmin.Grants{Emails: []string{"a@example.com", "off@example.com"}, AppliedAt: membersAt(time.Hour)}
		roster := memberadmin.Roster{Members: rows, Grants: applied,
			Access: memberadmin.BuildAccessReport("just cloudflared", access, applied)}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, &fakeMembersAdmin{roster: roster}), adminHeaders(),
			`{ mauriceMembers(instance: "maurice-crapettes") { members { email active access } pendingRevocations
				pendingSteps { grant revoke } } }`, nil)
		require.Empty(t, resp.Errors)
		assert.JSONEq(t, `{"mauriceMembers": {
			"members": [{"email": "a@example.com", "active": true, "access": "GRANTED"},
				{"email": "off@example.com", "active": false, "access": "INACTIVE"}],
			"pendingRevocations": ["off@example.com"],
			"pendingSteps": [{"grant": [], "revoke": ["off@example.com"]}]}}`, string(resp.Data))
	})
	t.Run("not gated", func(t *testing.T) {
		t.Parallel()
		roster := memberadmin.Roster{Members: members, Grants: grants}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, &fakeMembersAdmin{roster: roster}), adminHeaders(), query, nil)
		require.Empty(t, resp.Errors)
		assert.JSONEq(t, `{"mauriceMembers": {
			"members": [{"email": "a@example.com", "access": null}, {"email": "new@example.com", "access": null}],
			"pendingRevocations": [], "accessAppliedAt": "2026-12-20T19:00:00Z", "pendingSteps": []}}`, string(resp.Data))
	})
}

func TestSendMauriceInvitesAccessPending(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{results: []memberadmin.SendResult{
		{Email: "a@example.com", Status: memberadmin.SendSkipped, SkipReason: memberadmin.SkipAccessPending},
		{Email: "off@example.com", Status: memberadmin.SendSkipped, SkipReason: memberadmin.SkipInactive},
	}}
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
		`mutation { sendMauriceInvites(instance: "m") { email status skipReason } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"sendMauriceInvites": [
		{"email": "a@example.com", "status": "SKIPPED", "skipReason": "ACCESS_PENDING"},
		{"email": "off@example.com", "status": "SKIPPED", "skipReason": "INACTIVE"}]}`, string(resp.Data))
}

func TestSetMauriceMemberActive(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{wasActive: false}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	resp := postGraphQL(t, server, tokenHeaders(),
		`mutation { setMauriceMemberActive(instance: "maurice-crapettes", email: "A@example.com", active: true) }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"setMauriceMemberActive": false}`, string(resp.Data), "returns the value before")
	assert.True(t, admin.active)
	assert.Equal(t, []string{"SetActive maurice-crapettes A@example.com"}, admin.calls, "passed as given; the store compares case-insensitively")

	admin = &fakeMembersAdmin{wasActive: true}
	resp = postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), tokenHeaders(),
		`mutation { setMauriceMemberActive(instance: "m", email: "a@example.com", active: false) }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"setMauriceMemberActive": true}`, string(resp.Data))
	assert.False(t, admin.active)

	err := fmt.Errorf("%w: a@example.com on m", memberadmin.ErrMemberNotFound)
	resp = postGraphQL(t, newMembersServer(t, enabledMembersAdmin, &fakeMembersAdmin{err: err}), tokenHeaders(),
		`mutation { setMauriceMemberActive(instance: "m", email: "a@example.com", active: true) }`, nil)
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, ErrorCodeMemberNotFound, resp.Errors[0].Extensions["code"])
}

// accessMembers lists the emails as active members.
func accessMembers(emails ...string) []memberadmin.AccessMember {
	out := make([]memberadmin.AccessMember, 0, len(emails))
	for _, email := range emails {
		out = append(out, memberadmin.AccessMember{Email: email, Active: true})
	}
	return out
}
