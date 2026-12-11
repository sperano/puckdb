package xgpublish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/xgfeature"
)

type PGStore struct{ pool *pgxpool.Pool }

var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// Save replaces one season's materialization in a transaction. A corrected
// source event therefore cannot leave old shots or aggregates behind.
func (s *PGStore) Save(ctx context.Context, p Publication) (Metadata, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Metadata{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	coverage, err := json.Marshal(p.Metadata.Coverage)
	if err != nil {
		return Metadata{}, err
	}
	model, err := json.Marshal(p.Model)
	if err != nil {
		return Metadata{}, err
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO xg_publications
        (season, game_type, calculation_version, feature_version, feature_hash, model_version, model_hash,
         training_cutoff, source_max_game_date, coverage, model, built_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::date,NULLIF($9,'')::date,$10,$11,$12)
        ON CONFLICT (season, game_type) DO UPDATE SET
          calculation_version=EXCLUDED.calculation_version, feature_version=EXCLUDED.feature_version,
          feature_hash=EXCLUDED.feature_hash, model_version=EXCLUDED.model_version, model_hash=EXCLUDED.model_hash,
          training_cutoff=EXCLUDED.training_cutoff, source_max_game_date=EXCLUDED.source_max_game_date,
          coverage=EXCLUDED.coverage, model=EXCLUDED.model, built_at=EXCLUDED.built_at
        RETURNING id`, p.Metadata.Season, p.Metadata.GameType, Version, p.Metadata.FeatureVersion,
		p.Metadata.FeatureHash, p.Metadata.ModelVersion, p.Metadata.ModelHash, p.Metadata.TrainingCutoff,
		p.Metadata.SourceMaxGameDate, coverage, model, p.Metadata.BuiltAt).Scan(&id)
	if err != nil {
		return Metadata{}, fmt.Errorf("save xg publication: %w", err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM xg_shots WHERE publication_id=$1`, id); err != nil {
		return Metadata{}, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM xg_quality WHERE publication_id=$1`, id); err != nil {
		return Metadata{}, err
	}
	batch := &pgx.Batch{}
	for _, shot := range p.Shots {
		exclusions, marshalErr := json.Marshal(shot.Exclusions)
		if marshalErr != nil {
			return Metadata{}, marshalErr
		}
		var x, y *float64
		if shot.Location != nil {
			x, y = &shot.Location.X, &shot.Location.Y
		}
		batch.Queue(`INSERT INTO xg_shots (publication_id,game_id,event_id,game_date,period,clock,team_id,
            shooter_id,goalie_id,shot_type,x,y,goal,empty_net,expected_goal,exclusions)
            VALUES ($1,$2,$3,$4::date,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, id, shot.GameID,
			shot.EventID, shot.GameDate, shot.Period, shot.Clock, shot.TeamID, shot.ShooterID, shot.GoalieID,
			shot.ShotType, x, y, shot.Goal, shot.EmptyNet, shot.ExpectedGoal, exclusions)
	}
	for _, q := range p.Games {
		queueQuality(batch, id, "game", q)
	}
	for _, q := range p.Players {
		queueQuality(batch, id, "player", q)
	}
	results := tx.SendBatch(ctx, batch)
	if err = results.Close(); err != nil {
		return Metadata{}, fmt.Errorf("save xg rows: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return Metadata{}, err
	}
	p.Metadata.ID = id
	return p.Metadata, nil
}

func queueQuality(batch *pgx.Batch, id int64, scope string, q Quality) {
	batch.Queue(`INSERT INTO xg_quality (publication_id,scope,game_id,player_id,team_id,role,attempts,goals,expected_goals,goals_above_expected)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, scope, q.GameID, q.PlayerID, q.TeamID, q.Role,
		q.Attempts, q.Goals, q.ExpectedGoals, q.GoalsAboveExpected)
}

func (s *PGStore) ReadShots(ctx context.Context, req ShotRequest) (ShotResult, error) {
	if req.Limit <= 0 || req.Limit > MaxReadShots {
		return ShotResult{}, ErrInvalidLimit
	}
	var result ShotResult
	err := pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		var err error
		result, err = readShots(ctx, tx, req)
		return err
	})
	if err != nil {
		return ShotResult{}, err
	}
	return result, nil
}

func readShots(ctx context.Context, tx pgx.Tx, req ShotRequest) (ShotResult, error) {
	meta, err := metadata(ctx, tx, req.Season, req.GameType)
	if err != nil {
		return ShotResult{}, err
	}
	rows, err := tx.Query(ctx, `SELECT game_id,event_id,game_date::text,period,clock,team_id,shooter_id,goalie_id,
        shot_type,x,y,goal,empty_net,expected_goal,exclusions FROM xg_shots
        WHERE publication_id=$1 AND ($2::bigint=0 OR game_id=$2)
          AND ($3::bigint=0 OR shooter_id=$3 OR goalie_id=$3)
		ORDER BY game_id,event_id LIMIT $4`, meta.ID, req.GameID, req.PlayerID, req.Limit+1)
	if err != nil {
		return ShotResult{}, err
	}
	defer rows.Close()
	result := ShotResult{Metadata: meta}
	for rows.Next() {
		var shot Shot
		var x, y *float64
		var exclusions []byte
		if err = rows.Scan(&shot.GameID, &shot.EventID, &shot.GameDate, &shot.Period, &shot.Clock, &shot.TeamID,
			&shot.ShooterID, &shot.GoalieID, &shot.ShotType, &x, &y, &shot.Goal, &shot.EmptyNet, &shot.ExpectedGoal, &exclusions); err != nil {
			return ShotResult{}, err
		}
		if x != nil && y != nil {
			shot.Location = &xgfeature.Point{X: *x, Y: *y}
		}
		if err = json.Unmarshal(exclusions, &shot.Exclusions); err != nil {
			return ShotResult{}, err
		}
		result.Shots = append(result.Shots, shot)
	}
	if err = rows.Err(); err != nil {
		return ShotResult{}, err
	}
	if len(result.Shots) > req.Limit {
		result.Shots = result.Shots[:req.Limit]
		result.Truncated = true
	}
	return result, nil
}

func (s *PGStore) ReadQuality(ctx context.Context, req QualityRequest) (QualityResult, error) {
	if req.Limit <= 0 || req.Limit > MaxReadPlayers {
		return QualityResult{}, ErrInvalidLimit
	}
	var result QualityResult
	err := pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		var err error
		result, err = readQuality(ctx, tx, req)
		return err
	})
	if err != nil {
		return QualityResult{}, err
	}
	return result, nil
}

func readQuality(ctx context.Context, tx pgx.Tx, req QualityRequest) (QualityResult, error) {
	meta, err := metadata(ctx, tx, req.Season, req.GameType)
	if err != nil {
		return QualityResult{}, err
	}
	rows, err := tx.Query(ctx, `SELECT game_id,player_id,team_id,role,attempts,goals,expected_goals,goals_above_expected
        FROM xg_quality WHERE publication_id=$1 AND ($2::bigint=0 OR game_id=$2)
          AND ($3::bigint=0 OR player_id=$3) AND ($3::bigint<>0 OR scope='game')
        ORDER BY game_id,role,player_id NULLS FIRST LIMIT $4`, meta.ID, req.GameID, req.PlayerID, req.Limit)
	if err != nil {
		return QualityResult{}, err
	}
	defer rows.Close()
	result := QualityResult{Metadata: meta}
	for rows.Next() {
		var q Quality
		if err = rows.Scan(&q.GameID, &q.PlayerID, &q.TeamID, &q.Role, &q.Attempts, &q.Goals, &q.ExpectedGoals, &q.GoalsAboveExpected); err != nil {
			return QualityResult{}, err
		}
		result.Rows = append(result.Rows, q)
	}
	return result, rows.Err()
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func metadata(ctx context.Context, q rowQuerier, season int32, gameType string) (Metadata, error) {
	var m Metadata
	var coverage []byte
	err := q.QueryRow(ctx, `SELECT id,season,game_type,calculation_version,feature_version,feature_hash,
        model_version,model_hash,COALESCE(training_cutoff::text,''),COALESCE(source_max_game_date::text,''),coverage,built_at
        FROM xg_publications WHERE season=$1 AND game_type=$2`, season, gameType).Scan(&m.ID, &m.Season, &m.GameType,
		&m.Version, &m.FeatureVersion, &m.FeatureHash, &m.ModelVersion, &m.ModelHash, &m.TrainingCutoff, &m.SourceMaxGameDate, &coverage, &m.BuiltAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Metadata{}, fmt.Errorf("%w: season %d, game type %s", ErrNotPublished, season, gameType)
	}
	if err != nil {
		return Metadata{}, err
	}
	if err = json.Unmarshal(coverage, &m.Coverage); err != nil {
		return Metadata{}, err
	}
	return m, nil
}
