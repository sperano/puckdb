package xgpublish

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/stretchr/testify/require"
)

func TestPGStoreCorrectionReplacesShotsAndAggregates(t *testing.T) {
	pool := pgtest.Open(t, "xg_publications")
	store := NewPGStore(pool)
	ctx := context.Background()
	team, player := int64(1), int64(2)
	xg := .25
	publication := Publication{Metadata: Metadata{Season: 20992000, GameType: "regular_season", Version: Version,
		FeatureVersion: xgfeature.Version, FeatureHash: "before", ModelVersion: "model", ModelHash: "hash", BuiltAt: time.Now().UTC(), Coverage: Coverage{Candidates: 1, Scored: 1, Exclusions: map[xgfeature.Exclusion]int{}}},
		Shots: []Shot{{GameID: 1, EventID: 1, GameDate: "2099-10-01", Period: 1, TeamID: &team, ShooterID: &player, ExpectedGoal: &xg}},
		Games: []Quality{{GameID: 1, TeamID: &team, Role: "team", Attempts: 1, ExpectedGoals: xg}}}
	_, err := store.Save(ctx, publication)
	require.NoError(t, err)
	publication.Metadata.FeatureHash = "after"
	publication.Metadata.Coverage.Candidates = 0
	publication.Shots = nil
	publication.Games = nil
	_, err = store.Save(ctx, publication)
	require.NoError(t, err)
	shots, err := store.ReadShots(ctx, ShotRequest{Season: 20992000, GameType: "regular_season", Limit: MaxReadShots})
	require.NoError(t, err)
	require.Equal(t, "after", shots.Metadata.FeatureHash)
	require.Empty(t, shots.Shots)
	quality, err := store.ReadQuality(ctx, QualityRequest{Season: 20992000, GameType: "regular_season", Limit: MaxReadPlayers})
	require.NoError(t, err)
	require.Empty(t, quality.Rows)
}

func TestPGStoreRejectsUnboundedReads(t *testing.T) {
	store := NewPGStore(nil)
	_, err := store.ReadShots(context.Background(), ShotRequest{Limit: MaxReadShots + 1})
	require.ErrorIs(t, err, ErrInvalidLimit)
	_, err = store.ReadQuality(context.Background(), QualityRequest{})
	require.ErrorIs(t, err, ErrInvalidLimit)
}
