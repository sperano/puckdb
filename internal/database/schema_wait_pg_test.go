package database

import (
	"context"
	"testing"
	"time"

	migratedb "github.com/golang-migrate/migrate/v4/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// pgWaitTimeout bounds a wait the test expects to succeed: far longer
	// than the migration it waits for, so it never decides the outcome.
	pgWaitTimeout = time.Minute
	// pgWaitInterval keeps the polling quick against a real database.
	pgWaitInterval = 20 * time.Millisecond
)

// A database never migrated has no schema_migrations: behind, not an error.
func TestIntegration_WaitForSchemaOnAnEmptyDatabase(t *testing.T) {
	conn, _ := freshDatabase(t)
	err := WaitForSchema(context.Background(), conn, SchemaWaitOptions{Interval: pgWaitInterval})
	var behind *SchemaBehindError
	require.ErrorAs(t, err, &behind)
	assert.Equal(t, migratedb.NilVersion, behind.Version)
}

// One migration behind, the wait fails once its timeout passes; once the
// migration lands, a running wait returns.
func TestIntegration_WaitForSchemaReturnsOnceMigrated(t *testing.T) {
	conn, dbURL := freshDatabase(t)
	latest, err := latestMigrationVersion(migrationsFS)
	require.NoError(t, err)
	migrateTo(t, dbURL, uint(latest-1))

	err = WaitForSchema(context.Background(), conn, SchemaWaitOptions{Timeout: pgWaitInterval, Interval: pgWaitInterval})
	var behind *SchemaBehindError
	require.ErrorAs(t, err, &behind)
	assert.Equal(t, SchemaBehindError{Version: latest - 1, Want: latest}, *behind)

	done := make(chan error, 1)
	go func() {
		done <- WaitForSchema(context.Background(), conn, SchemaWaitOptions{Timeout: pgWaitTimeout, Interval: pgWaitInterval})
	}()
	require.NoError(t, MigrateUp(dbURL))
	require.NoError(t, <-done)
}
