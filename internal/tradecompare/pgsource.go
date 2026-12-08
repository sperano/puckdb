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
	priors map[int]*priorLoad
}

// priorLoad is one season's preseason projection, loaded or loading: done
// closes once prior and err are set. A failed load is dropped from the
// cache, so the next call loads again.
type priorLoad struct {
	done  chan struct{}
	prior projection.Snapshot
	err   error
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
// A season the database does not know is ErrNoProjection. The load runs
// outside the lock: a call for another season, or for one already loaded,
// never waits for it, and a call waiting for the same season's load returns
// once its context ends. A waiter whose load failed loads again itself, so
// it never returns another caller's cancellation.
func (s *PGSource) Prior(ctx context.Context, season int) (projection.Snapshot, error) {
	for {
		load, leader := s.priorLoadOf(season)
		if leader {
			return s.runPriorLoad(ctx, season, load)
		}
		select {
		case <-ctx.Done():
			return projection.Snapshot{}, ctx.Err()
		case <-load.done:
		}
		if load.err == nil {
			return load.prior, nil
		}
	}
}

// priorLoadOf returns the season's load, and whether the caller must run it
// (no other call loaded it or is loading it).
func (s *PGSource) priorLoadOf(season int) (*priorLoad, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if load, ok := s.priors[season]; ok {
		return load, false
	}
	if s.priors == nil {
		s.priors = map[int]*priorLoad{}
	}
	load := &priorLoad{done: make(chan struct{})}
	s.priors[season] = load
	return load, true
}

func (s *PGSource) runPriorLoad(ctx context.Context, season int, load *priorLoad) (projection.Snapshot, error) {
	load.prior, load.err = s.loadPrior(ctx, season)
	if load.err != nil {
		s.mu.Lock()
		delete(s.priors, season)
		s.mu.Unlock()
	}
	close(load.done)
	return load.prior, load.err
}

func (s *PGSource) loadPrior(ctx context.Context, season int) (projection.Snapshot, error) {
	prior, err := s.Forecasts.LoadPrior(ctx, projection.DefaultConfig(), season)
	if errors.Is(err, pgx.ErrNoRows) {
		return projection.Snapshot{}, fmt.Errorf("season %d: %w: the season is not imported (%w)", season, ErrNoProjection, err)
	}
	if err != nil {
		return projection.Snapshot{}, fmt.Errorf("preseason projection of season %d: %w", season, err)
	}
	return prior, nil
}

// Season reads the season's completed regular-season games.
func (s *PGSource) Season(ctx context.Context, season int) (forecast.SeasonData, error) {
	return s.Forecasts.LoadSeason(ctx, season)
}
