package winprob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/replay"
)

type PGStore struct {
	pool    *pgxpool.Pool
	replays *replay.PGStore
}

func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool, replays: replay.NewPGStore(pool)}
}

// LoadSeason builds corrected timelines of final games. It is an offline
// training path; per-game snapshots keep each replay internally consistent.
func (s *PGStore) LoadSeason(ctx context.Context, season int32, gameType string) ([]replay.Timeline, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM games WHERE season=$1 AND game_type=$2
        AND game_state IN ('FINAL','OFF') ORDER BY game_date,id`, season, gameType)
	if err != nil {
		return nil, fmt.Errorf("list win-probability games: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	timelines := make([]replay.Timeline, 0, len(ids))
	for _, id := range ids {
		timeline, loadErr := s.replays.Timeline(ctx, id)
		if loadErr != nil {
			return nil, fmt.Errorf("load training game %d: %w", id, loadErr)
		}
		timelines = append(timelines, timeline)
	}
	return timelines, nil
}

func (s *PGStore) Save(ctx context.Context, season int32, gameType string, model Model) (Publication, error) {
	if model.CalibrationSeason >= season || len(model.TrainingSeasons) == 0 {
		return Publication{}, ErrTemporalLeakage
	}
	encoded, err := json.Marshal(model)
	if err != nil {
		return Publication{}, fmt.Errorf("marshal win-probability model: %w", err)
	}
	builtAt := time.Now().UTC()
	var id int64
	err = s.pool.QueryRow(ctx, `INSERT INTO win_probability_publications
        (season,game_type,calculation_version,model_version,model_hash,training_cutoff,model,built_at)
        VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::date,$7,$8)
        ON CONFLICT (season,game_type) DO UPDATE SET calculation_version=EXCLUDED.calculation_version,
          model_version=EXCLUDED.model_version,model_hash=EXCLUDED.model_hash,
          training_cutoff=EXCLUDED.training_cutoff,model=EXCLUDED.model,built_at=EXCLUDED.built_at
        RETURNING id`, season, gameType, CalculationVersion, model.Version, model.Hash,
		model.TrainingCutoff, encoded, builtAt).Scan(&id)
	if err != nil {
		return Publication{}, fmt.Errorf("save win-probability publication: %w", err)
	}
	return Publication{ID: id, Season: season, GameType: gameType, Model: model, BuiltAt: builtAt}, nil
}

func (s *PGStore) Model(ctx context.Context, season int32, gameType string) (Model, error) {
	var encoded []byte
	err := s.pool.QueryRow(ctx, `SELECT model FROM win_probability_publications WHERE season=$1 AND game_type=$2`, season, gameType).Scan(&encoded)
	if errors.Is(err, pgx.ErrNoRows) {
		return Model{}, fmt.Errorf("%w: season %d, game type %s", ErrNotPublished, season, gameType)
	}
	if err != nil {
		return Model{}, err
	}
	var model Model
	if err = json.Unmarshal(encoded, &model); err != nil {
		return Model{}, fmt.Errorf("decode win-probability model: %w", err)
	}
	return model, nil
}
