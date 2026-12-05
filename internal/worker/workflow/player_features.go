package workflow

import (
	"github.com/sperano/puckdb/internal/worker/playerfeatures"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/workflow"
)

// refreshPlayerFeatures refreshes the season's player feature snapshot
// after a successful import (playerfeatures.Activities.RefreshPlayerFeatures,
// retried by the default policy). A refresh that still fails does not fail
// the import: the import's rows are in, its revision bump already made the
// season's snapshot read as stale, and the next import refreshes again. It
// is logged as a warning.
func refreshPlayerFeatures(ctx workflow.Context, seasonID int) {
	ctx = workflow.WithActivityOptions(ctx, shared.DefaultActivityOptions())
	var fa *playerfeatures.Activities
	var result playerfeatures.RefreshResult
	err := workflow.ExecuteActivity(ctx, fa.RefreshPlayerFeatures, playerfeatures.RefreshInput{Season: seasonID}).
		Get(ctx, &result)
	logger := workflow.GetLogger(ctx)
	if err != nil {
		logger.Warn("Player feature refresh failed; the season's snapshot stays stale", "season", seasonID, "error", err)
		return
	}
	logger.Info("Player features refreshed", "season", seasonID, "outcome", string(result.Outcome),
		"cutoff", result.Cutoff)
}
