package workflow

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/store"
	worknhl "github.com/sperano/puckdb/internal/worker/nhl"
	workplayer "github.com/sperano/puckdb/internal/worker/player"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

func TestLoadFetchSeasonPlayerLogsConfig(t *testing.T) {
	// Not parallel: viper.Set mutates global state and is not thread-safe.

	t.Run("defaults when nothing configured", func(t *testing.T) {
		got := loadFetchSeasonPlayerLogsConfig()
		require.Equal(t, config.DefaultPlayerLogsBatchSize, got.BatchSize)
		require.Equal(t, config.DefaultPlayerLogsBatchConcurrency, got.Concurrency)
	})

	t.Run("viper flags override defaults", func(t *testing.T) {
		setViperInt(t, config.FlagPlayerLogsBatchSize, 42)
		setViperInt(t, config.FlagPlayerLogsBatchConcurrency, 6)

		got := loadFetchSeasonPlayerLogsConfig()
		require.Equal(t, 42, got.BatchSize)
		require.Equal(t, 6, got.Concurrency)
	})
}

// fetchLogsTestBatchSize splits fetchLogsTestPlayers into three batches.
const fetchLogsTestBatchSize = 2

// fetchLogsTestPlayers are the season's boxscore players.
var fetchLogsTestPlayers = []int64{1, 2, 3, 4, 5}

func newFetchSeasonPlayerLogsEnv(t *testing.T) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	setViperInt(t, config.FlagPlayerLogsBatchSize, fetchLogsTestBatchSize)
	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(FetchSeasonPlayerLogsWorkflow)
	recordSavedReports(env)
	players := make([]store.BoxscorePlayer, len(fetchLogsTestPlayers))
	for i, id := range fetchLogsTestPlayers {
		players[i] = store.BoxscorePlayer{ID: id}
	}
	var pa *workplayer.Activities
	env.OnActivity(pa.LoadSeasonBoxscorePlayers, mock.Anything, playerLogsFixtureYear).Return(players, nil).Once()
	return env
}

// TestFetchSeasonPlayerLogsFetchesPlayoffLogsOfPlayoffSkaters: every batch
// downloads its players' regular-season logs and the playoff logs of those
// of its players the playoff scan listed, so each playoff skater's playoff
// log is asked for once and no other player's.
func TestFetchSeasonPlayerLogsFetchesPlayoffLogsOfPlayoffSkaters(t *testing.T) {
	env := newFetchSeasonPlayerLogsEnv(t)
	var ia *worknhl.ImportActivities
	env.OnActivity(ia.CollectPlayoffSkaters, mock.Anything,
		worknhl.CollectPlayoffSkatersInput{StartYear: playerLogsFixtureYear}).
		Return(worknhl.PlayoffSkaters{PlayerIDs: []int64{2, 3, 5, 99}}, nil).Once()
	var (
		mu      sync.Mutex
		regular []int64
		playoff []int64
	)
	var pa *workplayer.Activities
	env.OnActivity(pa.DownloadPlayerGameLogsBatch, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in workplayer.DownloadPlayerGameLogsInput) (*workplayer.DownloadPlayerGameLogsResult, error) {
			mu.Lock()
			defer mu.Unlock()
			regular = append(regular, in.PlayerIDs...)
			playoff = append(playoff, in.PlayoffPlayerIDs...)
			return &workplayer.DownloadPlayerGameLogsResult{Players: len(in.PlayerIDs)}, nil
		})

	env.ExecuteWorkflow(FetchSeasonPlayerLogsWorkflow, FetchSeasonPlayerLogsInput{Season: playerLogsFixtureSeason()})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)

	slices.Sort(regular)
	slices.Sort(playoff)
	assert.Equal(t, fetchLogsTestPlayers, regular)
	assert.Equal(t, []int64{2, 3, 5}, playoff)
}

// TestFetchSeasonPlayerLogsPlayoffScanErrorFails: a failed playoff scan
// fails the season before any download.
func TestFetchSeasonPlayerLogsPlayoffScanErrorFails(t *testing.T) {
	env := newFetchSeasonPlayerLogsEnv(t)
	var ia *worknhl.ImportActivities
	env.OnActivity(ia.CollectPlayoffSkaters, mock.Anything, mock.Anything).
		Return(worknhl.PlayoffSkaters{}, errors.New("storage down"))
	var pa *workplayer.Activities
	env.OnActivity(pa.DownloadPlayerGameLogsBatch, mock.Anything, mock.Anything).
		Return(&workplayer.DownloadPlayerGameLogsResult{}, nil).Never()

	env.ExecuteWorkflow(FetchSeasonPlayerLogsWorkflow, FetchSeasonPlayerLogsInput{Season: playerLogsFixtureSeason()})
	require.True(t, env.IsWorkflowCompleted())
	require.Error(t, env.GetWorkflowError())
	assert.Contains(t, env.GetWorkflowError().Error(), "list playoff skaters of")
}

func TestPlayoffMembers(t *testing.T) {
	playoffs := map[int64]bool{2: true, 5: true}
	assert.Equal(t, []int64{5, 2}, playoffMembers([]int64{5, 1, 2}, playoffs))
	assert.Nil(t, playoffMembers([]int64{1, 3}, playoffs))
}
