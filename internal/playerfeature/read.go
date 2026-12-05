package playerfeature

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// MaxReadPlayers bounds the players of one Read, so a reader cannot pull a
// whole season's lines in one call.
const MaxReadPlayers = 50

// ErrInvalidRead is returned by Read for a request it refuses.
var ErrInvalidRead = errors.New("invalid player feature read")

// ReadRequest names the players and windows to read from a season's latest
// snapshot.
type ReadRequest struct {
	Season    int     // full season ID, e.g. 20262027
	PlayerIDs []int64 // NHL player IDs, 1 to MaxReadPlayers distinct ones
	Windows   []Window
}

// ReadResult is the requested part of a season's latest snapshot with its
// freshness. When Freshness is FreshnessUnavailable, Snapshot is zero.
type ReadResult struct {
	Season    int
	Freshness Freshness
	// CurrentRevision is the season's input revision at the read; zero when
	// no import was ever recorded.
	CurrentRevision int64
	// InputsChangedAt is when an import last changed the season's inputs;
	// zero when none was recorded.
	InputsChangedAt time.Time
	// Snapshot holds only the requested players' lines of the requested
	// windows, in Compute's order.
	Snapshot Snapshot
	// MissingPlayers are the requested players with no line: no regular-season
	// game played up to the cutoff (or none in a complete box score).
	MissingPlayers []int64
}

// normalize checks the request and returns its sorted distinct players and
// its windows (every window when none is named).
func (r ReadRequest) normalize() (ReadRequest, error) {
	if r.Season <= 0 {
		return r, fmt.Errorf("%w: a season is required", ErrInvalidRead)
	}
	players := slices.Clone(r.PlayerIDs)
	slices.Sort(players)
	players = slices.Compact(players)
	if len(players) == 0 || len(players) > MaxReadPlayers {
		return r, fmt.Errorf("%w: %d players, want 1 to %d", ErrInvalidRead, len(players), MaxReadPlayers)
	}
	windows := r.Windows
	if len(windows) == 0 {
		windows = Windows()
	}
	for _, w := range windows {
		if !slices.Contains(Windows(), w) {
			return r, fmt.Errorf("%w: unknown window %q", ErrInvalidRead, w)
		}
	}
	return ReadRequest{Season: r.Season, PlayerIDs: players, Windows: windows}, nil
}

// Read reads the requested players' lines from the season's latest snapshot
// (Latest's order) with its freshness, all in one database snapshot, so a
// concurrent refresh or prune cannot mix two snapshots or a revision from
// after the lines. A season with no snapshot is FreshnessUnavailable, not an
// error. The rows read are league-independent; the caller applies any
// league authorization before naming players.
func (s *PGStore) Read(ctx context.Context, req ReadRequest) (ReadResult, error) {
	req, err := req.normalize()
	if err != nil {
		return ReadResult{}, err
	}
	result := ReadResult{Season: req.Season}
	err = pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		var err error
		if result.CurrentRevision, result.InputsChangedAt, err = ReadInputRevision(ctx, q, req.Season); err != nil {
			return err
		}
		row, err := q.GetLatestPlayerFeatureSnapshot(ctx, int32(req.Season))
		if errors.Is(err, pgx.ErrNoRows) {
			result.Freshness = FreshnessUnavailable
			return nil
		}
		if err != nil {
			return fmt.Errorf("latest snapshot: %w", err)
		}
		result.Snapshot = snapshotFromRow(row)
		result.Freshness = FreshnessOf(row.InputRevision, result.CurrentRevision)
		return readLines(ctx, q, row.ID, req.PlayerIDs, &result.Snapshot.Features)
	})
	if err != nil {
		return ReadResult{}, fmt.Errorf("read player features of season %d: %w", req.Season, err)
	}
	if result.Freshness != FreshnessUnavailable {
		result.Snapshot.Features = keepWindows(result.Snapshot.Features, req.Windows)
		result.MissingPlayers = missingPlayers(req.PlayerIDs, result.Snapshot.Features)
	}
	return result, nil
}

// keepWindows drops the lines of windows not in keep.
func keepWindows(f Features, keep []Window) Features {
	f.Skaters = slices.DeleteFunc(f.Skaters, func(l SkaterLine) bool { return !slices.Contains(keep, l.Window) })
	f.Goalies = slices.DeleteFunc(f.Goalies, func(l GoalieLine) bool { return !slices.Contains(keep, l.Window) })
	return f
}

// missingPlayers lists the requested players with no line in f.
func missingPlayers(requested []int64, f Features) []int64 {
	found := make(map[int64]bool, len(requested))
	for _, l := range f.Skaters {
		found[l.PlayerID] = true
	}
	for _, l := range f.Goalies {
		found[l.PlayerID] = true
	}
	var missing []int64
	for _, id := range requested {
		if !found[id] {
			missing = append(missing, id)
		}
	}
	return missing
}
