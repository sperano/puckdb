package usagealert

import (
	"context"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// RefreshResult reports one season's refresh; the outcomes are
// playerfeature's.
type RefreshResult struct {
	Outcome playerfeature.RefreshOutcome
	// Snapshot is the snapshot stored or reused; zero when skipped.
	Snapshot Snapshot
}

// Refresh rebuilds the season's alerts after an import with the player
// feature refresh rules: a season is built when it is one of
// playerfeature.RefreshedRecentSeasons latest seasons or already holds an
// alert snapshot, up to playerfeature.RefreshCutoff. Safe to repeat: an
// unchanged detection reuses the stored snapshot, which is then fresh up to
// the revision this build read.
func (s *PGStore) Refresh(ctx context.Context, season int, today time.Time) (RefreshResult, error) {
	q := sqlcdb.New(s.pool)
	if !playerfeature.SelectedForRefresh(season, playerfeature.CurrentSeason(today)) {
		has, err := q.HasUsageAlertSnapshot(ctx, int32(season))
		if err != nil {
			return RefreshResult{}, fmt.Errorf("refresh usage alerts of season %d: %w", season, err)
		}
		if !has {
			return RefreshResult{Outcome: playerfeature.RefreshNotSelected}, nil
		}
	}
	lastGame, err := q.GetPlayerFeatureSeasonLastGameDate(ctx, int32(season))
	if err != nil {
		return RefreshResult{}, fmt.Errorf("refresh usage alerts of season %d: last game: %w", season, err)
	}
	if !lastGame.Valid {
		return RefreshResult{Outcome: playerfeature.RefreshNoGames}, nil
	}
	built, err := s.Build(ctx, season, playerfeature.RefreshCutoff(today, lastGame.Time))
	if err != nil {
		return RefreshResult{}, err
	}
	outcome := playerfeature.RefreshReused
	if built.Inserted {
		outcome = playerfeature.RefreshBuilt
	}
	return RefreshResult{Outcome: outcome, Snapshot: built.Snapshot}, nil
}
