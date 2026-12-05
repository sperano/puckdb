package cmd

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagealert"
	"github.com/sperano/puckdb/internal/worker/draftranking"
	"github.com/sperano/puckdb/internal/worker/playerfeatures"
	"go.temporal.io/sdk/worker"
)

// registerDraftRankingActivities registers the draft ranking refresh
// activities.
func registerDraftRankingActivities(w worker.Worker, pool *pgxpool.Pool) {
	activities := &draftranking.Activities{Pool: pool}
	w.RegisterActivity(activities.RefreshDraftRanking)
	w.RegisterActivity(activities.CancelDraftRankingRefreshes)
}

// registerPlayerFeatureActivities registers the player feature and usage
// alert refreshes the NHL season and player log imports run after a
// successful import.
func registerPlayerFeatureActivities(w worker.Worker, pool *pgxpool.Pool) {
	activities := &playerfeatures.Activities{
		Store: playerfeature.NewPGStore(pool), Alerts: usagealert.NewPGStore(pool),
	}
	w.RegisterActivity(activities.RefreshPlayerFeatures)
	w.RegisterActivity(activities.RefreshUsageAlerts)
}
