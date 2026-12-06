package chemistry

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/replay"
)

const maxSeasonGames = 100

type Source interface {
	Timelines(context.Context, Request) ([]replay.Timeline, int, error)
}

type Service struct{ Source Source }

func (s *Service) Explore(ctx context.Context, req Request) (Result, error) {
	if s == nil || s.Source == nil {
		return Result{}, fmt.Errorf("chemistry: source is required")
	}
	timelines, eligible, err := s.Source.Timelines(ctx, req)
	if err != nil {
		return Result{}, err
	}
	return Explore(req, timelines, eligible)
}

type PGSource struct {
	pool    *pgxpool.Pool
	replays *replay.PGStore
}

func NewPGSource(pool *pgxpool.Pool) *PGSource {
	return &PGSource{pool: pool, replays: replay.NewPGStore(pool)}
}

func (s *PGSource) Timelines(ctx context.Context, req Request) ([]replay.Timeline, int, error) {
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT g.id
FROM games g JOIN game_skater_stats stats ON stats.game_id = g.id
WHERE stats.player_id = $1 AND g.season = $2 AND g.game_type = 'regular_season'
  AND g.game_state IN ('FINAL', 'OFF') AND g.game_date <= $3
ORDER BY g.id LIMIT $4`, req.PlayerID, req.Season, req.AsOf, maxSeasonGames+1)
	if err != nil {
		return nil, 0, fmt.Errorf("chemistry games: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(ids) > maxSeasonGames {
		return nil, 0, fmt.Errorf("chemistry season exceeds %d games", maxSeasonGames)
	}
	timelines := make([]replay.Timeline, 0, len(ids))
	for _, id := range ids {
		timeline, err := s.replays.Timeline(ctx, id)
		if err != nil {
			return nil, 0, fmt.Errorf("chemistry game %d: %w", id, err)
		}
		timelines = append(timelines, timeline)
	}
	return timelines, len(ids), nil
}
