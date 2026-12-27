package cmd

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/curiosity"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/usagealert"
	"github.com/sperano/puckdb/internal/worker/draftranking"
	"github.com/sperano/puckdb/internal/worker/playerfeatures"
	"go.temporal.io/sdk/worker"
)

// registerDraftRankingActivities registers the draft ranking refresh
// activities; the cached club schedules in storage give the baseline
// projection the target season's length.
func registerDraftRankingActivities(w worker.Worker, pool *pgxpool.Pool, storage store.Storage) {
	activities := &draftranking.Activities{Pool: pool, Schedules: planner.CachedSchedules{Storage: storage}}
	w.RegisterActivity(activities.RefreshDraftRanking)
	w.RegisterActivity(activities.CancelDraftRankingRefreshes)
}

// registerPlayerFeatureActivities registers the player feature and usage
// alert refreshes the NHL season and player log imports run after a
// successful import, and the curiosity streak refresh the NHL season import
// runs.
func registerPlayerFeatureActivities(w worker.Worker, pool *pgxpool.Pool) {
	activities := &playerfeatures.Activities{
		Store: playerfeature.NewPGStore(pool), Alerts: usagealert.NewPGStore(pool),
		Streaks: curiosity.NewPGStore(pool),
	}
	w.RegisterActivity(activities.RefreshPlayerFeatures)
	w.RegisterActivity(activities.RefreshUsageAlerts)
	w.RegisterActivity(activities.RefreshCuriosityStreaks)
}
