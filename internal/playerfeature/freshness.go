package playerfeature

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Freshness is how a read snapshot relates to the season's current inputs.
type Freshness string

const (
	// FreshnessFresh: no import changed the season's inputs since the
	// snapshot's build read them.
	FreshnessFresh Freshness = "fresh"
	// FreshnessStale: an import may have changed the inputs since; the
	// snapshot is served as it is until the next refresh replaces or
	// confirms it.
	FreshnessStale Freshness = "stale"
	// FreshnessUnavailable: the season has no snapshot.
	FreshnessUnavailable Freshness = "unavailable"
)

// FreshnessOf compares the input revision a snapshot was built from with the
// season's current one. Every analytics snapshot built from the season's
// imported games (internal/usagealert too) shares this revision.
func FreshnessOf(snapshotRevision, currentRevision int64) Freshness {
	if snapshotRevision < currentRevision {
		return FreshnessStale
	}
	return FreshnessFresh
}

// MarkInputsChanged records that an import may have changed the season's
// feature inputs (its games or their box-score rows): it bumps the season's
// input revision, which makes every snapshot built before stale. Call it
// after the import's writes are committed, never before: a build reading
// the old rows must not read the new revision.
func (s *PGStore) MarkInputsChanged(ctx context.Context, season int) error {
	if err := sqlcdb.New(s.pool).BumpPlayerFeatureInputRevision(ctx, int32(season)); err != nil {
		return fmt.Errorf("mark player feature inputs of season %d changed: %w", season, err)
	}
	return nil
}

// ReadInputRevision reads the season's input revision and when it last
// moved through q (a transaction's, to read it in the same snapshot as the
// rows it describes); zero values when no import was ever recorded.
func ReadInputRevision(ctx context.Context, q *sqlcdb.Queries, season int) (int64, time.Time, error) {
	row, err := q.GetPlayerFeatureInputRevision(ctx, int32(season))
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, time.Time{}, nil
	}
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("read input revision: %w", err)
	}
	return row.Revision, row.ChangedAt.Time, nil
}
