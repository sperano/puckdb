package playerfeatures

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

const testSeason = 20262027

// fakeRefresher records its calls and returns result, err.
type fakeRefresher struct {
	seasons []int
	todays  []time.Time
	result  playerfeature.RefreshResult
	err     error
}

func (f *fakeRefresher) Refresh(_ context.Context, season int, today time.Time) (playerfeature.RefreshResult, error) {
	f.seasons = append(f.seasons, season)
	f.todays = append(f.todays, today)
	return f.result, f.err
}

func runRefresh(t *testing.T, a *Activities) (RefreshResult, error) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivity(a.RefreshPlayerFeatures)
	future, err := env.ExecuteActivity(a.RefreshPlayerFeatures, RefreshInput{Season: testSeason})
	if err != nil {
		return RefreshResult{}, err
	}
	var result RefreshResult
	require.NoError(t, future.Get(&result))
	return result, nil
}

func TestRefreshPlayerFeaturesReportsTheSnapshot(t *testing.T) {
	cutoff := time.Date(2026, time.December, 5, 0, 0, 0, 0, time.UTC)
	store := &fakeRefresher{result: playerfeature.RefreshResult{
		Outcome: playerfeature.RefreshBuilt,
		Snapshot: playerfeature.Snapshot{ID: "snap-1", Features: playerfeature.Features{
			Cutoff: cutoff, InputRevision: 7,
			Coverage: playerfeature.Coverage{FinalGames: 3, CompleteGames: 2, PartialGames: 1},
		}},
	}}
	montreal := time.FixedZone("EST", -5*60*60)
	now := time.Date(2026, time.December, 5, 21, 0, 0, 0, montreal)

	got, err := runRefresh(t, &Activities{Store: store, Now: func() time.Time { return now }})

	require.NoError(t, err)
	assert.Equal(t, RefreshResult{
		Outcome: playerfeature.RefreshBuilt, SnapshotID: "snap-1", Cutoff: "2026-12-05",
		InputRevision: 7, CoverageComplete: false,
	}, got)
	assert.Equal(t, []int{testSeason}, store.seasons)
	assert.Equal(t, []time.Time{now.UTC()}, store.todays, "today is the UTC clock")
}

func TestRefreshPlayerFeaturesReportsASkippedSeason(t *testing.T) {
	store := &fakeRefresher{result: playerfeature.RefreshResult{Outcome: playerfeature.RefreshNotSelected}}

	got, err := runRefresh(t, &Activities{Store: store})

	require.NoError(t, err)
	assert.Equal(t, RefreshResult{Outcome: playerfeature.RefreshNotSelected}, got)
}

func TestRefreshPlayerFeaturesReturnsTheStoreError(t *testing.T) {
	store := &fakeRefresher{err: errors.New("database down")}

	_, err := runRefresh(t, &Activities{Store: store})

	require.ErrorContains(t, err, "database down")
}
