package similarity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/semaphore"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/similarityfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagefeature"
)

const maxConcurrentFeatureLoads int64 = 1

type PGSource struct {
	pool         *pgxpool.Pool
	production   *playerfeature.PGStore
	usage        *usagefeature.PGStore
	featureLoads *semaphore.Weighted
}

func NewPGSource(pool *pgxpool.Pool) *PGSource {
	return &PGSource{
		pool: pool, production: playerfeature.NewPGStore(pool), usage: usagefeature.NewPGStore(pool),
		featureLoads: semaphore.NewWeighted(maxConcurrentFeatureLoads),
	}
}

func (s *PGSource) FeatureSet(ctx context.Context, seasons []int, asOf time.Time) (similarityfeature.Set, error) {
	if err := s.featureLoads.Acquire(ctx, 1); err != nil {
		return similarityfeature.Set{}, fmt.Errorf("wait to load similarity features: %w", err)
	}
	defer s.featureLoads.Release(1)

	input := similarityfeature.Input{AsOf: asOf}
	for _, season := range seasons {
		built, err := s.loadSeason(ctx, season, asOf)
		if err != nil {
			return similarityfeature.Set{}, err
		}
		input.Seasons = append(input.Seasons, built)
	}
	return similarityfeature.Build(input)
}

func (s *PGSource) loadSeason(ctx context.Context, season int, asOf time.Time) (similarityfeature.Season, error) {
	metadata, err := sqlcdb.New(s.pool).GetSeason(ctx, int32(season))
	if errors.Is(err, pgx.ErrNoRows) {
		return similarityfeature.Season{}, fmt.Errorf("similarity season %d is not in the seasons table", season)
	}
	if err != nil {
		return similarityfeature.Season{}, fmt.Errorf("similarity season %d: %w", season, err)
	}
	cutoff, complete := seasonCutoff(metadata.StandingsEnd, asOf)
	productionInput, err := s.production.Load(ctx, season, cutoff)
	if err != nil {
		return similarityfeature.Season{}, err
	}
	usageInput, err := s.usage.Load(ctx, season, cutoff)
	if err != nil {
		return similarityfeature.Season{}, err
	}
	if productionInput.Revision != usageInput.InputRevision {
		return similarityfeature.Season{}, fmt.Errorf("similarity season %d changed while its inputs were loading; retry", season)
	}
	production, err := playerfeature.Compute(productionInput)
	if err != nil {
		return similarityfeature.Season{}, err
	}
	usage, err := usagefeature.Extract(usageInput)
	if err != nil {
		return similarityfeature.Season{}, err
	}
	return s.assembleSeason(ctx, season, cutoff, complete, production, usage)
}

func seasonCutoff(end pgtype.Date, asOf time.Time) (time.Time, bool) {
	day := dateOnly(asOf)
	if !end.Valid {
		return day, false
	}
	seasonEnd := dateOnly(end.Time)
	if day.Before(seasonEnd) {
		return day, false
	}
	return seasonEnd, true
}

func (s *PGSource) assembleSeason(ctx context.Context, season int, cutoff time.Time, complete bool,
	production playerfeature.Features, usage usagefeature.Features) (similarityfeature.Season, error) {
	players, err := s.loadPlayers(ctx, season, cutoff, production)
	if err != nil {
		return similarityfeature.Season{}, err
	}
	skaters, goalies, err := s.loadEdge(ctx, season, complete)
	if err != nil {
		return similarityfeature.Season{}, err
	}
	return similarityfeature.Season{ID: season, Cutoff: cutoff, Players: players,
		Production: production, Usage: usage, SkaterEdge: skaters, GoalieEdge: goalies}, nil
}

func (s *PGSource) loadPlayers(ctx context.Context, season int, cutoff time.Time,
	features playerfeature.Features) ([]similarityfeature.Player, error) {
	positions, err := s.loadSkaterPositions(ctx, season, cutoff)
	if err != nil {
		return nil, err
	}
	ids := featurePlayerIDs(features)
	rows, err := s.pool.Query(ctx, `SELECT id, birth_date FROM players WHERE id = ANY($1::bigint[]) ORDER BY id`, ids)
	if err != nil {
		return nil, fmt.Errorf("similarity player profiles: %w", err)
	}
	defer rows.Close()
	return scanPlayers(rows, positions)
}

func featurePlayerIDs(features playerfeature.Features) []int64 {
	ids := make([]int64, 0, len(features.Skaters)+len(features.Goalies))
	for _, row := range features.Skaters {
		ids = append(ids, row.PlayerID)
	}
	for _, row := range features.Goalies {
		ids = append(ids, row.PlayerID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (s *PGSource) loadSkaterPositions(ctx context.Context, season int, cutoff time.Time) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `
WITH counts AS (
  SELECT gs.player_id, gs.position::text AS position, count(*) AS games
  FROM game_skater_stats gs JOIN games g ON g.id = gs.game_id
  WHERE g.season = $1 AND g.game_type = 'regular_season' AND g.game_date <= $2
    AND g.game_state IN ('FINAL', 'OFF')
  GROUP BY gs.player_id, gs.position
), ranked AS (
  SELECT *, row_number() OVER (PARTITION BY player_id ORDER BY games DESC, position) AS rank FROM counts
)
SELECT player_id, position FROM ranked WHERE rank = 1 ORDER BY player_id`, int32(season), cutoff)
	if err != nil {
		return nil, fmt.Errorf("similarity historical positions: %w", err)
	}
	defer rows.Close()
	positions := map[int64]string{}
	for rows.Next() {
		var id int64
		var position string
		if err := rows.Scan(&id, &position); err != nil {
			return nil, err
		}
		positions[id] = position
	}
	return positions, rows.Err()
}

func scanPlayers(rows pgx.Rows, positions map[int64]string) ([]similarityfeature.Player, error) {
	var players []similarityfeature.Player
	for rows.Next() {
		var id int64
		var birth pgtype.Date
		if err := rows.Scan(&id, &birth); err != nil {
			return nil, err
		}
		position := positions[id]
		if position == "" {
			position = "G"
		}
		players = append(players, similarityfeature.Player{ID: id, BirthDate: birth.Time, Position: position})
	}
	return players, rows.Err()
}

func (s *PGSource) loadEdge(ctx context.Context, season int, complete bool) ([]similarityfeature.SkaterEdge, []similarityfeature.GoalieEdge, error) {
	skaters, err := s.loadSkaterEdge(ctx, season, complete)
	if err != nil {
		return nil, nil, err
	}
	goalies, err := s.loadGoalieEdge(ctx, season, complete)
	return skaters, goalies, err
}

func (s *PGSource) loadSkaterEdge(ctx context.Context, season int, complete bool) ([]similarityfeature.SkaterEdge, error) {
	rows, err := s.pool.Query(ctx, `SELECT player_id, updated_at, top_speed_percentile,
top_shot_speed_percentile, oz_percentile FROM edge_skater_stats
WHERE season = $1 AND game_type = 'regular_season' ORDER BY player_id`, int32(season))
	if err != nil {
		return nil, fmt.Errorf("similarity skater Edge: %w", err)
	}
	defer rows.Close()
	var result []similarityfeature.SkaterEdge
	for rows.Next() {
		var row similarityfeature.SkaterEdge
		var speed, shot, zone pgtype.Float4
		if err := rows.Scan(&row.PlayerID, &row.ImportedAt, &speed, &shot, &zone); err != nil {
			return nil, err
		}
		row.RegularSeasonComplete = complete
		row.TopSpeedPercentile, row.TopShotSpeedPercentile, row.OffensiveZonePercentile = float4Pointer(speed), float4Pointer(shot), float4Pointer(zone)
		result = append(result, row)
	}
	return result, rows.Err()
}

func (s *PGSource) loadGoalieEdge(ctx context.Context, season int, complete bool) ([]similarityfeature.GoalieEdge, error) {
	rows, err := s.pool.Query(ctx, `SELECT player_id, updated_at, goal_diff_per_60_percentile,
games_above_900_percentile FROM edge_goalie_stats
WHERE season = $1 AND game_type = 'regular_season' ORDER BY player_id`, int32(season))
	if err != nil {
		return nil, fmt.Errorf("similarity goalie Edge: %w", err)
	}
	defer rows.Close()
	var result []similarityfeature.GoalieEdge
	for rows.Next() {
		var row similarityfeature.GoalieEdge
		var goalDiff, above900 pgtype.Float4
		if err := rows.Scan(&row.PlayerID, &row.ImportedAt, &goalDiff, &above900); err != nil {
			return nil, err
		}
		row.RegularSeasonComplete = complete
		row.GoalDiffPer60Percentile, row.GamesAbove900Percentile = float4Pointer(goalDiff), float4Pointer(above900)
		result = append(result, row)
	}
	return result, rows.Err()
}

func float4Pointer(value pgtype.Float4) *float64 {
	if !value.Valid {
		return nil
	}
	converted := float64(value.Float32)
	return &converted
}

func dateOnly(value time.Time) time.Time {
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
