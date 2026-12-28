package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	migratedb "github.com/golang-migrate/migrate/v4/database"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/database"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaWaitFrom(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
		want database.SchemaWaitOptions
	}{
		{"default", nil, database.DefaultSchemaWaitOptions()},
		{"override", []string{"--schema-wait-seconds=90"}, database.SchemaWaitOptions{Timeout: 90 * time.Second, Interval: time.Second}},
		{"zero checks once", []string{"--schema-wait-seconds=0"}, database.SchemaWaitOptions{Interval: time.Second}},
		{"maximum", []string{"--schema-wait-seconds=3600"}, database.SchemaWaitOptions{Timeout: time.Hour, Interval: time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := schemaWaitFrom(boundViper(t, tc.args, &config.SchemaWaitFlags))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestSchemaWaitFromRejectsOutOfRange(t *testing.T) {
	t.Parallel()
	for _, seconds := range []string{"-1", "3601"} {
		t.Run(seconds, func(t *testing.T) {
			t.Parallel()
			_, err := schemaWaitFrom(boundViper(t, []string{"--schema-wait-seconds=" + seconds}, &config.SchemaWaitFlags))
			require.EqualError(t, err, "--schema-wait-seconds: "+seconds+" seconds is outside [0, 3600]")
		})
	}
}

func TestApiAndMCPServerExposeSchemaWait(t *testing.T) {
	t.Parallel()
	assert.Contains(t, apiFlagGroups, &config.SchemaWaitFlags)
	assert.Contains(t, mcpServerFlagGroups, &config.SchemaWaitFlags)
}

// unmigratedPool opens a pool whose search path is a new, empty schema: a
// database the worker has not migrated yet, as the api sees it when it
// starts first.
func unmigratedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	admin := pgtest.Open(t)
	schema := "schema_wait_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quoted := pgx.Identifier{schema}.Sanitize()
	_, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+quoted+" CASCADE") })

	cfg, err := pgxpool.ParseConfig(pgtest.URL(t))
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

// Regression: an api started before the migration used to read app_members
// first and fail on the missing relation. It now checks the schema version
// before any read, so the failure, once the wait runs out, names the
// versions instead.
func TestStartAppSessionsWaitsForTheSchemaBeforeReadingMembers(t *testing.T) {
	pool := unmigratedPool(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetDefault(config.FlagAuthProvider, config.DefaultAuthProvider)
	viper.Set(config.FlagInstance, "maurice-schema-wait")
	viper.Set(config.FlagSchemaWaitSeconds, 0)

	_, err := startAppSessions(context.Background(), pool)
	var behind *database.SchemaBehindError
	require.ErrorAs(t, err, &behind)
	assert.Equal(t, migratedb.NilVersion, behind.Version)
	assert.NotContains(t, err.Error(), "read the instance's members")
}

// Regression: the instance and login provider were checked only after the
// schema wait, so on an unmigrated database a configuration error waited out
// --schema-wait-seconds and was reported as the schema being behind.
func TestStartAppSessionsChecksTheLoginBeforeTheSchemaWait(t *testing.T) {
	pool := unmigratedPool(t)
	for _, tc := range []struct {
		name, instance, provider, want string
	}{
		{"no instance", "", config.DefaultAuthProvider,
			"--instance (PUCKDB_INSTANCE) is required: users and their conversations belong to one instance"},
		{"unknown provider", "maurice-schema-wait", "bogus",
			`--auth-provider: unknown login provider "bogus" (want authentik or cloudflare)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.Set(config.FlagAuthProvider, tc.provider)
			viper.Set(config.FlagInstance, tc.instance)
			viper.Set(config.FlagSchemaWaitSeconds, 0)

			_, err := startAppSessions(context.Background(), pool)
			require.EqualError(t, err, tc.want)
		})
	}
}

// On a migrated database the wait adds nothing: startup reads the members.
func TestStartAppSessionsOnAMigratedDatabase(t *testing.T) {
	pool := pgtest.Open(t, "app_members")
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetDefault(config.FlagAuthProvider, config.DefaultAuthProvider)
	viper.Set(config.FlagInstance, "maurice-schema-wait")
	viper.Set(config.FlagSchemaWaitSeconds, 0)

	_, err := startAppSessions(context.Background(), pool)
	require.NoError(t, err)
}

// Regression, as for the api: mcp-server checks the schema version before
// its first read (the league allowlist check), not after it failed.
func TestStartMCPQueriesWaitsForTheSchemaBeforeReading(t *testing.T) {
	pool := unmigratedPool(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set(config.FlagSchemaWaitSeconds, 0)

	_, err := startMCPQueries(context.Background(), pool, yahooMCPOptions(importedMCPLeagueKey))
	var behind *database.SchemaBehindError
	require.ErrorAs(t, err, &behind)
	assert.NotContains(t, err.Error(), "list yahoo leagues")
}
