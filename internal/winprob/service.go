package winprob

import (
	"context"
	"errors"

	"github.com/sperano/puckdb/internal/replay"
	"github.com/sperano/puckdb/internal/xgpublish"
)

type TimelineReader interface {
	Timeline(context.Context, int64) (replay.Timeline, error)
}
type ModelReader interface {
	Model(context.Context, int32, string) (Model, error)
}
type XGReader interface {
	ReadShots(context.Context, xgpublish.ShotRequest) (xgpublish.ShotResult, error)
}

type Service struct {
	Timelines TimelineReader
	Models    ModelReader
	XG        XGReader
}

func (s Service) Story(ctx context.Context, gameID int64) (Story, error) {
	timeline, err := s.Timelines.Timeline(ctx, gameID)
	if err != nil {
		return Story{}, err
	}
	model, err := s.Models.Model(ctx, timeline.Game.Season, timeline.Game.GameType)
	if err != nil {
		return Story{}, err
	}
	evidence, coverage, err := s.xg(ctx, timeline)
	if err != nil {
		return Story{}, err
	}
	return BuildStory(model, timeline, evidence, coverage)
}

func (s Service) xg(ctx context.Context, timeline replay.Timeline) (map[int64]XGEvidence, XGCoverage, error) {
	evidence := map[int64]XGEvidence{}
	if s.XG == nil {
		return evidence, XGCoverage{}, nil
	}
	result, err := s.XG.ReadShots(ctx, xgpublish.ShotRequest{Season: timeline.Game.Season,
		GameType: timeline.Game.GameType, GameID: timeline.Game.ID, Limit: xgpublish.MaxReadShots})
	if errors.Is(err, xgpublish.ErrNotPublished) {
		return evidence, XGCoverage{}, nil
	}
	if err != nil {
		return nil, XGCoverage{}, err
	}
	coverage := XGCoverage{Available: true, ModelVersion: result.Metadata.ModelVersion,
		ModelHash: result.Metadata.ModelHash, Truncated: result.Truncated}
	for _, shot := range result.Shots {
		if shot.ExpectedGoal != nil {
			evidence[shot.EventID] = XGEvidence{ExpectedGoal: *shot.ExpectedGoal, Goal: shot.Goal, TeamID: shot.TeamID}
		}
	}
	return evidence, coverage, nil
}
