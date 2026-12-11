package graph

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/sperano/puckdb/internal/xgpublish"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

const ErrorCodeXGNotPublished = "XG_NOT_PUBLISHED"

var (
	errXGNotConfigured = errors.New("xg publication reader is not configured")
	errXGInvalidID     = errors.New("xg game and player IDs must be positive")
)

type XGReader interface {
	ReadShots(context.Context, xgpublish.ShotRequest) (xgpublish.ShotResult, error)
	ReadQuality(context.Context, xgpublish.QualityRequest) (xgpublish.QualityResult, error)
}

func xgGameType(value *string) string {
	if value == nil || *value == "" {
		return "regular_season"
	}
	return *value
}
func xgID(value *int64) (int64, error) {
	if value == nil {
		return 0, nil
	}
	if *value <= 0 {
		return 0, errXGInvalidID
	}
	return *value, nil
}
func xgLimit(value *int, maximum int) (int, error) {
	limit := 100
	if value != nil {
		limit = *value
	}
	if limit <= 0 || limit > maximum {
		return 0, xgpublish.ErrInvalidLimit
	}
	return limit, nil
}

func (r *Resolver) xgShotMap(ctx context.Context, season int, gameType *string, gameID, playerID *int64, limit *int) (*model.XGShotMap, error) {
	if r.XG == nil {
		return nil, errXGNotConfigured
	}
	if season < 0 || season > math.MaxInt32 {
		return nil, fmt.Errorf("season is out of range")
	}
	game, err := xgID(gameID)
	if err != nil {
		return nil, err
	}
	player, err := xgID(playerID)
	if err != nil {
		return nil, err
	}
	bounded, err := xgLimit(limit, xgpublish.MaxReadShots)
	if err != nil {
		return nil, err
	}
	result, err := r.XG.ReadShots(ctx, xgpublish.ShotRequest{Season: int32(season), GameType: xgGameType(gameType), GameID: game, PlayerID: player, Limit: bounded})
	if err != nil {
		return nil, xgReadError(err)
	}
	shots := make([]*model.XGShot, len(result.Shots))
	for i, shot := range result.Shots {
		exclusions := make([]string, len(shot.Exclusions))
		for j, reason := range shot.Exclusions {
			exclusions[j] = string(reason)
		}
		var location *model.XGPoint
		if shot.Location != nil {
			location = &model.XGPoint{X: shot.Location.X, Y: shot.Location.Y}
		}
		shots[i] = &model.XGShot{GameID: shot.GameID, EventID: shot.EventID, GameDate: shot.GameDate, Period: int(shot.Period), Clock: shot.Clock, TeamID: shot.TeamID, ShooterID: shot.ShooterID, GoalieID: shot.GoalieID, ShotType: shot.ShotType, Location: location, Goal: shot.Goal, EmptyNet: shot.EmptyNet, ExpectedGoal: shot.ExpectedGoal, Exclusions: exclusions}
	}
	return &model.XGShotMap{Metadata: xgMetadata(result.Metadata), Shots: shots, Truncated: result.Truncated}, nil
}

func (r *Resolver) xgQuality(ctx context.Context, season int, gameType *string, gameID, playerID *int64, limit *int) (*model.XGQualityResult, error) {
	if r.XG == nil {
		return nil, errXGNotConfigured
	}
	if season < 0 || season > math.MaxInt32 {
		return nil, fmt.Errorf("season is out of range")
	}
	game, err := xgID(gameID)
	if err != nil {
		return nil, err
	}
	player, err := xgID(playerID)
	if err != nil {
		return nil, err
	}
	bounded, err := xgLimit(limit, xgpublish.MaxReadPlayers)
	if err != nil {
		return nil, err
	}
	result, err := r.XG.ReadQuality(ctx, xgpublish.QualityRequest{Season: int32(season), GameType: xgGameType(gameType), GameID: game, PlayerID: player, Limit: bounded})
	if err != nil {
		return nil, xgReadError(err)
	}
	rows := make([]*model.XGQuality, len(result.Rows))
	for i, row := range result.Rows {
		rows[i] = &model.XGQuality{GameID: row.GameID, PlayerID: row.PlayerID, TeamID: row.TeamID, Role: row.Role, Attempts: row.Attempts, Goals: row.Goals, ExpectedGoals: row.ExpectedGoals, GoalsAboveExpected: row.GoalsAboveExpected}
	}
	return &model.XGQualityResult{Metadata: xgMetadata(result.Metadata), Rows: rows}, nil
}

func xgReadError(err error) error {
	if errors.Is(err, xgpublish.ErrNotPublished) {
		return &gqlerror.Error{Message: xgpublish.ErrNotPublished.Error(), Extensions: map[string]any{"code": ErrorCodeXGNotPublished}}
	}
	return err
}

func xgMetadata(value xgpublish.Metadata) *model.XGMetadata {
	keys := make([]string, 0, len(value.Coverage.Exclusions))
	for reason := range value.Coverage.Exclusions {
		keys = append(keys, string(reason))
	}
	sort.Strings(keys)
	exclusions := make([]*model.XGExclusionCount, len(keys))
	for i, reason := range keys {
		exclusions[i] = &model.XGExclusionCount{Reason: reason, Count: value.Coverage.Exclusions[xgfeature.Exclusion(reason)]}
	}
	return &model.XGMetadata{Season: int(value.Season), GameType: value.GameType, CalculationVersion: value.Version, FeatureVersion: value.FeatureVersion, FeatureHash: value.FeatureHash, ModelVersion: value.ModelVersion, ModelHash: value.ModelHash, TrainingCutoff: value.TrainingCutoff, SourceMaxGameDate: value.SourceMaxGameDate, BuiltAt: value.BuiltAt.UTC().Format(time.RFC3339), Candidates: value.Coverage.Candidates, Scored: value.Coverage.Scored, Goals: value.Coverage.Goals, EmptyNet: value.Coverage.EmptyNet, MissingGoalie: value.Coverage.MissingGoalie, Exclusions: exclusions}
}
