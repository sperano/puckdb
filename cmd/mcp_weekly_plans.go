package cmd

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/weekplan"
)

// newWeeklyPlanner builds the mcp-server's weekly planner. The club
// schedules come from the file cache under dataPath; with no data path the
// plans see the games of imported days only, which they report.
func newWeeklyPlanner(queries *sqlcdb.Queries, rankings *draftrank.Service, pool *pgxpool.Pool, dataPath string) *weekplan.Service {
	service := &weekplan.Service{Queries: queries, Rankings: rankings, Projections: projection.NewPGStore(pool)}
	if dataPath != "" {
		service.Schedules = planner.CachedSchedules{Storage: store.NewDefaultStorage(dataPath)}
	}
	return service
}
