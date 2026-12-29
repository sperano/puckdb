package cmd

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunUserImportMembers_RequiresInstanceAndFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	var out bytes.Buffer
	require.EqualError(t, runUserImportMembers(context.Background(), &out),
		"--instance is required\n--maurice-members is required")

	viper.Set(config.FlagInstance, "maurice-test")
	bad := filepath.Join(t.TempDir(), "members.yaml")
	require.NoError(t, os.WriteFile(bad, []byte("eric@example.com: {send_invite: yes}\n"), 0o600))
	viper.Set(config.FlagMauriceMembers, bad)
	err := runUserImportMembers(context.Background(), &out)
	require.ErrorContains(t, err, "members file "+bad+": ")
	require.ErrorContains(t, err, "send_invite must be true or false", "parsed as strictly as the api's file, before the database")
	assert.Empty(t, out.String())
}

func TestImportMembers_IsIdempotent(t *testing.T) {
	pool := pgtest.Open(t, "app_members")
	ctx := context.Background()
	members, err := appuser.ParseMembers([]byte(`
Eric@Example.com: {name: Éric, send_invite: true, active: true}
jean@example.com: {yahoo_email: jean.t@yahoo.ca}
`))
	require.NoError(t, err)

	var out bytes.Buffer
	require.NoError(t, importMembers(ctx, &out, pool, "maurice-test", members))
	assert.Equal(t, `EMAIL             NAME  YAHOO_EMAIL       INVITE  ACTIVE       STATUS
eric@example.com  Éric  eric@example.com  true    true         added
jean@example.com        jean.t@yahoo.ca   false   (unchanged)  added
`, out.String())

	out.Reset()
	require.NoError(t, importMembers(ctx, &out, pool, "maurice-test", members))
	assert.Equal(t, `EMAIL             NAME  YAHOO_EMAIL       INVITE  ACTIVE       STATUS
eric@example.com  Éric  eric@example.com  true    true         unchanged
jean@example.com        jean.t@yahoo.ca   false   (unchanged)  unchanged
`, out.String())

	out.Reset()
	require.NoError(t, importMembers(ctx, &out, pool, "maurice-test", appuser.Members{}))
	assert.Equal(t, "The members file has no entry; nothing imported into instance maurice-test.\n", out.String())
}

func TestMauriceMemberDirectory(t *testing.T) {
	ctx := context.Background()
	stored, err := appuser.ParseMembers([]byte("jean@example.com: {name: Jean}\n"))
	require.NoError(t, err)
	load := func(context.Context) (appuser.Members, error) { return stored, nil }

	dir, err := mauriceMemberDirectory(ctx, boundViper(t, nil, &config.AppSessionFlags), load)
	require.NoError(t, err)
	assert.IsType(t, &appuser.MemberCache{}, dir, "no file: the database's members, cached")
	jean, ok := dir.Current(ctx).Lookup("jean@example.com")
	require.True(t, ok)
	assert.Equal(t, "Jean", jean.Name)

	path := filepath.Join(t.TempDir(), "members.yaml")
	require.NoError(t, os.WriteFile(path, []byte("zoe@example.com: {name: Zoé}\n"), 0o600))
	dir, err = mauriceMemberDirectory(ctx, boundViper(t, []string{"--maurice-members=" + path}, &config.AppSessionFlags), load)
	require.NoError(t, err)
	_, ok = dir.Current(ctx).Lookup("jean@example.com")
	assert.False(t, ok, "the deprecated file replaces the database's members")
	_, ok = dir.Current(ctx).Lookup("zoe@example.com")
	assert.True(t, ok)

	failing := func(context.Context) (appuser.Members, error) { return appuser.Members{}, context.DeadlineExceeded }
	_, err = mauriceMemberDirectory(ctx, boundViper(t, nil, &config.AppSessionFlags), failing)
	require.ErrorIs(t, err, context.DeadlineExceeded, "a first read that fails fails startup")
	assert.ErrorContains(t, err, "read the instance's members: ")
}

// noMembers reads no member, for api tests that open no database.
func noMembers(*appuser.PGStore) appuser.MemberLoader {
	return func(context.Context) (appuser.Members, error) { return appuser.Members{}, nil }
}

// The api's own member source: without the deprecated file, newAppSessions
// reads the instance's members from app_members, so a stored member's name
// greets the login it names.
func TestNewAppSessionsReadsStoredMembers(t *testing.T) {
	pool := pgtest.Open(t, "app_members")
	ctx := context.Background()
	const instance = "maurice-stored-members"
	_, err := pool.Exec(ctx, `INSERT INTO app_members (instance, email, name) VALUES ($1, 'eric@example.com', 'Éric')`, instance)
	require.NoError(t, err)

	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetDefault(config.FlagAuthProvider, config.DefaultAuthProvider)
	viper.Set(config.FlagInstance, instance)
	sessions, err := newAppSessions(ctx, pool, storedMembers)
	require.NoError(t, err)

	var user appuser.User
	var resolveErr error
	resolved := sessions.resolve(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		user, resolveErr = appuser.Current(r.Context())
	}))
	req := httptest.NewRequest(http.MethodPost, "/graphql/query", nil)
	req.Header.Set(appuser.HeaderUID, "stored-members-subject")
	req.Header.Set(appuser.HeaderUsername, "eric")
	req.Header.Set(appuser.HeaderName, "Eric Sperano")
	req.Header.Set(appuser.HeaderEmail, "Eric@Example.com")
	resolved.ServeHTTP(httptest.NewRecorder(), req)
	require.NoError(t, resolveErr)
	assert.Equal(t, "Éric", user.FirstName, "the stored member's name, not the provider's first word")
}
