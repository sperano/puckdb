package tradecompare

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/trade"
)

// Queries is the database access PGSource needs; *sqlcdb.Queries satisfies
// it.
type Queries interface {
	trade.Queries
	ListYahooLeaguePlayersWithNHL(ctx context.Context, leagueKey string) ([]sqlcdb.ListYahooLeaguePlayersWithNHLRow, error)
}

// ForecastStore loads the forecast's prior and games; *forecast.PGStore
// satisfies it.
type ForecastStore interface {
	LoadPrior(ctx context.Context, cfg projection.Config, season int) (projection.Snapshot, error)
	LoadSeason(ctx context.Context, season int) (forecast.SeasonData, error)
}

// PGSource reads PostgreSQL and the cached club schedules. The preseason
// projection of a season is generated once per process and kept: it reads
// only the history before the season, which the season's imports do not
// change.
type PGSource struct {
	Queries   Queries
	Forecasts ForecastStore
	// Schedules gives the clubs' future games; nil leaves the games of
	// imported days only (the report's Schedule says so).
	Schedules planner.ScheduleSource

	mu     sync.Mutex
	priors map[int]projection.Snapshot
}

// Constraints reads the league's rules snapshot.
func (s *PGSource) Constraints(ctx context.Context, season, leagueID int) (planner.Constraints, error) {
	snapshot, err := draft.LoadRulesSnapshot(ctx, s.Queries, season, leagueID)
	if err != nil {
		return planner.Constraints{}, err
	}
	return planner.ConstraintsFor(snapshot), nil
}

// LoadTrade loads the trade with the source's schedules.
func (s *PGSource) LoadTrade(ctx context.Context, req trade.Request) (trade.Loaded, error) {
	req.Schedules = s.Schedules
	return trade.Load(ctx, s.Queries, req)
}

// Pool reads the league's player pool.
func (s *PGSource) Pool(ctx context.Context, leagueKey string) ([]PoolPlayer, error) {
	rows, err := s.Queries.ListYahooLeaguePlayersWithNHL(ctx, leagueKey)
	if err != nil {
		return nil, fmt.Errorf("load the player pool of league %s: %w", leagueKey, err)
	}
	out := make([]PoolPlayer, 0, len(rows))
	for _, row := range rows {
		out = append(out, PoolPlayer{
			YahooPlayerID: int(row.PlayerID), NHLPlayerID: row.NhlPlayerID.Int64, Name: row.FullName,
			Team: row.EditorialTeamAbbr, Positions: row.EligiblePositions,
		})
	}
	return out, nil
}

// Prior returns the season's preseason projection, generated on first use.
// A season the database does not know is ErrNoProjection.
func (s *PGSource) Prior(ctx context.Context, season int) (projection.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior, ok := s.priors[season]; ok {
		return prior, nil
	}
	prior, err := s.Forecasts.LoadPrior(ctx, projection.DefaultConfig(), season)
	if errors.Is(err, pgx.ErrNoRows) {
		return projection.Snapshot{}, fmt.Errorf("season %d: %w: the season is not imported (%w)", season, ErrNoProjection, err)
	}
	if err != nil {
		return projection.Snapshot{}, fmt.Errorf("preseason projection of season %d: %w", season, err)
	}
	if s.priors == nil {
		s.priors = map[int]projection.Snapshot{}
	}
	s.priors[season] = prior
	return prior, nil
}

// Season reads the season's completed regular-season games.
func (s *PGSource) Season(ctx context.Context, season int) (forecast.SeasonData, error) {
	return s.Forecasts.LoadSeason(ctx, season)
}
