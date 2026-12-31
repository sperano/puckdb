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

func (f *fakeMembersAdmin) InviteTemplate(_ context.Context, instance string, language memberinvite.Language) (memberinvite.StoredTemplate, error) {
	f.language = language
	return f.storedIn(language), f.record("InviteTemplate " + instance)
}

func (f *fakeMembersAdmin) SetInviteTemplate(_ context.Context, instance string, language memberinvite.Language,
	template memberinvite.Template, at time.Time,
) (memberinvite.StoredTemplate, error) {
	f.language, f.template, f.setAt = language, template, at
	return f.storedIn(language), f.record("SetInviteTemplate " + instance)
}

func (f *fakeMembersAdmin) ResetInviteTemplate(_ context.Context, instance string, language memberinvite.Language) (memberinvite.StoredTemplate, error) {
	f.language = language
	return f.storedIn(language), f.record("ResetInviteTemplate " + instance)
}

func (f *fakeMembersAdmin) PreviewInvite(_ context.Context, instance string, req memberadmin.PreviewRequest) (memberadmin.Preview, error) {
	f.previewReq = req
	return f.preview, f.record("PreviewInvite " + instance)
}

// storedIn is f.stored in language, as the real store answers.
func (f *fakeMembersAdmin) storedIn(language memberinvite.Language) memberinvite.StoredTemplate {
	stored := f.stored
	stored.Language = language
	return stored
}

const inviteTemplateFields = `instance language subject body isDefault updatedAt placeholders { token description }`

const placeholdersJSON = `[
	{"token": "{{name}}", "description": "the member's name, empty when none"},
	{"token": "{{greeting_fr}}", "description": "\"Bonjour <name>,\" or \"Bonjour,\" without a name"},
	{"token": "{{greeting_en}}", "description": "\"Hi <name>,\" or \"Hi,\" without a name"},
	{"token": "{{email}}", "description": "the member's login email"},
	{"token": "{{url}}", "description": "the instance's address (--invite-urls); required in the body"}
]`

func TestMauriceInviteTemplateQuery_EachLanguage(t *testing.T) {
	t.Parallel()
	for language, want := range map[string]memberinvite.Language{"FR": memberinvite.LanguageFrench, "EN": memberinvite.LanguageEnglish} {
		admin := &fakeMembersAdmin{stored: memberinvite.StoredTemplate{
			Template: memberinvite.Template{Subject: "S", Body: "B {{url}}"}, UpdatedAt: new(membersT0)}}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
			`{ mauriceInviteTemplate(instance: "m", language: `+language+`) { `+inviteTemplateFields+` } }`, nil)
		require.Empty(t, resp.Errors, language)
		assert.JSONEq(t, `{"mauriceInviteTemplate": {"instance": "m", "language": "`+language+`", "subject": "S", "body": "B {{url}}",
			"isDefault": false, "updatedAt": "2026-12-20T18:00:00Z", "placeholders": `+placeholdersJSON+`}}`, string(resp.Data), language)
		assert.Equal(t, want, admin.language, language)
		assert.Equal(t, []string{"InviteTemplate m"}, admin.calls, language)
	}
}

// The template fields need a language; an unknown one is a GraphQL enum
// error, refused before the admin is called.
func TestMauriceInviteTemplate_LanguageRequiredAndChecked(t *testing.T) {
	t.Parallel()
	for _, op := range []string{
		`{ mauriceInviteTemplate(instance: "m") { subject } }`,
		`mutation { setMauriceInviteTemplate(instance: "m", subject: "S", body: "{{url}}") { subject } }`,
		`mutation { resetMauriceInviteTemplate(instance: "m") { subject } }`,
	} {
		admin := &fakeMembersAdmin{}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(), op, nil)
		require.Len(t, resp.Errors, 1, op)
		assert.Contains(t, resp.Errors[0].Message, `argument "language" of type "MauriceInviteLanguage!" is required`, op)
		assert.Empty(t, admin.calls, op)
	}
	for _, op := range []string{
		`{ mauriceInviteTemplate(instance: "m", language: BOTH) { subject } }`,
		`mutation { setMauriceInviteTemplate(instance: "m", subject: "S", body: "{{url}}", language: DE) { subject } }`,
		`{ previewMauriceInvite(instance: "m", language: DE) { subject } }`,
	} {
		admin := &fakeMembersAdmin{}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(), op, nil)
		require.Len(t, resp.Errors, 1, op)
		assert.Contains(t, resp.Errors[0].Message, "does not exist in", op)
		assert.Empty(t, admin.calls, op)
	}
}

func TestMauriceInviteTemplate_RepliesWithTheTrimmedInstance(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{stored: memberinvite.StoredTemplate{Template: memberinvite.DefaultTemplate(memberinvite.LanguageFrench), IsDefault: true}}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	resp := postGraphQL(t, server, adminHeaders(), `{ mauriceInviteTemplate(instance: " m ", language: FR) { instance } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceInviteTemplate": {"instance": "m"}}`, string(resp.Data))
	resp = postGraphQL(t, server, adminHeaders(), `mutation { setMauriceInviteTemplate(instance: " m ", subject: "S", body: "{{url}}", language: FR) { instance } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"setMauriceInviteTemplate": {"instance": "m"}}`, string(resp.Data))
	resp = postGraphQL(t, server, adminHeaders(), `mutation { resetMauriceInviteTemplate(instance: " m ", language: FR) { instance } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"resetMauriceInviteTemplate": {"instance": "m"}}`, string(resp.Data))
}

func TestSetMauriceInviteTemplate_EachLanguage(t *testing.T) {
	t.Parallel()
	for language, want := range map[string]memberinvite.Language{"FR": memberinvite.LanguageFrench, "EN": memberinvite.LanguageEnglish} {
		admin := &fakeMembersAdmin{stored: memberinvite.StoredTemplate{
			Template: memberinvite.Template{Subject: "S", Body: "B {{url}}"}, UpdatedAt: new(membersT0)}}
		before := time.Now()
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
			`mutation { setMauriceInviteTemplate(instance: "m", subject: "S", body: "B {{url}}", language: `+language+`) { language subject isDefault updatedAt } }`, nil)
		require.Empty(t, resp.Errors, language)
		assert.JSONEq(t, `{"setMauriceInviteTemplate": {"language": "`+language+`", "subject": "S", "isDefault": false, "updatedAt": "2026-12-20T18:00:00Z"}}`, string(resp.Data), language)
		assert.Equal(t, want, admin.language, language)
		assert.Equal(t, memberinvite.Template{Subject: "S", Body: "B {{url}}"}, admin.template, language)
		after := time.Now()
		assert.False(t, admin.setAt.Before(before), "stamped with the request's time")
		assert.False(t, admin.setAt.After(after), "stamped with the request's time")
		assert.Equal(t, []string{"SetInviteTemplate m"}, admin.calls, language)
	}
}

func TestResetMauriceInviteTemplate_EachLanguage(t *testing.T) {
	t.Parallel()
	for language, want := range map[string]memberinvite.Language{"FR": memberinvite.LanguageFrench, "EN": memberinvite.LanguageEnglish} {
		admin := &fakeMembersAdmin{stored: memberinvite.StoredTemplate{Template: memberinvite.DefaultTemplate(want), IsDefault: true}}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
			`mutation { resetMauriceInviteTemplate(instance: "m", language: `+language+`) { language subject isDefault updatedAt } }`, nil)
		require.Empty(t, resp.Errors, language)
		assert.JSONEq(t, `{"resetMauriceInviteTemplate": {"language": "`+language+`", "subject": "`+memberinvite.DefaultTemplate(want).Subject+`", "isDefault": true, "updatedAt": null}}`, string(resp.Data), language)
		assert.Equal(t, want, admin.language, language)
		assert.Equal(t, []string{"ResetInviteTemplate m"}, admin.calls, language)
	}
}

func TestPreviewMauriceInvite(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{preview: memberadmin.Preview{To: "zoe@example.com", Subject: "S", Body: "B"}}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	resp := postGraphQL(t, server, adminHeaders(),
		`{ previewMauriceInvite(instance: "m", email: "Zoe@example.com", subject: "S", body: "{{url}}", language: EN) { to subject body sample } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"previewMauriceInvite": {"to": "zoe@example.com", "subject": "S", "body": "B", "sample": false}}`, string(resp.Data))
	assert.Equal(t, memberadmin.PreviewRequest{
		Language: memberinvite.ChoiceEnglish, Email: new("Zoe@example.com"), Subject: new("S"), Body: new("{{url}}"),
	}, admin.previewReq)

	admin.preview = memberadmin.Preview{To: "jean@example.com", Subject: "S", Body: "B", Sample: true}
	resp = postGraphQL(t, server, adminHeaders(), `{ previewMauriceInvite(instance: "m") { to sample } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"previewMauriceInvite": {"to": "jean@example.com", "sample": true}}`, string(resp.Data))
	assert.Equal(t, memberadmin.PreviewRequest{Language: memberinvite.ChoiceBoth}, admin.previewReq,
		"omitted arguments: the sample and the stored templates, both languages")
}

func TestPreviewMauriceInvite_EachLanguage(t *testing.T) {
	t.Parallel()
	for language, want := range map[string]memberinvite.Choice{
		"FR": memberinvite.ChoiceFrench, "EN": memberinvite.ChoiceEnglish, "BOTH": memberinvite.ChoiceBoth,
	} {
		admin := &fakeMembersAdmin{}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
			`{ previewMauriceInvite(instance: "m", language: `+language+`) { to } }`, nil)
		require.Empty(t, resp.Errors, language)
		assert.Equal(t, memberadmin.PreviewRequest{Language: want}, admin.previewReq, language)
	}
}
