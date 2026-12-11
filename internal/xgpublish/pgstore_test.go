package xgpublish

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/stretchr/testify/require"
)

const testPublicationSeason = 20992000

func TestPGStoreCorrectionReplacesShotsAndAggregates(t *testing.T) {
	pool := pgtest.Open(t, "xg_publications")
	store := NewPGStore(pool)
	ctx := context.Background()
	team, player := int64(1), int64(2)
	xg := .25
	publication := Publication{Metadata: Metadata{Season: testPublicationSeason, GameType: "regular_season", Version: Version,
		FeatureVersion: xgfeature.Version, FeatureHash: "before", ModelVersion: "model", ModelHash: "hash", BuiltAt: time.Date(2099, 10, 1, 0, 0, 0, 0, time.UTC), Coverage: Coverage{Candidates: 2, Scored: 2, Exclusions: map[xgfeature.Exclusion]int{}}},
		Shots: []Shot{{GameID: 1, EventID: 1, GameDate: "2099-10-01", Period: 1, TeamID: &team, ShooterID: &player, ExpectedGoal: &xg},
			{GameID: 1, EventID: 2, GameDate: "2099-10-01", Period: 1, TeamID: &team, ShooterID: &player, ExpectedGoal: &xg}},
		Games: []Quality{{GameID: 1, TeamID: &team, Role: "team", Attempts: 2, ExpectedGoals: 2 * xg}}}
	_, err := store.Save(ctx, publication)
	require.NoError(t, err)
	shots, err := store.ReadShots(ctx, ShotRequest{Season: testPublicationSeason, GameType: "regular_season", Limit: 1})
	require.NoError(t, err)
	require.Len(t, shots.Shots, 1)
	require.Equal(t, int64(1), shots.Shots[0].EventID)
	require.Equal(t, xg, *shots.Shots[0].ExpectedGoal)
	require.True(t, shots.Truncated)
	shots, err = store.ReadShots(ctx, ShotRequest{Season: testPublicationSeason, GameType: "regular_season", Limit: len(publication.Shots)})
	require.NoError(t, err)
	require.Len(t, shots.Shots, len(publication.Shots))
	require.Equal(t, []int64{1, 2}, []int64{shots.Shots[0].EventID, shots.Shots[1].EventID})
	require.False(t, shots.Truncated)
	quality, err := store.ReadQuality(ctx, QualityRequest{Season: testPublicationSeason, GameType: "regular_season", Limit: MaxReadPlayers})
	require.NoError(t, err)
	require.Equal(t, publication.Games, quality.Rows)
	publication.Metadata.FeatureHash = "after"
	publication.Metadata.Coverage.Candidates = 0
	publication.Shots = nil
	publication.Games = nil
	_, err = store.Save(ctx, publication)
	require.NoError(t, err)
	shots, err = store.ReadShots(ctx, ShotRequest{Season: testPublicationSeason, GameType: "regular_season", Limit: MaxReadShots})
	require.NoError(t, err)
	require.Equal(t, "after", shots.Metadata.FeatureHash)
	require.Empty(t, shots.Shots)
	quality, err = store.ReadQuality(ctx, QualityRequest{Season: testPublicationSeason, GameType: "regular_season", Limit: MaxReadPlayers})
	require.NoError(t, err)
	require.Empty(t, quality.Rows)
}

func TestPGStoreReportsUnpublishedSeason(t *testing.T) {
	store := NewPGStore(pgtest.Open(t, "xg_publications"))
	_, err := store.ReadShots(context.Background(), ShotRequest{Season: testPublicationSeason, GameType: "regular_season", Limit: MaxReadShots})
	require.ErrorIs(t, err, ErrNotPublished)
}

func TestPGStoreRejectsUnboundedReads(t *testing.T) {
	store := NewPGStore(nil)
	_, err := store.ReadShots(context.Background(), ShotRequest{Limit: MaxReadShots + 1})
	require.ErrorIs(t, err, ErrInvalidLimit)
	_, err = store.ReadQuality(context.Background(), QualityRequest{})
	require.ErrorIs(t, err, ErrInvalidLimit)
}
