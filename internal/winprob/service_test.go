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
	timeline replay.Timeline
	err      error
}

func (f fakeTimelines) Timeline(context.Context, int64) (replay.Timeline, error) {
	return f.timeline, f.err
}

type fakeModels struct {
	model Model
	err   error
}

func (f fakeModels) Model(context.Context, int32, string) (Model, error) { return f.model, f.err }

type fakeXG struct {
	result xgpublish.ShotResult
	err    error
}

func (f fakeXG) ReadShots(context.Context, xgpublish.ShotRequest) (xgpublish.ShotResult, error) {
	return f.result, f.err
}

func TestServiceAttachesPublishedXG(t *testing.T) {
	timeline := storyTimeline()
	xg := 0.31
	service := Service{Timelines: fakeTimelines{timeline: timeline}, Models: fakeModels{model: storyModel()},
		XG: fakeXG{result: xgpublish.ShotResult{Metadata: xgpublish.Metadata{ModelVersion: "xgmodel-v1", ModelHash: "xg-hash"},
			Shots: []xgpublish.Shot{{EventID: 1, ExpectedGoal: &xg, Goal: true}}}}}
	story, err := service.Story(context.Background(), timeline.Game.ID)
	require.NoError(t, err)
	assert.True(t, story.XG.Available)
	require.NotNil(t, story.TurningPoints[0].XG)
	assert.Equal(t, xg, story.TurningPoints[0].XG.ExpectedGoal)
}

func TestServiceTreatsMissingXGPublicationAsUnavailable(t *testing.T) {
	timeline := storyTimeline()
	service := Service{Timelines: fakeTimelines{timeline: timeline}, Models: fakeModels{model: storyModel()},
		XG: fakeXG{err: fmt.Errorf("wrapped: %w", xgpublish.ErrNotPublished)}}
	story, err := service.Story(context.Background(), timeline.Game.ID)
	require.NoError(t, err)
	assert.False(t, story.XG.Available)
}

func TestServiceReturnsReplayModelAndXGFailures(t *testing.T) {
	sentinel := errors.New("failed")
	for name, service := range map[string]Service{
		"replay": {Timelines: fakeTimelines{err: sentinel}},
		"model":  {Timelines: fakeTimelines{timeline: storyTimeline()}, Models: fakeModels{err: sentinel}},
		"xg":     {Timelines: fakeTimelines{timeline: storyTimeline()}, Models: fakeModels{model: storyModel()}, XG: fakeXG{err: sentinel}},
	} {
		t.Run(name, func(t *testing.T) { _, err := service.Story(context.Background(), 1); assert.ErrorIs(t, err, sentinel) })
	}
}
