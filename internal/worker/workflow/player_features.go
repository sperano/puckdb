package workflow

import (
	"github.com/sperano/puckdb/internal/worker/playerfeatures"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/workflow"
)

// refreshPlayerFeatures refreshes the season's precomputed analytics after
// a successful import, each retried by the default policy: the player
// feature snapshot (playerfeatures.Activities.RefreshPlayerFeatures), then
// the usage alerts (RefreshUsageAlerts), which runs whatever the first
// did. A refresh that still fails does not fail the import: the import's
// rows are in, its revision bump already made the season's snapshots read
// as stale, and the next import refreshes again. It is logged as a
// warning.
func refreshPlayerFeatures(ctx workflow.Context, seasonID int) {
	ctx = workflow.WithActivityOptions(ctx, shared.DefaultActivityOptions())
	var fa *playerfeatures.Activities
	in := playerfeatures.RefreshInput{Season: seasonID}
	logger := workflow.GetLogger(ctx)

	var features playerfeatures.RefreshResult
	if err := workflow.ExecuteActivity(ctx, fa.RefreshPlayerFeatures, in).Get(ctx, &features); err != nil {
		logger.Warn("Player feature refresh failed; the season's snapshot stays stale", "season", seasonID, "error", err)
	} else {
		logger.Info("Player features refreshed", "season", seasonID, "outcome", string(features.Outcome),
			"cutoff", features.Cutoff)
	}

	var alerts playerfeatures.AlertRefreshResult
	if err := workflow.ExecuteActivity(ctx, fa.RefreshUsageAlerts, in).Get(ctx, &alerts); err != nil {
		logger.Warn("Usage alert refresh failed; the season's alerts stay stale", "season", seasonID, "error", err)
		return
	}
	logger.Info("Usage alerts refreshed", "season", seasonID, "outcome", string(alerts.Outcome),
		"cutoff", alerts.Cutoff, "alerts", alerts.Alerts)
}

// refreshCuriosityStreaks rebuilds the season's stored player streaks
// (playerfeatures.Activities.RefreshCuriosityStreaks) after a successful
// NHL season import, whose box scores they read, and after a regular-season
// player log import, whose revision bump marks the stored builds stale. Like the other refreshes,
// a failure only logs a warning: the season's build stays as it was, read
// as stale once the import moved its input revision.
func refreshCuriosityStreaks(ctx workflow.Context, seasonID int) {
	ctx = workflow.WithActivityOptions(ctx, shared.DefaultActivityOptions())
	var fa *playerfeatures.Activities
	var result playerfeatures.StreakRefreshResult
	in := playerfeatures.RefreshInput{Season: seasonID}
	if err := workflow.ExecuteActivity(ctx, fa.RefreshCuriosityStreaks, in).Get(ctx, &result); err != nil {
		workflow.GetLogger(ctx).Warn("Curiosity streak refresh failed; the season's streaks stay as they were",
			"season", seasonID, "error", err)
		return
	}
	workflow.GetLogger(ctx).Info("Curiosity streaks refreshed", "season", seasonID, "streaks", result.Streaks)
}
