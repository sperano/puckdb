package winprob

import (
	"context"
	"testing"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPGStoreReplacesAndReadsPublication(t *testing.T) {
	store := NewPGStore(pgtest.Open(t, "win_probability_publications"))
	model := storyModel()
	publication, err := store.Save(context.Background(), 20992000, "regular_season", model)
	require.NoError(t, err)
	assert.Positive(t, publication.ID)
	read, err := store.Model(context.Background(), 20992000, "regular_season")
	require.NoError(t, err)
	assert.Equal(t, model, read)

	model.Hash = "corrected"
	_, err = store.Save(context.Background(), 20992000, "regular_season", model)
	require.NoError(t, err)
	read, err = store.Model(context.Background(), 20992000, "regular_season")
	require.NoError(t, err)
	assert.Equal(t, "corrected", read.Hash)
}

func TestPGStoreReportsMissingPublication(t *testing.T) {
	store := NewPGStore(pgtest.Open(t, "win_probability_publications"))
	_, err := store.Model(context.Background(), 20992000, "regular_season")
	assert.ErrorIs(t, err, ErrNotPublished)
}

func TestPGStoreRejectsModelThatDoesNotPredatePublication(t *testing.T) {
	store := NewPGStore(nil)
	model := storyModel()
	model.TrainingSeasons = []int32{20232024}
	model.CalibrationSeason = 20242025
	_, err := store.Save(context.Background(), 20242025, "regular_season", model)
	assert.ErrorIs(t, err, ErrTemporalLeakage)
}
