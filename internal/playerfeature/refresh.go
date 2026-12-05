package playerfeature

import (
	"context"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// RefreshedRecentSeasons is how many of the latest seasons, the current one
// included, a refresh builds without an existing snapshot. An older season
// is refreshed only once it has a snapshot (built by hand), so a historical
// import does not store a snapshot per season nobody reads.
const RefreshedRecentSeasons = 2

// lastSeasonMonth is the last month counted in the season that started the
// previous year (nhl.Current's July rollover).
const lastSeasonMonth = time.June

// seasonIDYears turns a start year into a full season ID (2026 → 20262027).
const seasonIDYears = 10000

// RefreshOutcome says what a refresh did.
type RefreshOutcome string

const (
	// RefreshBuilt stored a new snapshot.
	RefreshBuilt RefreshOutcome = "built"
	// RefreshReused found the snapshot of the same inputs and confirmed it
	// as current.
	RefreshReused RefreshOutcome = "reused"
	// RefreshNotSelected left a season alone: neither recent nor already
	// holding a snapshot.
	RefreshNotSelected RefreshOutcome = "not_selected"
	// RefreshNoGames left a season with no regular-season game alone.
	RefreshNoGames RefreshOutcome = "no_games"
)

// RefreshResult reports one season's refresh.
type RefreshResult struct {
	Outcome RefreshOutcome
	// Snapshot is the snapshot stored or reused; zero when skipped.
	Snapshot Snapshot
}

// CurrentSeason is the full ID of the season today belongs to: from July,
// the season starting that year.
func CurrentSeason(today time.Time) int {
	year := today.Year()
	if today.Month() <= lastSeasonMonth {
		year--
	}
	return year*seasonIDYears + year + 1
}

// SelectedForRefresh reports whether a refresh builds season without a
// snapshot: one of the RefreshedRecentSeasons latest seasons up to current.
// Other refreshed analytics (internal/usagealert) select seasons the same
// way.
func SelectedForRefresh(season, current int) bool {
	startYear, currentStartYear := season/seasonIDYears, current/seasonIDYears
	return startYear <= currentStartYear && startYear > currentStartYear-RefreshedRecentSeasons
}

// RefreshCutoff is today, or the season's last regular-season game date
// when that is earlier, so a finished season keeps one cutoff and its
// rebuilds reuse one snapshot.
func RefreshCutoff(today, lastGame time.Time) time.Time {
	today = dateOnly(today)
	if lastGame.Before(today) {
		return dateOnly(lastGame)
	}
	return today
}

// Refresh rebuilds the season's snapshot after an import, up to
// RefreshCutoff, when the season is selected (recent, or holding a snapshot
// already). It is safe to repeat: unchanged inputs reuse the stored
// snapshot, which is then fresh up to the revision this build read.
func (s *PGStore) Refresh(ctx context.Context, season int, today time.Time) (RefreshResult, error) {
	q := sqlcdb.New(s.pool)
	if !SelectedForRefresh(season, CurrentSeason(today)) {
		has, err := q.HasPlayerFeatureSnapshot(ctx, int32(season))
		if err != nil {
			return RefreshResult{}, fmt.Errorf("refresh player features of season %d: %w", season, err)
		}
		if !has {
			return RefreshResult{Outcome: RefreshNotSelected}, nil
		}
	}
	lastGame, err := q.GetPlayerFeatureSeasonLastGameDate(ctx, int32(season))
	if err != nil {
		return RefreshResult{}, fmt.Errorf("refresh player features of season %d: last game: %w", season, err)
	}
	if !lastGame.Valid {
		return RefreshResult{Outcome: RefreshNoGames}, nil
	}
	built, err := s.Build(ctx, season, RefreshCutoff(today, lastGame.Time))
	if err != nil {
		return RefreshResult{}, err
	}
	outcome := RefreshReused
	if built.Inserted {
		outcome = RefreshBuilt
	}
	return RefreshResult{Outcome: outcome, Snapshot: built.Snapshot}, nil
}
