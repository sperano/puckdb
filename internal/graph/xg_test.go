package graph

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/sperano/puckdb/internal/xgpublish"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

type fakeXG struct {
	shots     xgpublish.ShotRequest
	quality   xgpublish.QualityRequest
	truncated bool
	err       error
}

func (f *fakeXG) ReadShots(_ context.Context, req xgpublish.ShotRequest) (xgpublish.ShotResult, error) {
	f.shots = req
	if f.err != nil {
		return xgpublish.ShotResult{}, f.err
	}
	xg := .2
	return xgpublish.ShotResult{Metadata: xgpublish.Metadata{Season: req.Season, GameType: req.GameType, Version: xgpublish.Version, BuiltAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Coverage: xgpublish.Coverage{Exclusions: map[xgfeature.Exclusion]int{xgfeature.ExcludeMissingCoordinate: 2}}}, Shots: []xgpublish.Shot{{GameID: 1, EventID: 2, ExpectedGoal: &xg, Exclusions: []xgfeature.Exclusion{xgfeature.ExcludeMissingShooter}}}, Truncated: f.truncated}, nil
}
func (f *fakeXG) ReadQuality(_ context.Context, req xgpublish.QualityRequest) (xgpublish.QualityResult, error) {
	f.quality = req
	if f.err != nil {
		return xgpublish.QualityResult{}, f.err
	}
	return xgpublish.QualityResult{Metadata: xgpublish.Metadata{Season: req.Season, GameType: req.GameType, Coverage: xgpublish.Coverage{Exclusions: map[xgfeature.Exclusion]int{}}}, Rows: []xgpublish.Quality{{GameID: 1, Role: "goalie", GoalsAboveExpected: .4}}}, nil
}

func TestXGResolversBoundAndConvertReads(t *testing.T) {
	reader := &fakeXG{truncated: true}
	resolver := &Resolver{XG: reader}
	game := int64(1)
	limit := 12
	shots, err := resolver.xgShotMap(context.Background(), 20262027, nil, &game, nil, &limit)
	require.NoError(t, err)
	require.Equal(t, xgpublish.ShotRequest{Season: 20262027, GameType: "regular_season", GameID: 1, Limit: 12}, reader.shots)
	require.Equal(t, "2026-01-02T03:04:05Z", shots.Metadata.BuiltAt)
	require.Equal(t, "missing_coordinates", shots.Metadata.Exclusions[0].Reason)
	require.True(t, shots.Truncated)
	reader.truncated = false
	shots, err = resolver.xgShotMap(context.Background(), 20262027, nil, &game, nil, &limit)
	require.NoError(t, err)
	require.False(t, shots.Truncated)
	quality, err := resolver.xgQuality(context.Background(), 20262027, nil, nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 100, reader.quality.Limit)
	require.Equal(t, .4, quality.Rows[0].GoalsAboveExpected)
}

func TestXGResolversEnforceLimitBounds(t *testing.T) {
	for _, limit := range []int{0, -1, xgpublish.MaxReadShots + 1} {
		_, err := (&Resolver{XG: &fakeXG{}}).xgShotMap(context.Background(), 20262027, nil, nil, nil, &limit)
		require.ErrorIs(t, err, xgpublish.ErrInvalidLimit)
	}
	limit := xgpublish.MaxReadShots
	_, err := (&Resolver{XG: &fakeXG{}}).xgShotMap(context.Background(), 20262027, nil, nil, nil, &limit)
	require.NoError(t, err)
	limit = xgpublish.MaxReadPlayers + 1
	_, err = (&Resolver{XG: &fakeXG{}}).xgQuality(context.Background(), 20262027, nil, nil, nil, &limit)
	require.ErrorIs(t, err, xgpublish.ErrInvalidLimit)
	limit = xgpublish.MaxReadPlayers
	_, err = (&Resolver{XG: &fakeXG{}}).xgQuality(context.Background(), 20262027, nil, nil, nil, &limit)
	require.NoError(t, err)
}

func TestXGResolversRejectInvalidIDs(t *testing.T) {
	for _, id := range []int64{0, -1} {
		_, err := (&Resolver{XG: &fakeXG{}}).xgShotMap(context.Background(), 20262027, nil, &id, nil, nil)
		require.ErrorIs(t, err, errXGInvalidID)
		_, err = (&Resolver{XG: &fakeXG{}}).xgShotMap(context.Background(), 20262027, nil, nil, &id, nil)
		require.ErrorIs(t, err, errXGInvalidID)
		_, err = (&Resolver{XG: &fakeXG{}}).xgQuality(context.Background(), 20262027, nil, &id, nil, nil)
		require.ErrorIs(t, err, errXGInvalidID)
		_, err = (&Resolver{XG: &fakeXG{}}).xgQuality(context.Background(), 20262027, nil, nil, &id, nil)
		require.ErrorIs(t, err, errXGInvalidID)
	}
}

func TestXGResolversRejectUnconfiguredReads(t *testing.T) {
	_, err := (&Resolver{}).xgShotMap(context.Background(), 20262027, nil, nil, nil, nil)
	require.ErrorIs(t, err, errXGNotConfigured)
	_, err = (&Resolver{}).xgQuality(context.Background(), 20262027, nil, nil, nil, nil)
	require.ErrorIs(t, err, errXGNotConfigured)
}

func TestXGResolversMapUnpublishedSeason(t *testing.T) {
	resolver := &Resolver{XG: &fakeXG{err: xgpublish.ErrNotPublished}}
	_, err := resolver.xgShotMap(context.Background(), 20262027, nil, nil, nil, nil)
	requireXGNotPublishedError(t, err)
	_, err = resolver.xgQuality(context.Background(), 20262027, nil, nil, nil, nil)
	requireXGNotPublishedError(t, err)
}

func requireXGNotPublishedError(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var gqlErr *gqlerror.Error
	require.ErrorAs(t, err, &gqlErr)
	require.Equal(t, ErrorCodeXGNotPublished, gqlErr.Extensions["code"])
	require.Equal(t, xgpublish.ErrNotPublished.Error(), gqlErr.Message)
}
