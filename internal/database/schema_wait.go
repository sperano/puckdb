package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	migratedb "github.com/golang-migrate/migrate/v4/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"
	"github.com/sperano/puckdb/internal/config"
)

// sqlStateUndefinedTable is PostgreSQL's "relation does not exist": the
// version table golang-migrate creates on its first run is not there yet.
const sqlStateUndefinedTable = "42P01"

// readSchemaStateSQL reads golang-migrate's version row, in the search path's
// schema as the migrator writes it. A plain SELECT: it never creates the
// table nor takes the migration lock, unlike opening the migrate driver.
const readSchemaStateSQL = `SELECT version, dirty FROM schema_migrations LIMIT 1`

// ErrSchemaBehind reports a database whose recorded migration version is
// below the newest migration this binary embeds.
var ErrSchemaBehind = errors.New("database schema is behind this binary")

// SchemaWaitOptions bound WaitForSchema.
type SchemaWaitOptions struct {
	// Timeout is how long to wait for the schema; 0 checks once.
	Timeout time.Duration
	// Interval is the pause between two reads of the version.
	Interval time.Duration
}

// DefaultSchemaWaitOptions returns the settings the flags default to.
func DefaultSchemaWaitOptions() SchemaWaitOptions {
	return SchemaWaitOptions{
		Timeout:  time.Duration(config.DefaultSchemaWaitSeconds) * time.Second,
		Interval: config.DefaultSchemaWaitInterval,
	}
}

// RowQuerier is the part of a pgx pool or connection WaitForSchema reads
// through.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// schemaState is the recorded migration state. Version is
// migratedb.NilVersion when the version table is missing or empty.
type schemaState struct {
	Version int
	Dirty   bool
}

// SchemaBehindError is ErrSchemaBehind with the versions involved.
// Version is migratedb.NilVersion when nothing was ever migrated.
type SchemaBehindError struct {
	Version int
	Want    int
}

func (e *SchemaBehindError) Error() string {
	return fmt.Sprintf("%v: recorded migration version %d, this binary needs %d (migrations run in the worker's db-migrate init container, or `puckdb db migrate`)",
		ErrSchemaBehind, e.Version, e.Want)
}

func (e *SchemaBehindError) Unwrap() error { return ErrSchemaBehind }

// WaitForSchema returns once the database's recorded migration version is at
// least the newest migration this binary embeds, and clean. A database
// ahead of the binary is ready: an older pod keeps running after a newer
// release migrated. While the version is behind, dirty (a migration is
// running) or not recorded yet, it logs a warning and reads again every
// opts.Interval, up to opts.Timeout; then it fails with SchemaBehindError,
// or DirtyMigrationError when the state is still dirty. Any other read
// error fails at once.
func WaitForSchema(ctx context.Context, q RowQuerier, opts SchemaWaitOptions) error {
	want, err := latestMigrationVersion(migrationsFS)
	if err != nil {
		return err
	}
	w := schemaWaiter{
		read:  func(ctx context.Context) (schemaState, error) { return readSchemaState(ctx, q) },
		now:   time.Now,
		sleep: sleepContext,
	}
	return w.wait(ctx, want, opts)
}

// schemaWaiter is WaitForSchema's loop with its clock and reads injected,
// so tests run it without a database or a real sleep.
type schemaWaiter struct {
	read  func(context.Context) (schemaState, error)
	now   func() time.Time
	sleep func(context.Context, time.Duration) error
}

func (w schemaWaiter) wait(ctx context.Context, want int, opts SchemaWaitOptions) error {
	deadline := w.now().Add(opts.Timeout)
	for {
		state, err := w.read(ctx)
		if err != nil {
			return fmt.Errorf("read the schema version: %w", err)
		}
		notReady := schemaNotReady(state, want)
		if notReady == nil {
			return nil
		}
		if !w.now().Before(deadline) {
			return fmt.Errorf("schema not ready after %s: %w", opts.Timeout, notReady)
		}
		log.Warn().Int("version", state.Version).Bool("dirty", state.Dirty).Int("want_version", want).
			Dur("interval", opts.Interval).Msg("database schema not migrated yet; waiting")
		if err := w.sleep(ctx, opts.Interval); err != nil {
			return fmt.Errorf("wait for the schema: %w", err)
		}
	}
}

// schemaNotReady says why state does not serve a binary needing want, nil
// when it does.
func schemaNotReady(state schemaState, want int) error {
	if state.Dirty {
		return &DirtyMigrationError{Version: state.Version}
	}
	if state.Version < want {
		return &SchemaBehindError{Version: state.Version, Want: want}
	}
	return nil
}

// readSchemaState reads the version row; a missing table or row is
// "nothing migrated yet".
func readSchemaState(ctx context.Context, q RowQuerier) (schemaState, error) {
	var state schemaState
	err := q.QueryRow(ctx, readSchemaStateSQL).Scan(&state.Version, &state.Dirty)
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows),
		errors.As(err, &pgErr) && pgErr.Code == sqlStateUndefinedTable:
		return schemaState{Version: migratedb.NilVersion}, nil
	case err != nil:
		return schemaState{}, err
	}
	return state, nil
}

// latestMigrationVersion is the newest migration version fsys defines.
func latestMigrationVersion(fsys fs.FS) (int, error) {
	src, err := openSource(fsys)
	if err != nil {
		return 0, err
	}
	defer closeQuietly("migration source", src.Close)

	version, err := src.First()
	if err != nil {
		return 0, fmt.Errorf("read the first migration: %w", err)
	}
	for {
		next, err := src.Next(version)
		if errors.Is(err, fs.ErrNotExist) {
			return int(version), nil
		}
		if err != nil {
			return 0, fmt.Errorf("read the migration after %d: %w", version, err)
		}
		version = next
	}
}

// sleepContext pauses for d, or until ctx ends.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
