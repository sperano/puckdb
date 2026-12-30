package graph

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fakeMembersAdmin) InviteTemplate(_ context.Context, instance string) (memberinvite.StoredTemplate, error) {
	return f.stored, f.record("InviteTemplate " + instance)
}

func (f *fakeMembersAdmin) SetInviteTemplate(_ context.Context, instance string, template memberinvite.Template, at time.Time) (memberinvite.StoredTemplate, error) {
	f.template, f.setAt = template, at
	return f.stored, f.record("SetInviteTemplate " + instance)
}

func (f *fakeMembersAdmin) ResetInviteTemplate(_ context.Context, instance string) (memberinvite.StoredTemplate, error) {
	return f.stored, f.record("ResetInviteTemplate " + instance)
}

func (f *fakeMembersAdmin) PreviewInvite(_ context.Context, instance string, email, subject, body *string) (memberadmin.Preview, error) {
	f.previewArgs = [3]*string{email, subject, body}
	return f.preview, f.record("PreviewInvite " + instance)
}

const inviteTemplateFields = `instance subject body isDefault updatedAt placeholders { token description }`

const placeholdersJSON = `[
	{"token": "{{name}}", "description": "the member's name, empty when none"},
	{"token": "{{greeting_fr}}", "description": "\"Bonjour <name>,\" or \"Bonjour,\" without a name"},
	{"token": "{{greeting_en}}", "description": "\"Hi <name>,\" or \"Hi,\" without a name"},
	{"token": "{{email}}", "description": "the member's login email"},
	{"token": "{{url}}", "description": "the instance's address (--invite-urls); required in the body"}
]`

func TestMauriceInviteTemplateQuery(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{stored: memberinvite.StoredTemplate{
		Template: memberinvite.Template{Subject: "S", Body: "B {{url}}"}, UpdatedAt: new(membersT0)}}
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
		`{ mauriceInviteTemplate(instance: "m") { `+inviteTemplateFields+` } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceInviteTemplate": {"instance": "m", "subject": "S", "body": "B {{url}}",
		"isDefault": false, "updatedAt": "2026-12-20T18:00:00Z", "placeholders": `+placeholdersJSON+`}}`, string(resp.Data))
	assert.Equal(t, []string{"InviteTemplate m"}, admin.calls)
}

func TestMauriceInviteTemplate_RepliesWithTheTrimmedInstance(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{stored: memberinvite.StoredTemplate{Template: memberinvite.DefaultTemplate(), IsDefault: true}}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	resp := postGraphQL(t, server, adminHeaders(), `{ mauriceInviteTemplate(instance: " m ") { instance } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceInviteTemplate": {"instance": "m"}}`, string(resp.Data))
	resp = postGraphQL(t, server, adminHeaders(), `mutation { setMauriceInviteTemplate(instance: " m ", subject: "S", body: "{{url}}") { instance } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"setMauriceInviteTemplate": {"instance": "m"}}`, string(resp.Data))
	resp = postGraphQL(t, server, adminHeaders(), `mutation { resetMauriceInviteTemplate(instance: " m ") { instance } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"resetMauriceInviteTemplate": {"instance": "m"}}`, string(resp.Data))
}

func TestSetMauriceInviteTemplate(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{stored: memberinvite.StoredTemplate{
		Template: memberinvite.Template{Subject: "S", Body: "B {{url}}"}, UpdatedAt: new(membersT0)}}
	before := time.Now()
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
		`mutation { setMauriceInviteTemplate(instance: "m", subject: "S", body: "B {{url}}") { subject isDefault updatedAt } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"setMauriceInviteTemplate": {"subject": "S", "isDefault": false, "updatedAt": "2026-12-20T18:00:00Z"}}`, string(resp.Data))
	assert.Equal(t, memberinvite.Template{Subject: "S", Body: "B {{url}}"}, admin.template)
	after := time.Now()
	assert.False(t, admin.setAt.Before(before), "stamped with the request's time")
	assert.False(t, admin.setAt.After(after), "stamped with the request's time")
	assert.Equal(t, []string{"SetInviteTemplate m"}, admin.calls)
}

func TestResetMauriceInviteTemplate(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{stored: memberinvite.StoredTemplate{Template: memberinvite.DefaultTemplate(), IsDefault: true}}
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
		`mutation { resetMauriceInviteTemplate(instance: "m") { subject isDefault updatedAt } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"resetMauriceInviteTemplate": {"subject": "Invitation à Maurice / Invitation to Maurice", "isDefault": true, "updatedAt": null}}`, string(resp.Data))
	assert.Equal(t, []string{"ResetInviteTemplate m"}, admin.calls)
}

func TestPreviewMauriceInvite(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{preview: memberadmin.Preview{To: "zoe@example.com", Subject: "S", Body: "B"}}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	resp := postGraphQL(t, server, adminHeaders(),
		`{ previewMauriceInvite(instance: "m", email: "Zoe@example.com", subject: "S", body: "{{url}}") { to subject body sample } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"previewMauriceInvite": {"to": "zoe@example.com", "subject": "S", "body": "B", "sample": false}}`, string(resp.Data))
	assert.Equal(t, [3]*string{new("Zoe@example.com"), new("S"), new("{{url}}")}, admin.previewArgs)

	admin.preview = memberadmin.Preview{To: "jean@example.com", Subject: "S", Body: "B", Sample: true}
	resp = postGraphQL(t, server, adminHeaders(), `{ previewMauriceInvite(instance: "m") { to sample } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"previewMauriceInvite": {"to": "jean@example.com", "sample": true}}`, string(resp.Data))
	assert.Equal(t, [3]*string{}, admin.previewArgs, "omitted arguments: the sample and the stored template")
}
