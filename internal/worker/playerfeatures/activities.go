// Package playerfeatures holds the Temporal activities that refresh a
// season's precomputed analytics after an import changed its inputs: the
// player feature snapshot (internal/playerfeature), the player change
// radar's usage alerts (internal/usagealert) and the curiosity engine's
// player streaks (internal/curiosity).
package playerfeatures

import (
	"context"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"go.temporal.io/sdk/activity"
)

// Refresher rebuilds a season's snapshot (playerfeature.PGStore).
type Refresher interface {
	Refresh(ctx context.Context, season int, today time.Time) (playerfeature.RefreshResult, error)
}

// Activities are the player feature, usage alert and streak activities.
type Activities struct {
	Store   Refresher
	Alerts  AlertRefresher
	Streaks StreakRefresher
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// RefreshInput names the season to refresh.
type RefreshInput struct {
	// Season is the full season ID, e.g. 20262027.
	Season int `json:"season"`
}

// RefreshResult reports a refresh to the workflow.
type RefreshResult struct {
	Outcome    playerfeature.RefreshOutcome `json:"outcome"`
	SnapshotID string                       `json:"snapshotId,omitempty"`
	// Cutoff is the snapshot's cutoff (YYYY-MM-DD); empty when skipped.
	Cutoff        string `json:"cutoff,omitempty"`
	InputRevision int64  `json:"inputRevision,omitempty"`
	// CoverageComplete is false when a final game up to the cutoff has a
	// partial or missing box score.
	CoverageComplete bool `json:"coverageComplete,omitempty"`
}

// RefreshPlayerFeatures rebuilds the season's snapshot up to today (UTC)
// when the season is selected (playerfeature.PGStore.Refresh). Repeating it,
// as a Temporal retry does, reuses the snapshot of unchanged inputs.
func (a *Activities) RefreshPlayerFeatures(ctx context.Context, in RefreshInput) (RefreshResult, error) {
	refreshed, err := a.Store.Refresh(ctx, in.Season, a.today())
	if err != nil {
		return RefreshResult{}, err
	}
	result := RefreshResult{Outcome: refreshed.Outcome}
	if snap := refreshed.Snapshot; snap.ID != "" {
		result.SnapshotID = snap.ID
		result.Cutoff = snap.Cutoff.Format(time.DateOnly)
		result.InputRevision = snap.InputRevision
		result.CoverageComplete = snap.Coverage.Complete()
	}
	activity.GetLogger(ctx).Info("Refreshed player features", "season", in.Season,
		"outcome", string(result.Outcome), "cutoff", result.Cutoff, "input_revision", result.InputRevision,
		"coverage_complete", result.CoverageComplete)
	return result, nil
}

// today is the clock's time in UTC.
func (a *Activities) today() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}
