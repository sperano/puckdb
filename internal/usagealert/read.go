package usagealert

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagechange"
)

const (
	// MaxReadPlayers bounds the players of one Read by player.
	MaxReadPlayers = 50
	// MaxReadAlerts bounds the alerts one Read returns, the first in rank
	// order; the others are counted in ReadResult.TruncatedAlerts.
	MaxReadAlerts = 100
)

// ErrInvalidRead is returned by Read for a request it refuses.
var ErrInvalidRead = errors.New("invalid usage alert read")

// readSnapshot reads the revision, the snapshot and its rows in one
// database snapshot, so a concurrent refresh or prune cannot mix two.
var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// ReadRequest selects the alerts of a season's latest snapshot: of up to
// MaxReadPlayers players, or of one club. Exactly one of PlayerIDs and
// TeamID is set.
type ReadRequest struct {
	Season    int     // full season ID, e.g. 20262027
	PlayerIDs []int64 // NHL player IDs
	TeamID    int64   // NHL team ID: the club of the player's latest game (a goalie's current club)
	// Category keeps one category's alerts; "" keeps both.
	Category usagechange.Category
	// IncludeExpired keeps alerts expired on Today; otherwise they are
	// only counted.
	IncludeExpired bool
	// Today is the date alerts expire against (required).
	Today time.Time
}

// ReadResult is the selected part of the season's latest snapshot with its
// freshness. When Freshness is playerfeature.FreshnessUnavailable, Snapshot
// is zero.
type ReadResult struct {
	Season    int
	Freshness playerfeature.Freshness
	// CurrentRevision and InputsChangedAt are the season's input revision
	// at the read and when an import last moved it; zero when none was
	// recorded.
	CurrentRevision int64
	InputsChangedAt time.Time
	Today           time.Time
	// Snapshot carries the snapshot's metadata and coverage, the selected
	// players' statuses and their alerts in rank order (at most
	// MaxReadAlerts).
	Snapshot Snapshot
	// ExpiredAlerts counts the selected alerts left out as expired (zero
	// with IncludeExpired); TruncatedAlerts those past MaxReadAlerts.
	ExpiredAlerts, TruncatedAlerts int
	// MissingPlayers are the requested players the snapshot did not
	// compare (no regular-season game up to the cutoff).
	MissingPlayers []int64
}

func (r ReadRequest) normalize() (ReadRequest, error) {
	if r.Season <= 0 {
		return r, fmt.Errorf("%w: a season is required", ErrInvalidRead)
	}
	if r.Today.IsZero() {
		return r, fmt.Errorf("%w: today's date is required", ErrInvalidRead)
	}
	switch r.Category {
	case "", usagechange.CategoryUsage, usagechange.CategoryProduction:
	default:
		return r, fmt.Errorf("%w: unknown category %q", ErrInvalidRead, r.Category)
	}
	players := slices.Clone(r.PlayerIDs)
	slices.Sort(players)
	players = slices.Compact(players)
	switch {
	case len(players) > 0 && r.TeamID != 0:
		return r, fmt.Errorf("%w: players or a team, not both", ErrInvalidRead)
	case r.TeamID < 0:
		return r, fmt.Errorf("%w: team %d", ErrInvalidRead, r.TeamID)
	case r.TeamID == 0 && (len(players) == 0 || len(players) > MaxReadPlayers):
		return r, fmt.Errorf("%w: %d players, want 1 to %d (or a team)", ErrInvalidRead, len(players), MaxReadPlayers)
	}
	r.PlayerIDs, r.Today = players, dateOnly(r.Today)
	return r, nil
}

// Read reads the selected players' statuses and alerts from the season's
// latest snapshot (latest cutoff, then last seen) with its freshness, all
// in one database snapshot. A season with no snapshot is
// FreshnessUnavailable, not an error. The rows are league-independent.
func (s *PGStore) Read(ctx context.Context, req ReadRequest) (ReadResult, error) {
	req, err := req.normalize()
	if err != nil {
		return ReadResult{}, err
	}
	result := ReadResult{Season: req.Season, Today: req.Today}
	err = pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		var err error
		if result.CurrentRevision, result.InputsChangedAt, err = playerfeature.ReadInputRevision(ctx, q, req.Season); err != nil {
			return err
		}
		row, err := q.GetLatestUsageAlertSnapshot(ctx, int32(req.Season))
		if errors.Is(err, pgx.ErrNoRows) {
			result.Freshness = playerfeature.FreshnessUnavailable
			return nil
		}
		if err != nil {
			return fmt.Errorf("latest snapshot: %w", err)
		}
		if result.Snapshot, err = snapshotFromRow(row); err != nil {
			return err
		}
		result.Freshness = playerfeature.FreshnessOf(row.InputRevision, result.CurrentRevision)
		return readRows(ctx, q, row.ID, req, &result.Snapshot.Set)
	})
	if err != nil {
		return ReadResult{}, fmt.Errorf("read usage alerts of season %d: %w", req.Season, err)
	}
	if result.Freshness != playerfeature.FreshnessUnavailable {
		result.selectAlerts(req)
		result.MissingPlayers = missingPlayers(req.PlayerIDs, result.Snapshot.Players)
	}
	return result, nil
}

// selectAlerts applies the category, expiry and MaxReadAlerts to the read
// alerts, which are in rank order.
func (r *ReadResult) selectAlerts(req ReadRequest) {
	kept := r.Snapshot.Alerts[:0]
	for _, a := range r.Snapshot.Alerts {
		switch {
		case req.Category != "" && a.Category != req.Category:
		case !req.IncludeExpired && a.Expired(req.Today):
			r.ExpiredAlerts++
		case len(kept) == MaxReadAlerts:
			r.TruncatedAlerts++
		default:
			kept = append(kept, a)
		}
	}
	r.Snapshot.Alerts = kept
}

// missingPlayers lists the requested players with no status.
func missingPlayers(requested []int64, players []PlayerStatus) []int64 {
	var missing []int64
	for _, id := range requested {
		if !slices.ContainsFunc(players, func(p PlayerStatus) bool { return p.PlayerID == id }) {
			missing = append(missing, id)
		}
	}
	return missing
}
