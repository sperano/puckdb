package cmd

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/tradecompare"
)

// newTradeComparer builds the mcp-server's trade comparer. The club
// schedules come from the file cache under dataPath; with no data path the
// comparisons see the games of imported days only, which they report.
func newTradeComparer(queries *sqlcdb.Queries, pool *pgxpool.Pool, dataPath string) *tradecompare.Service {
	source := &tradecompare.PGSource{Queries: queries, Forecasts: forecast.NewPGStore(pool)}
	if dataPath != "" {
		source.Schedules = planner.CachedSchedules{Storage: store.NewDefaultStorage(dataPath)}
	}
	return &tradecompare.Service{Source: source}
}
