package playerfeatures

import (
	"context"
	"errors"
	"testing"

	"github.com/sperano/puckdb/internal/curiosity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

// fakeStreaks records its calls and returns builds, err.
type fakeStreaks struct {
	seasons []int
	builds  []curiosity.StreakBuild
	err     error
}

func (f *fakeStreaks) RefreshStreaks(_ context.Context, season int) ([]curiosity.StreakBuild, error) {
	f.seasons = append(f.seasons, season)
	return f.builds, f.err
}

func runStreakRefresh(a *Activities) (StreakRefreshResult, error) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivity(a.RefreshCuriosityStreaks)
	future, err := env.ExecuteActivity(a.RefreshCuriosityStreaks, RefreshInput{Season: testSeason})
	if err != nil {
		return StreakRefreshResult{}, err
	}
	var result StreakRefreshResult
	return result, future.Get(&result)
}

func TestRefreshCuriosityStreaksSumsBothGameTypes(t *testing.T) {
	streaks := &fakeStreaks{builds: []curiosity.StreakBuild{
		{GameType: curiosity.RegularSeason, Streaks: 40, FinalGames: 300},
		{GameType: curiosity.Playoffs, Streaks: 2, FinalGames: 5},
	}}

	got, err := runStreakRefresh(&Activities{Streaks: streaks})

	require.NoError(t, err)
	assert.Equal(t, StreakRefreshResult{Streaks: 42, FinalGames: 305}, got)
	assert.Equal(t, []int{testSeason}, streaks.seasons)
}

func TestRefreshCuriosityStreaksReturnsTheStoreError(t *testing.T) {
	_, err := runStreakRefresh(&Activities{Streaks: &fakeStreaks{err: errors.New("database down")}})

	assert.ErrorContains(t, err, "database down")
}
