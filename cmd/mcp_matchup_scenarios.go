package cmd

import (
	"context"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/tradecompare"
)

// sharedPriors serves matchupodds the forecast inputs of the trade
// comparer's source: the preseason projection (always of
// projection.DefaultConfig) generated once per process and season.
type sharedPriors struct {
	source *tradecompare.PGSource
}

func (p sharedPriors) LoadPrior(ctx context.Context, _ projection.Config, season int) (projection.Snapshot, error) {
	return p.source.Prior(ctx, season)
}

func (p sharedPriors) LoadSeason(ctx context.Context, season int) (forecast.SeasonData, error) {
	return p.source.Season(ctx, season)
}

// newMatchupScenarios builds the mcp-server's matchup scenario runner, at
// most matchupodds.MaxConcurrentScenarioRuns comparisons at once.
func newMatchupScenarios(queries *sqlcdb.Queries, source *tradecompare.PGSource) *matchupodds.Limited {
	return matchupodds.NewLimited(matchupodds.Service{
		Queries: queries, Forecasts: sharedPriors{source: source}, Schedules: source.Schedules,
		Projection: projection.DefaultConfig(),
	})
}
