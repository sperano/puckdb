package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/curiosity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCuriositySeasonRange(t *testing.T) {
	december := time.Date(2026, time.December, 12, 0, 0, 0, 0, time.UTC)
	from, to, err := curiositySeasonRange(1917, 0, december)
	require.NoError(t, err)
	assert.Equal(t, []int{1917, 2026}, []int{from, to}, "0 is the current season")

	for _, bad := range [][2]int{{1916, 2020}, {2021, 2020}, {2020, 2101}} {
		_, _, err := curiositySeasonRange(bad[0], bad[1], december)
		assert.ErrorContains(t, err, "--curiosity-from-season", bad)
	}
}

// recordingRefresher records the seasons it rebuilds and fails on failAt.
type recordingRefresher struct {
	seasons []int
	failAt  int
}

func (r *recordingRefresher) RefreshStreaks(_ context.Context, season int) ([]curiosity.StreakBuild, error) {
	r.seasons = append(r.seasons, season)
	if season == r.failAt {
		return nil, errors.New("database down")
	}
	return []curiosity.StreakBuild{
		{Season: season, GameType: curiosity.RegularSeason, FinalGames: 10, GamesWithoutBoxScore: 1, Streaks: 4},
	}, nil
}

func TestRunCuriosityRefreshRebuildsEachSeason(t *testing.T) {
	store := &recordingRefresher{}
	var out bytes.Buffer

	require.NoError(t, runCuriosityRefresh(context.Background(), &out, store, 2022, 2023))

	assert.Equal(t, []int{20222023, 20232024}, store.seasons)
	assert.Equal(t, "20222023 regular_season: 10 final games, 1 without box score, 4 streaks\n"+
		"20232024 regular_season: 10 final games, 1 without box score, 4 streaks\n", out.String())
}

func TestRunCuriosityRefreshStopsAtTheFirstFailure(t *testing.T) {
	store := &recordingRefresher{failAt: 20222023}

	err := runCuriosityRefresh(context.Background(), &bytes.Buffer{}, store, 2022, 2023)

	assert.ErrorContains(t, err, "database down")
	assert.Equal(t, []int{20222023}, store.seasons)
}
