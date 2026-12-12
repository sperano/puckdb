package playerfeatures

import (
	"context"

	"github.com/sperano/puckdb/internal/curiosity"
	"go.temporal.io/sdk/activity"
)

// StreakRefresher rebuilds a season's stored player streaks
// (curiosity.PGStore).
type StreakRefresher interface {
	RefreshStreaks(ctx context.Context, season int) ([]curiosity.StreakBuild, error)
}

// StreakRefreshResult reports a streak refresh to the workflow.
type StreakRefreshResult struct {
	// Streaks counts the stored streaks over both game types.
	Streaks int `json:"streaks"`
	// FinalGames counts the final games read over both game types.
	FinalGames int `json:"finalGames"`
}

// RefreshCuriosityStreaks rebuilds the season's stored player streaks of
// the curiosity engine, both game types (curiosity.PGStore.RefreshStreaks).
// Repeating it, as a Temporal retry does, rebuilds the same streaks.
func (a *Activities) RefreshCuriosityStreaks(ctx context.Context, in RefreshInput) (StreakRefreshResult, error) {
	builds, err := a.Streaks.RefreshStreaks(ctx, in.Season)
	if err != nil {
		return StreakRefreshResult{}, err
	}
	var result StreakRefreshResult
	for _, b := range builds {
		result.Streaks += b.Streaks
		result.FinalGames += b.FinalGames
	}
	activity.GetLogger(ctx).Info("Refreshed curiosity streaks", "season", in.Season,
		"streaks", result.Streaks, "final_games", result.FinalGames)
	return result, nil
}
