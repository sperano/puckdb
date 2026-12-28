package database

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"
	"time"

	migratedb "github.com/golang-migrate/migrate/v4/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sperano/puckdb/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testWantVersion  = 54
	testWaitTimeout  = 10 * time.Second
	testWaitInterval = time.Second
	// testWaitPolls is how many reads a wait of testWaitTimeout makes:
	// one at the start, then one after each interval.
	testWaitPolls = int(testWaitTimeout/testWaitInterval) + 1
)

var errTestReadFailed = errors.New("connection reset")

// fakeSchema answers reads from states in turn (the last one repeated) and
// advances its clock by each sleep, so a wait never really sleeps.
type fakeSchema struct {
	states  []schemaState
	err     error
	reads   int
	clock   time.Time
	slept   []time.Duration
	sleepFn func(ctx context.Context) error
}

func (f *fakeSchema) waiter() schemaWaiter {
	return schemaWaiter{
		read: func(context.Context) (schemaState, error) {
			f.reads++
			if f.err != nil {
				return schemaState{}, f.err
			}
			i := min(f.reads-1, len(f.states)-1)
			return f.states[i], nil
		},
		now: func() time.Time { return f.clock },
		sleep: func(ctx context.Context, d time.Duration) error {
			f.slept = append(f.slept, d)
			if f.sleepFn != nil {
				if err := f.sleepFn(ctx); err != nil {
					return err
				}
			}
			f.clock = f.clock.Add(d)
			return nil
		},
	}
}

func testWaitOptions() SchemaWaitOptions {
	return SchemaWaitOptions{Timeout: testWaitTimeout, Interval: testWaitInterval}
}

func TestSchemaWaitReadyAtOnce(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version int
	}{
		{"equal", testWantVersion},
		{"ahead: a newer release migrated", testWantVersion + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeSchema{states: []schemaState{{Version: tc.version}}}
			require.NoError(t, f.waiter().wait(context.Background(), testWantVersion, testWaitOptions()))
			assert.Equal(t, 1, f.reads)
			assert.Empty(t, f.slept)
		})
	}
}

// Behind, dirty (the migration running) and never migrated all wait, and
// the wait returns at the first read that is ready.
func TestSchemaWaitWaitsUntilMigrated(t *testing.T) {
	f := &fakeSchema{states: []schemaState{
		{Version: migratedb.NilVersion},
		{Version: testWantVersion - 1},
		{Version: testWantVersion, Dirty: true},
		{Version: testWantVersion},
	}}
	require.NoError(t, f.waiter().wait(context.Background(), testWantVersion, testWaitOptions()))
	assert.Equal(t, 4, f.reads)
	assert.Equal(t, []time.Duration{testWaitInterval, testWaitInterval, testWaitInterval}, f.slept)
}

func TestSchemaWaitTimesOutBehind(t *testing.T) {
	f := &fakeSchema{states: []schemaState{{Version: testWantVersion - 1}}}
	err := f.waiter().wait(context.Background(), testWantVersion, testWaitOptions())
	var behind *SchemaBehindError
	require.ErrorAs(t, err, &behind)
	assert.Equal(t, SchemaBehindError{Version: testWantVersion - 1, Want: testWantVersion}, *behind)
	assert.ErrorIs(t, err, ErrSchemaBehind)
	assert.EqualError(t, err, "schema not ready after 10s: database schema is behind this binary: "+
		"recorded migration version 53, this binary needs 54 (migrations run in the worker's db-migrate init container, or `puckdb db migrate`)")
	assert.Equal(t, testWaitPolls, f.reads)
}

// A state still dirty at the deadline is the failed migration the
// force-version runbook repairs.
func TestSchemaWaitTimesOutDirty(t *testing.T) {
	f := &fakeSchema{states: []schemaState{{Version: testWantVersion, Dirty: true}}}
	err := f.waiter().wait(context.Background(), testWantVersion, testWaitOptions())
	var dirty *DirtyMigrationError
	require.ErrorAs(t, err, &dirty)
	assert.Equal(t, testWantVersion, dirty.Version)
	assert.NotErrorIs(t, err, ErrSchemaBehind)
}

func TestSchemaWaitZeroTimeoutChecksOnce(t *testing.T) {
	f := &fakeSchema{states: []schemaState{{Version: migratedb.NilVersion}}}
	err := f.waiter().wait(context.Background(), testWantVersion, SchemaWaitOptions{Interval: testWaitInterval})
	var behind *SchemaBehindError
	require.ErrorAs(t, err, &behind)
	assert.Equal(t, migratedb.NilVersion, behind.Version)
	assert.Equal(t, 1, f.reads)
	assert.Empty(t, f.slept)
}

func TestSchemaWaitFailsAtOnceOnAReadError(t *testing.T) {
	f := &fakeSchema{err: errTestReadFailed}
	err := f.waiter().wait(context.Background(), testWantVersion, testWaitOptions())
	require.ErrorIs(t, err, errTestReadFailed)
	assert.EqualError(t, err, "read the schema version: connection reset")
	assert.Equal(t, 1, f.reads)
	assert.Empty(t, f.slept)
}

func TestSchemaWaitStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeSchema{
		states: []schemaState{{Version: testWantVersion - 1}},
		sleepFn: func(ctx context.Context) error {
			cancel()
			return ctx.Err()
		},
	}
	err := f.waiter().wait(ctx, testWantVersion, testWaitOptions())
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, f.reads)
}

func TestSleepContextReturnsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, sleepContext(ctx, time.Hour), context.Canceled)
}

// row is a pgx.Row answering one Scan.
type row struct {
	version int
	dirty   bool
	err     error
}

func (r row) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*dest[0].(*int) = r.version
	*dest[1].(*bool) = r.dirty
	return nil
}

type rowQuerier struct {
	row row
	sql string
}

func (q *rowQuerier) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	q.sql = sql
	return q.row
}

func TestReadSchemaState(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  row
		want schemaState
	}{
		{"recorded", row{version: 12, dirty: true}, schemaState{Version: 12, Dirty: true}},
		{"no row", row{err: pgx.ErrNoRows}, schemaState{Version: migratedb.NilVersion}},
		{"no table", row{err: &pgconn.PgError{Code: sqlStateUndefinedTable}}, schemaState{Version: migratedb.NilVersion}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := &rowQuerier{row: tc.row}
			got, err := readSchemaState(context.Background(), q)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, readSchemaStateSQL, q.sql)
		})
	}
}

// Any other PostgreSQL error, an undefined column included, is no "not
// migrated yet": the version table is golang-migrate's, not the release's.
func TestReadSchemaStateReturnsOtherErrors(t *testing.T) {
	permission := &pgconn.PgError{Code: "42501"}
	_, err := readSchemaState(context.Background(), &rowQuerier{row: row{err: permission}})
	require.ErrorIs(t, err, permission)
}

func TestLatestMigrationVersion(t *testing.T) {
	got, err := latestMigrationVersion(fstest.MapFS{
		"migrations/000001_a.up.sql":   {Data: []byte("SELECT 1")},
		"migrations/000001_a.down.sql": {Data: []byte("SELECT 1")},
		"migrations/000007_b.up.sql":   {Data: []byte("SELECT 1")},
		"migrations/000007_b.down.sql": {Data: []byte("SELECT 1")},
		"migrations/000003_c.up.sql":   {Data: []byte("SELECT 1")},
		"migrations/000003_c.down.sql": {Data: []byte("SELECT 1")},
	})
	require.NoError(t, err)
	assert.Equal(t, 7, got)
}

// The embedded migrations end at the version app_members introduced, or
// later: the wait must cover the table whose absence crashed the api.
func TestLatestEmbeddedMigrationVersionCoversAppMembers(t *testing.T) {
	got, err := latestMigrationVersion(migrationsFS)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, got, appMembersVersion)
}

func TestDefaultSchemaWaitOptions(t *testing.T) {
	assert.Equal(t, SchemaWaitOptions{Timeout: 25 * time.Second, Interval: time.Second}, DefaultSchemaWaitOptions())
	assert.Equal(t, config.DefaultSchemaWaitInterval, DefaultSchemaWaitOptions().Interval)
}
