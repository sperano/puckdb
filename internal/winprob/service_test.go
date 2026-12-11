package winprob

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/sperano/puckdb/internal/replay"
	"github.com/sperano/puckdb/internal/xgpublish"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeTimelines struct {
	timeline        replay.Timeline
	err             error
	requestedGameID int64
}

func (f *fakeTimelines) Timeline(_ context.Context, gameID int64) (replay.Timeline, error) {
	f.requestedGameID = gameID
	return f.timeline, f.err
}

type fakeModels struct {
	model             Model
	err               error
	requestedSeason   int32
	requestedGameType string
}

func (f *fakeModels) Model(_ context.Context, season int32, gameType string) (Model, error) {
	f.requestedSeason, f.requestedGameType = season, gameType
	return f.model, f.err
}

type fakeXG struct {
	result    xgpublish.ShotResult
	err       error
	requested xgpublish.ShotRequest
}

func (f *fakeXG) ReadShots(_ context.Context, request xgpublish.ShotRequest) (xgpublish.ShotResult, error) {
	f.requested = request
	return f.result, f.err
}

func TestServiceAttachesPublishedXG(t *testing.T) {
	timeline := storyTimeline()
	xg := 0.31
	timelines := &fakeTimelines{timeline: timeline}
	models := &fakeModels{model: storyModel()}
	xgReader := &fakeXG{result: xgpublish.ShotResult{Metadata: xgpublish.Metadata{ModelVersion: "xgmodel-v1", ModelHash: "xg-hash"},
		Shots: []xgpublish.Shot{{EventID: 1, ExpectedGoal: &xg, Goal: true}}}}
	service := Service{Timelines: timelines, Models: models, XG: xgReader}
	story, err := service.Story(context.Background(), timeline.Game.ID)
	require.NoError(t, err)
	assert.Equal(t, timeline.Game.ID, timelines.requestedGameID)
	assert.Equal(t, timeline.Game.Season, models.requestedSeason)
	assert.Equal(t, timeline.Game.GameType, models.requestedGameType)
	assert.Equal(t, xgpublish.ShotRequest{Season: timeline.Game.Season, GameType: timeline.Game.GameType,
		GameID: timeline.Game.ID, Limit: xgpublish.MaxReadShots}, xgReader.requested)
	assert.True(t, story.XG.Available)
	require.NotNil(t, story.TurningPoints[0].XG)
	assert.Equal(t, xg, story.TurningPoints[0].XG.ExpectedGoal)
}

func TestServiceTreatsMissingXGPublicationAsUnavailable(t *testing.T) {
	timeline := storyTimeline()
	service := Service{Timelines: &fakeTimelines{timeline: timeline}, Models: &fakeModels{model: storyModel()},
		XG: &fakeXG{err: fmt.Errorf("wrapped: %w", xgpublish.ErrNotPublished)}}
	story, err := service.Story(context.Background(), timeline.Game.ID)
	require.NoError(t, err)
	assert.False(t, story.XG.Available)
}

func TestServiceReturnsReplayModelAndXGFailures(t *testing.T) {
	sentinel := errors.New("failed")
	for name, service := range map[string]Service{
		"replay": {Timelines: &fakeTimelines{err: sentinel}},
		"model":  {Timelines: &fakeTimelines{timeline: storyTimeline()}, Models: &fakeModels{err: sentinel}},
		"xg":     {Timelines: &fakeTimelines{timeline: storyTimeline()}, Models: &fakeModels{model: storyModel()}, XG: &fakeXG{err: sentinel}},
	} {
		t.Run(name, func(t *testing.T) { _, err := service.Story(context.Background(), 1); assert.ErrorIs(t, err, sentinel) })
	}
}
