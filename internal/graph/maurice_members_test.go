package graph

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/graph/generated"
	"github.com/sperano/puckdb/internal/httpx"
	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/membertz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

var enabledMembersAdmin = MembersAdminAuth{Enabled: true, Provider: appuser.ProviderAuthentik, Group: config.DefaultAdminGroup}

// newMembersServer serves the schema as the api command does (see
// newReportingServer), with the members admin auth and admin.
func newMembersServer(t *testing.T, auth MembersAdminAuth, admin MauriceMembersAdmin) *httptest.Server {
	t.Helper()
	var provider appuser.Provider = appuser.AuthentikProvider{}
	if auth.Provider == appuser.ProviderCloudflare {
		cf, err := appuser.NewCloudflareProvider(appuser.CloudflareAccessConfig{
			TeamDomain: "team.cloudflareaccess.com", Audience: "aud"})
		require.NoError(t, err)
		provider = cf
	}
	schema := handler.New(generated.NewExecutableSchema(generated.Config{
		Resolvers:  &Resolver{MauriceMembers: admin},
		Directives: NewDirectiveRoot(AdminAuth{Group: config.DefaultAdminGroup, Token: testAdminToken}, enabledReporting, auth),
	}))
	schema.AddTransport(transport.POST{})
	server := httptest.NewServer(appuser.IgnoreForeignHeaders(provider)(httpx.HeaderContext(schema)))
	t.Cleanup(server.Close)
	return server
}

// fakeMembersAdmin records each call and answers with its fields; t, when
// set, fails the test on any call.
type fakeMembersAdmin struct {
	t       *testing.T
	err     error
	roster  memberadmin.Roster
	member  memberadmin.Member
	results []memberadmin.SendResult
	calls   []string
	entry   appuser.MemberEntry
	patch   memberadmin.Patch
	emails  []string
	resend  bool
	// access answers AccessList, recordedAt RecordAccess; at is the time
	// RecordAccess was given.
	access     []string
	recordedAt time.Time
	at         time.Time
	// wasActive answers SetActive, active is the value it was given.
	wasActive bool
	active    bool
	// stored answers the template calls, preview PreviewInvite; template
	// and setAt are what SetInviteTemplate was given, language the
	// language a template call was given, choice the language
	// SendInvites was given, previewReq what PreviewInvite was given.
	stored     memberinvite.StoredTemplate
	preview    memberadmin.Preview
	template   memberinvite.Template
	setAt      time.Time
	language   memberinvite.Language
	choice     memberinvite.Choice
	previewReq memberadmin.PreviewRequest
}

func (f *fakeMembersAdmin) record(call string) error {
	if f.t != nil {
		f.t.Errorf("%s reached the members admin", call)
	}
	f.calls = append(f.calls, call)
	return f.err
}

func (f *fakeMembersAdmin) Roster(_ context.Context, instance string) (memberadmin.Roster, error) {
	return f.roster, f.record("Roster " + instance)
}

func (f *fakeMembersAdmin) Create(_ context.Context, instance string, entry appuser.MemberEntry) (memberadmin.Member, error) {
	f.entry = entry
	return f.member, f.record("Create " + instance)
}

func (f *fakeMembersAdmin) Update(_ context.Context, instance, email string, patch memberadmin.Patch) (memberadmin.Member, error) {
	f.patch = patch
	return f.member, f.record("Update " + instance + " " + email)
}

func (f *fakeMembersAdmin) Delete(_ context.Context, instance, email string) error {
	return f.record("Delete " + instance + " " + email)
}

func (f *fakeMembersAdmin) SendInvites(_ context.Context, instance string, emails []string, resend bool,
	language memberinvite.Choice,
) ([]memberadmin.SendResult, error) {
	f.emails, f.resend, f.choice = emails, resend, language
	return f.results, f.record("SendInvites " + instance)
}

func (f *fakeMembersAdmin) AccessList(_ context.Context, instance string) ([]string, error) {
	return f.access, f.record("AccessList " + instance)
}

func (f *fakeMembersAdmin) RecordAccess(_ context.Context, instance string, emails []string, at time.Time) (time.Time, error) {
	f.emails, f.at = emails, at
	return f.recordedAt, f.record("RecordAccess " + instance)
}

func (f *fakeMembersAdmin) SetActive(_ context.Context, instance, email string, active bool) (bool, error) {
	f.active = active
	return f.wasActive, f.record("SetActive " + instance + " " + email)
}

// membersFieldOps is one operation per members admin field.
var membersFieldOps = map[string]string{
	"mauriceMembers":             `{ mauriceMembers(instance: "m") { instance } }`,
	"createMauriceMember":        `mutation { createMauriceMember(input: {instance: "m", email: "a@example.com"}) { email } }`,
	"updateMauriceMember":        `mutation { updateMauriceMember(instance: "m", email: "a@example.com", input: {invite: true}) { email } }`,
	"deleteMauriceMember":        `mutation { deleteMauriceMember(instance: "m", email: "a@example.com") }`,
	"sendMauriceInvites":         `mutation { sendMauriceInvites(instance: "m") { email } }`,
	"mauriceInviteTemplate":      `{ mauriceInviteTemplate(instance: "m", language: FR) { subject } }`,
	"previewMauriceInvite":       `{ previewMauriceInvite(instance: "m") { subject } }`,
	"setMauriceInviteTemplate":   `mutation { setMauriceInviteTemplate(instance: "m", subject: "s", body: "{{url}}", language: FR) { subject } }`,
	"resetMauriceInviteTemplate": `mutation { resetMauriceInviteTemplate(instance: "m", language: FR) { subject } }`,
}

func TestMauriceMembersAdminDirective(t *testing.T) {
	t.Parallel()
	cloudflare := enabledMembersAdmin
	cloudflare.Provider = appuser.ProviderCloudflare
	disabled := enabledMembersAdmin
	disabled.Enabled = false
	tests := []struct {
		name    string
		auth    MembersAdminAuth
		headers http.Header
		wantErr error
	}{
		{"admin", enabledMembersAdmin, adminHeaders(), nil},
		{"no headers", enabledMembersAdmin, nil, errMembersAdminDenied},
		{"identity without the group", enabledMembersAdmin, http.Header{"X-Authentik-Uid": {"eric-uid"}, "X-Authentik-Groups": {"users"}}, errMembersAdminDenied},
		{"group without identity", enabledMembersAdmin, http.Header{"X-Authentik-Groups": {config.DefaultAdminGroup}}, errMembersAdminDenied},
		{"admin token only", enabledMembersAdmin, http.Header{"X-Admin-Token": {testAdminToken}}, errMembersAdminDenied},
		{"admin token with identity", enabledMembersAdmin, http.Header{"X-Authentik-Uid": {"eric-uid"}, "X-Admin-Token": {testAdminToken}}, errMembersAdminDenied},
		{"cloudflare provider with Authentik headers", cloudflare, adminHeaders(), errMembersAdminDenied},
		{"disabled, admin", disabled, adminHeaders(), errMembersAdminDisabled},
		{"disabled, not an admin", disabled, http.Header{"X-Authentik-Uid": {"bob-uid"}}, errMembersAdminDenied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			called := false
			next := func(context.Context) (any, error) { called = true; return "ok", nil }
			got, err := NewMauriceMembersAdminDirective(tt.auth)(contextWithHeaders(t, tt.headers), nil, next)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, got)
				assert.False(t, called, "the resolver must not run")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "ok", got)
		})
	}
}

func TestMembersAdminAuthValidate(t *testing.T) {
	t.Parallel()
	assert.NoError(t, MembersAdminAuth{Provider: appuser.ProviderCloudflare}.Validate(), "disabled on the public instance")
	assert.NoError(t, enabledMembersAdmin.Validate())
	cloudflare := enabledMembersAdmin
	cloudflare.Provider = appuser.ProviderCloudflare
	assert.EqualError(t, cloudflare.Validate(), `maurice members admin needs the authentik login provider, not "cloudflare"`)
	noGroup := enabledMembersAdmin
	noGroup.Group = ""
	assert.EqualError(t, noGroup.Validate(), "maurice members admin needs an admin group")
}

// Every members admin field carries both directives, none is a member
// instance's.
func TestMembersAdminFieldsCarryBothDirectives(t *testing.T) {
	t.Parallel()
	schema := generated.NewExecutableSchema(generated.Config{}).Schema()
	var gated []string
	for _, def := range schema.Types {
		for _, field := range def.Fields {
			if field.Directives.ForName("mauriceMembersAdmin") == nil {
				continue
			}
			gated = append(gated, field.Name)
			assert.NotNil(t, field.Directives.ForName("admin"), "%s.%s lacks @admin", def.Name, field.Name)
		}
	}
	assert.ElementsMatch(t, slices.Collect(maps.Keys(membersFieldOps)), gated)
	for _, op := range []ast.Operation{ast.Query, ast.Mutation} {
		for _, name := range gated {
			assert.NotContains(t, MemberRootFields[op], name, "a member instance must not serve %s", name)
		}
	}
}

func TestMembersAdminFieldsRefuseUnauthorizedRequests(t *testing.T) {
	t.Parallel()
	cloudflare := enabledMembersAdmin
	cloudflare.Provider = appuser.ProviderCloudflare
	disabled := enabledMembersAdmin
	disabled.Enabled = false
	tests := []struct {
		name    string
		auth    MembersAdminAuth
		headers http.Header
		want    string
	}{
		{"unauthenticated", enabledMembersAdmin, nil, errMembersAdminDenied.Error()},
		{"not an admin", enabledMembersAdmin, http.Header{"X-Authentik-Uid": {"bob-uid"}, "X-Authentik-Groups": {"users"}}, errMembersAdminDenied.Error()},
		{"admin token only", enabledMembersAdmin, http.Header{"X-Admin-Token": {testAdminToken}}, errMembersAdminDenied.Error()},
		{"cloudflare provider", cloudflare, adminHeaders(), errMembersAdminDenied.Error()},
		{"feature off", disabled, adminHeaders(), errMembersAdminDisabled.Error()},
	}
	for _, tt := range tests {
		for field, op := range membersFieldOps {
			t.Run(tt.name+"/"+field, func(t *testing.T) {
				t.Parallel()
				resp := postGraphQL(t, newMembersServer(t, tt.auth, &fakeMembersAdmin{t: t}), tt.headers, op, nil)
				require.Len(t, resp.Errors, 1)
				assert.Equal(t, tt.want, resp.Errors[0].Message)
			})
		}
	}
}

func TestMembersAdminErrorCodes(t *testing.T) {
	t.Parallel()
	errs := map[error]string{
		memberadmin.ErrInvalidArgument:        ErrorCodeInvalidArgument,
		memberadmin.ErrInvalidEmail:           ErrorCodeInvalidEmail,
		memberadmin.ErrMemberExists:           ErrorCodeMemberExists,
		memberadmin.ErrMemberNotFound:         ErrorCodeMemberNotFound,
		memberadmin.ErrSMTPNotConfigured:      ErrorCodeSMTPNotConfigured,
		memberadmin.ErrInviteURLNotConfigured: ErrorCodeInviteURLNotConfigured,
		memberinvite.ErrInvalidTemplate:       ErrorCodeInvalidTemplate,
		memberinvite.ErrUnknownLanguage:       ErrorCodeInvalidArgument,
	}
	for sentinel, code := range errs {
		for field, op := range membersFieldOps {
			t.Run(code+"/"+field, func(t *testing.T) {
				t.Parallel()
				err := fmt.Errorf("%w: detail", sentinel)
				resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, &fakeMembersAdmin{err: err}), adminHeaders(), op, nil)
				require.Len(t, resp.Errors, 1)
				assert.Equal(t, err.Error(), resp.Errors[0].Message)
				assert.Equal(t, code, resp.Errors[0].Extensions["code"])
			})
		}
	}
	t.Run("storage fault", func(t *testing.T) {
		t.Parallel()
		admin := &fakeMembersAdmin{err: errors.New("pq: relation app_members does not exist")}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(), membersFieldOps["mauriceMembers"], nil)
		require.Len(t, resp.Errors, 1)
		assert.Equal(t, errMauriceInternal.Error(), resp.Errors[0].Message, "no SQL text reaches the client")
		assert.Nil(t, resp.Errors[0].Extensions["code"])
	})
	t.Run("request ended", func(t *testing.T) {
		t.Parallel()
		admin := &fakeMembersAdmin{err: fmt.Errorf("read members: %w", context.Canceled)}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(), membersFieldOps["mauriceMembers"], nil)
		require.Len(t, resp.Errors, 1)
		assert.Equal(t, "read members: context canceled", resp.Errors[0].Message, "the request's end is not an internal error")
		assert.Nil(t, resp.Errors[0].Extensions["code"])
	})
}

func TestMembersAdminNotConfigured(t *testing.T) {
	t.Parallel()
	server := newMembersServer(t, enabledMembersAdmin, nil)
	for field, op := range membersFieldOps {
		resp := postGraphQL(t, server, adminHeaders(), op, nil)
		require.Len(t, resp.Errors, 1, field)
		assert.Equal(t, errMembersAdminNotConfigured.Error(), resp.Errors[0].Message, field)
	}
}

var membersT0 = time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)

func membersAt(d time.Duration) *time.Time {
	v := membersT0.Add(d)
	return &v
}

const memberFields = `email name yahooEmail invite createdAt updatedAt
	active timezone
	invitation { firstSentAt lastSentAt sendCount }
	login { firstLoginAt lastActivityAt }
	loggedInSinceLastInvite`

func TestMauriceMembersQuery(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{roster: memberadmin.Roster{
		Members: []memberadmin.Member{
			{
				MemberEntry: appuser.MemberEntry{Email: "eric@example.com", Member: appuser.Member{Name: "Éric", YahooEmail: "e@yahoo.ca", Invite: true, Active: true}},
				Timezone:    "America/Los_Angeles",
				CreatedAt:   membersT0, UpdatedAt: membersT0.Add(time.Minute),
				Invitation: &memberinvite.Record{FirstSentAt: membersT0, LastSentAt: membersT0.Add(time.Hour), Sends: 2},
				Login:      memberadmin.Login{Users: 1, FirstLoginAt: membersAt(2 * time.Hour), LastActivityAt: membersAt(3 * time.Hour)},
			},
			{MemberEntry: appuser.MemberEntry{Email: "zoe@example.com"}, CreatedAt: membersT0, UpdatedAt: membersT0},
		},
		Unlisted: []memberadmin.User{
			{ID: "u1", AuthProvider: "authentik", Username: "bob", DisplayName: "Bob B.", Email: "bob@example.com", FirstSeenAt: membersT0, LastActivityAt: membersAt(time.Hour)},
			{ID: "u2", AuthProvider: "authentik", Username: "anon", FirstSeenAt: membersT0},
		},
	}}
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
		`{ mauriceMembers(instance: "maurice-crapettes") { instance members { `+memberFields+` }
			unlistedUsers { id authProvider username displayName email firstSeenAt lastActivityAt } } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceMembers": {
		"instance": "maurice-crapettes",
		"members": [
			{"email": "eric@example.com", "name": "Éric", "yahooEmail": "e@yahoo.ca", "invite": true, "active": true,
			 "timezone": "America/Los_Angeles", "createdAt": "2026-12-20T18:00:00Z", "updatedAt": "2026-12-20T18:01:00Z",
			 "invitation": {"firstSentAt": "2026-12-20T18:00:00Z", "lastSentAt": "2026-12-20T19:00:00Z", "sendCount": 2},
			 "login": {"firstLoginAt": "2026-12-20T20:00:00Z", "lastActivityAt": "2026-12-20T21:00:00Z"},
			 "loggedInSinceLastInvite": true},
			{"email": "zoe@example.com", "name": null, "yahooEmail": null, "invite": false, "active": false,
			 "timezone": null, "createdAt": "2026-12-20T18:00:00Z", "updatedAt": "2026-12-20T18:00:00Z",
			 "invitation": null, "login": {"firstLoginAt": null, "lastActivityAt": null},
			 "loggedInSinceLastInvite": null}
		],
		"unlistedUsers": [
			{"id": "u1", "authProvider": "authentik", "username": "bob", "displayName": "Bob B.", "email": "bob@example.com",
			 "firstSeenAt": "2026-12-20T18:00:00Z", "lastActivityAt": "2026-12-20T19:00:00Z"},
			{"id": "u2", "authProvider": "authentik", "username": "anon", "displayName": null, "email": null,
			 "firstSeenAt": "2026-12-20T18:00:00Z", "lastActivityAt": null}
		]}}`, string(resp.Data))
	assert.Equal(t, []string{"Roster maurice-crapettes"}, admin.calls)
}

func TestCreateMauriceMember(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{member: memberadmin.Member{MemberEntry: appuser.MemberEntry{Email: "jean@example.com"}}}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	resp := postGraphQL(t, server, adminHeaders(),
		`mutation { createMauriceMember(input: {instance: "m", email: "Jean@Example.com", name: "Jean", yahooEmail: "j@yahoo.ca", invite: true, active: true}) { email } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"createMauriceMember": {"email": "jean@example.com"}}`, string(resp.Data))
	assert.Equal(t, appuser.MemberEntry{Email: "Jean@Example.com", Member: appuser.Member{
		Name: "Jean", YahooEmail: "j@yahoo.ca", Invite: true, Active: true}}, admin.entry)

	resp = postGraphQL(t, server, adminHeaders(), membersFieldOps["createMauriceMember"], nil)
	require.Empty(t, resp.Errors)
	assert.Equal(t, appuser.MemberEntry{Email: "a@example.com"}, admin.entry, "invite and active default to false, no name or Yahoo email")
}

func TestUpdateMauriceMemberPatch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  memberadmin.Patch
	}{
		{"omitted fields stay", `{}`, memberadmin.Patch{}},
		{"values", `{name: "Jean", yahooEmail: "j@yahoo.ca", invite: false, active: true}`,
			memberadmin.Patch{Name: new("Jean"), YahooEmail: new("j@yahoo.ca"), Invite: new(false), Active: new(true)}},
		{"inactive", `{active: false}`, memberadmin.Patch{Active: new(false)}},
		{"null clears name and Yahoo email, leaves invite and active", `{name: null, yahooEmail: null, invite: null, active: null}`,
			memberadmin.Patch{Name: new(""), YahooEmail: new("")}},
		{"time zone", `{timezone: "America/New_York"}`, memberadmin.Patch{Timezone: new("America/New_York")}},
		{"null clears the time zone", `{timezone: null}`, memberadmin.Patch{Timezone: new("")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			admin := &fakeMembersAdmin{member: memberadmin.Member{MemberEntry: appuser.MemberEntry{Email: "jean@example.com"}}}
			resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
				`mutation { updateMauriceMember(instance: "m", email: "Jean@example.com", input: `+tt.input+`) { email } }`, nil)
			require.Empty(t, resp.Errors)
			assert.Equal(t, tt.want, admin.patch)
			assert.Equal(t, []string{"Update m Jean@example.com"}, admin.calls)
		})
	}
}

// An admin edit whose time zone memberadmin refuses fails with
// INVALID_ARGUMENT naming the timezone field.
func TestUpdateMauriceMember_InvalidTimezone(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("%w: \"Mars/Olympus\" is not an IANA time zone name", membertz.ErrInvalidTimezone)
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, &fakeMembersAdmin{err: err}), adminHeaders(),
		`mutation { updateMauriceMember(instance: "m", email: "jean@example.com", input: {timezone: "Mars/Olympus"}) { email } }`, nil)
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, err.Error(), resp.Errors[0].Message)
	assert.Equal(t, map[string]any{"code": ErrorCodeInvalidArgument, "field": "timezone"}, resp.Errors[0].Extensions)
}

func TestDeleteMauriceMember(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{}
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(), membersFieldOps["deleteMauriceMember"], nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"deleteMauriceMember": true}`, string(resp.Data))
	assert.Equal(t, []string{"Delete m a@example.com"}, admin.calls)
}

func TestSendMauriceInvites(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{results: []memberadmin.SendResult{
		{Email: "a@example.com", Status: memberadmin.SendSent, SentAt: membersT0, Sends: 2},
		{Email: "b@example.com", Status: memberadmin.SendSkipped, SkipReason: memberadmin.SkipAlreadySent, SentAt: membersT0, Sends: 1},
		{Email: "c@example.com", Status: memberadmin.SendSkipped, SkipReason: memberadmin.SkipNotMember},
		{Email: "d@example.com", Status: memberadmin.SendSkipped, SkipReason: memberadmin.SkipNotMarkedInvite},
		{Email: "e@example.com", Status: memberadmin.SendFailed, Error: "550 no"},
	}}
	server := newMembersServer(t, enabledMembersAdmin, admin)
	resp := postGraphQL(t, server, adminHeaders(),
		`mutation { sendMauriceInvites(instance: "m", emails: ["a@example.com"], resend: true) { email status skipReason error sentAt sendCount } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"sendMauriceInvites": [
		{"email": "a@example.com", "status": "SENT", "skipReason": null, "error": null, "sentAt": "2026-12-20T18:00:00Z", "sendCount": 2},
		{"email": "b@example.com", "status": "SKIPPED", "skipReason": "ALREADY_SENT", "error": null, "sentAt": "2026-12-20T18:00:00Z", "sendCount": 1},
		{"email": "c@example.com", "status": "SKIPPED", "skipReason": "NOT_A_MEMBER", "error": null, "sentAt": null, "sendCount": 0},
		{"email": "d@example.com", "status": "SKIPPED", "skipReason": "NOT_MARKED_INVITE", "error": null, "sentAt": null, "sendCount": 0},
		{"email": "e@example.com", "status": "FAILED", "skipReason": null, "error": "550 no", "sentAt": null, "sendCount": 0}
	]}`, string(resp.Data))
	assert.Equal(t, []string{"a@example.com"}, admin.emails)
	assert.True(t, admin.resend)

	resp = postGraphQL(t, server, adminHeaders(), membersFieldOps["sendMauriceInvites"], nil)
	require.Empty(t, resp.Errors)
	assert.Nil(t, admin.emails, "no emails: every pending member")
	assert.False(t, admin.resend, "resend defaults to false")
	assert.Equal(t, memberinvite.ChoiceBoth, admin.choice, "language defaults to both")
	assert.Equal(t, []string{"SendInvites m", "SendInvites m"}, admin.calls)
}

func TestSendMauriceInvites_Language(t *testing.T) {
	t.Parallel()
	for language, want := range map[string]memberinvite.Choice{
		"FR": memberinvite.ChoiceFrench, "EN": memberinvite.ChoiceEnglish, "BOTH": memberinvite.ChoiceBoth,
	} {
		admin := &fakeMembersAdmin{}
		resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
			`mutation { sendMauriceInvites(instance: "m", language: `+language+`) { email } }`, nil)
		require.Empty(t, resp.Errors, language)
		assert.Equal(t, want, admin.choice, language)
	}
}

func TestSendMauriceInvites_RefusesAnUnknownLanguage(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{}
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
		`mutation { sendMauriceInvites(instance: "m", language: DE) { email } }`, nil)
	require.Len(t, resp.Errors, 1)
	assert.Contains(t, resp.Errors[0].Message, `Value "DE" does not exist in "MauriceInviteLanguageChoice" enum`)
	assert.Empty(t, admin.calls, "refused before the admin is called")
}

func TestSendMauriceInvites_StoppedCallKeepsResults(t *testing.T) {
	t.Parallel()
	admin := &fakeMembersAdmin{
		results: []memberadmin.SendResult{
			{Email: "a@example.com", Status: memberadmin.SendSent, SentAt: membersT0, Sends: 1},
			{Email: "b@example.com", Status: memberadmin.SendFailed, Error: "internal error: stopped"},
		},
		err: errors.New("invite b@example.com: commit member invite (the email was sent): conn closed"),
	}
	resp := postGraphQL(t, newMembersServer(t, enabledMembersAdmin, admin), adminHeaders(),
		`mutation { sendMauriceInvites(instance: "m") { email status error } }`, nil)
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, errMauriceInternal.Error(), resp.Errors[0].Message, "no driver text reaches the client")
	assert.JSONEq(t, `{"sendMauriceInvites": [
		{"email": "a@example.com", "status": "SENT", "error": null},
		{"email": "b@example.com", "status": "FAILED", "error": "internal error: stopped"}
	]}`, string(resp.Data), "the sent email is reported beside the error")
}
