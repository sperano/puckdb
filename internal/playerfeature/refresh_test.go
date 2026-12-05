package playerfeature

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCurrentSeasonRollsOverInJuly(t *testing.T) {
	assert.Equal(t, 20252026, CurrentSeason(time.Date(2026, time.June, 30, 23, 0, 0, 0, time.UTC)))
	assert.Equal(t, 20262027, CurrentSeason(time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC)))
	assert.Equal(t, 20262027, CurrentSeason(time.Date(2026, time.December, 5, 0, 0, 0, 0, time.UTC)))
}

func TestSelectedCoversTheRecentSeasonsUpToTheCurrentOne(t *testing.T) {
	const current = 20262027
	assert.True(t, SelectedForRefresh(20262027, current))
	assert.True(t, SelectedForRefresh(20252026, current))
	assert.False(t, SelectedForRefresh(20242025, current), "older than RefreshedRecentSeasons")
	assert.False(t, SelectedForRefresh(20272028, current), "a season after the current one")
}

func TestRefreshCutoff(t *testing.T) {
	today := time.Date(2026, time.December, 5, 22, 0, 0, 0, time.UTC)
	midnight := time.Date(2026, time.December, 5, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, midnight, RefreshCutoff(today, time.Date(2027, time.April, 15, 0, 0, 0, 0, time.UTC)))
	lastGame := time.Date(2026, time.April, 16, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, lastGame, RefreshCutoff(today, lastGame))
	assert.Equal(t, midnight, RefreshCutoff(today, midnight), "a last game today cuts off today")
}

func TestFreshnessComparesRevisions(t *testing.T) {
	assert.Equal(t, FreshnessFresh, FreshnessOf(0, 0))
	assert.Equal(t, FreshnessFresh, FreshnessOf(4, 4))
	assert.Equal(t, FreshnessFresh, FreshnessOf(5, 4), "a newer revision than the season's cannot be stale")
	assert.Equal(t, FreshnessStale, FreshnessOf(3, 4))
}

func TestReadRequestNormalize(t *testing.T) {
	got, err := ReadRequest{Season: testSeason, PlayerIDs: []int64{3, 1, 3}}.normalize()
	require.NoError(t, err)
	assert.Equal(t, ReadRequest{Season: testSeason, PlayerIDs: []int64{1, 3}, Windows: Windows()}, got)

	many := make([]int64, MaxReadPlayers+1)
	for i := range many {
		many[i] = int64(i + 1)
	}
	for name, req := range map[string]ReadRequest{
		"no season":      {PlayerIDs: []int64{1}},
		"no player":      {Season: testSeason},
		"too many":       {Season: testSeason, PlayerIDs: many},
		"unknown window": {Season: testSeason, PlayerIDs: []int64{1}, Windows: []Window{"last3"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := req.normalize()
			require.ErrorIs(t, err, ErrInvalidRead)
		})
	}
	_, err = ReadRequest{Season: testSeason, PlayerIDs: many[:MaxReadPlayers]}.normalize()
	require.NoError(t, err, "MaxReadPlayers distinct players are accepted")
}
