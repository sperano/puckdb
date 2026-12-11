package graph

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/sperano/puckdb/internal/xgpublish"
	"github.com/stretchr/testify/require"
)

type fakeXG struct {
	shots   xgpublish.ShotRequest
	quality xgpublish.QualityRequest
}

func (f *fakeXG) ReadShots(_ context.Context, req xgpublish.ShotRequest) (xgpublish.ShotResult, error) {
	f.shots = req
	xg := .2
	return xgpublish.ShotResult{Metadata: xgpublish.Metadata{Season: req.Season, GameType: req.GameType, Version: xgpublish.Version, BuiltAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Coverage: xgpublish.Coverage{Exclusions: map[xgfeature.Exclusion]int{xgfeature.ExcludeMissingCoordinate: 2}}}, Shots: []xgpublish.Shot{{GameID: 1, EventID: 2, ExpectedGoal: &xg, Exclusions: []xgfeature.Exclusion{xgfeature.ExcludeMissingShooter}}}}, nil
}
func (f *fakeXG) ReadQuality(_ context.Context, req xgpublish.QualityRequest) (xgpublish.QualityResult, error) {
	f.quality = req
	return xgpublish.QualityResult{Metadata: xgpublish.Metadata{Season: req.Season, GameType: req.GameType, Coverage: xgpublish.Coverage{Exclusions: map[xgfeature.Exclusion]int{}}}, Rows: []xgpublish.Quality{{GameID: 1, Role: "goalie", GoalsAboveExpected: .4}}}, nil
}

func TestXGResolversBoundAndConvertReads(t *testing.T) {
	reader := &fakeXG{}
	resolver := &Resolver{XG: reader}
	game := int64(1)
	limit := 12
	shots, err := resolver.xgShotMap(context.Background(), 20262027, nil, &game, nil, &limit)
	require.NoError(t, err)
	require.Equal(t, xgpublish.ShotRequest{Season: 20262027, GameType: "regular_season", GameID: 1, Limit: 12}, reader.shots)
	require.Equal(t, "2026-01-02T03:04:05Z", shots.Metadata.BuiltAt)
	require.Equal(t, "missing_coordinates", shots.Metadata.Exclusions[0].Reason)
	quality, err := resolver.xgQuality(context.Background(), 20262027, nil, nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 100, reader.quality.Limit)
	require.Equal(t, .4, quality.Rows[0].GoalsAboveExpected)
}

func TestXGResolversRejectUnboundedAndUnconfiguredReads(t *testing.T) {
	limit := xgpublish.MaxReadShots + 1
	_, err := (&Resolver{XG: &fakeXG{}}).xgShotMap(context.Background(), 20262027, nil, nil, nil, &limit)
	require.ErrorIs(t, err, xgpublish.ErrInvalidLimit)
	_, err = (&Resolver{}).xgQuality(context.Background(), 20262027, nil, nil, nil, nil)
	require.ErrorIs(t, err, errXGNotConfigured)
}
