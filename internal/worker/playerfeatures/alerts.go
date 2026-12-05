package playerfeatures

import (
	"context"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagealert"
	"go.temporal.io/sdk/activity"
)

// AlertRefresher rebuilds a season's usage alerts (usagealert.PGStore).
type AlertRefresher interface {
	Refresh(ctx context.Context, season int, today time.Time) (usagealert.RefreshResult, error)
}

// AlertRefreshResult reports a usage alert refresh to the workflow.
type AlertRefreshResult struct {
	Outcome    playerfeature.RefreshOutcome `json:"outcome"`
	SnapshotID string                       `json:"snapshotId,omitempty"`
	// Cutoff is the snapshot's cutoff (YYYY-MM-DD); empty when skipped.
	Cutoff        string `json:"cutoff,omitempty"`
	InputRevision int64  `json:"inputRevision,omitempty"`
	// Alerts is how many alerts the snapshot holds, expired or not.
	Alerts int `json:"alerts,omitempty"`
}

// RefreshUsageAlerts rebuilds the season's usage alerts up to today (UTC)
// with the player feature refresh rules (usagealert.PGStore.Refresh).
// Repeating it, as a Temporal retry does, reuses the snapshot of an
// unchanged detection.
func (a *Activities) RefreshUsageAlerts(ctx context.Context, in RefreshInput) (AlertRefreshResult, error) {
	refreshed, err := a.Alerts.Refresh(ctx, in.Season, a.today())
	if err != nil {
		return AlertRefreshResult{}, err
	}
	result := AlertRefreshResult{Outcome: refreshed.Outcome}
	if snap := refreshed.Snapshot; snap.ID != "" {
		result.SnapshotID = snap.ID
		result.Cutoff = snap.Cutoff.Format(time.DateOnly)
		result.InputRevision = snap.InputRevision
		result.Alerts = len(snap.Alerts)
	}
	activity.GetLogger(ctx).Info("Refreshed usage alerts", "season", in.Season,
		"outcome", string(result.Outcome), "cutoff", result.Cutoff, "input_revision", result.InputRevision,
		"alerts", result.Alerts)
	return result, nil
}
