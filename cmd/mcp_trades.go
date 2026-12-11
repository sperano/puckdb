package cmd

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/tradecompare"
)

// newForecastSource builds the source the mcp-server's trade comparer and
// matchup scenarios share, so a season's preseason projection is generated
// once per process. The club schedules come from the file cache under
// dataPath; with no data path both see the games of imported days only,
// which they report.
func newForecastSource(queries *sqlcdb.Queries, pool *pgxpool.Pool, dataPath string) *tradecompare.PGSource {
	source := &tradecompare.PGSource{Queries: queries, Forecasts: forecast.NewPGStore(pool)}
	if dataPath != "" {
		source.Schedules = planner.CachedSchedules{Storage: store.NewDefaultStorage(dataPath)}
	}
	return source
}

// newTradeComparer builds the mcp-server's trade comparer.
func newTradeComparer(source *tradecompare.PGSource) *tradecompare.Service {
	return tradecompare.NewService(source)
}
