package workflow

import (
	"context"
	"errors"
	"sync"
	"testing"

	worknhl "github.com/sperano/puckdb/internal/worker/nhl"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

func newImportSeasonPlayerLogsV2Env(t *testing.T) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(ImportSeasonPlayerLogsV2Workflow)
	return env
}

func TestImportSeasonPlayerLogsV2ImportsEveryManifestPlayerOnce(t *testing.T) {
	env := newImportSeasonPlayerLogsV2Env(t)
	saved := recordSavedReports(env)
	imported := recordImportedPlayers(env)
	ids := make([]int64, playerLogsFixtureSkaters)
	for i := range ids {
		ids[i] = playerLogsFixtureFirstSkater + int64(i)
	}

	env.ExecuteWorkflow(ImportSeasonPlayerLogsV2Workflow,
		ImportSeasonPlayerLogsInput{Season: playerLogsFixtureSeason(), PlayerIDs: ids})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())

	counts := imported()
	assert.Len(t, counts, len(ids))
	for _, id := range ids {
		assert.Equal(t, 1, counts[id], "player %d", id)
	}
	require.Len(t, saved.last, 1)
	var report shared.ProgressReport
	for _, r := range saved.last {
		report = r
	}
	bar := report.Groups[GroupImportPlayerLogs].Bars[0]
	assert.Equal(t, [2]int{len(ids), len(ids)}, [2]int{bar.Current, bar.Total})
}

func TestImportSeasonPlayerLogsV2NoPlayersStartsNoBatch(t *testing.T) {
	env := newImportSeasonPlayerLogsV2Env(t)

	env.ExecuteWorkflow(ImportSeasonPlayerLogsV2Workflow, ImportSeasonPlayerLogsInput{Season: playerLogsFixtureSeason()})
	require.True(t, env.IsWorkflowCompleted())
	assert.NoError(t, env.GetWorkflowError())
}

func TestImportSeasonPlayerLogsV2BatchError(t *testing.T) {
	env := newImportSeasonPlayerLogsV2Env(t)
	recordSavedReports(env)
	var ia *worknhl.ImportActivities
	env.OnActivity(ia.ImportPlayerGameLogsBatch, mock.Anything, mock.Anything).
		Return((*worknhl.ImportPlayerGameLogsBatchResult)(nil), errors.New("batch failed"))

	env.ExecuteWorkflow(ImportSeasonPlayerLogsV2Workflow,
		ImportSeasonPlayerLogsInput{Season: playerLogsFixtureSeason(), PlayerIDs: []int64{1, 2, 3}})
	require.True(t, env.IsWorkflowCompleted())
	assert.Error(t, env.GetWorkflowError())
}

func TestSeasonPlayerLogTotalsSummary(t *testing.T) {
	regularOnly := ImportSeasonPlayerLogsInput{PlayerIDs: []int64{1, 2}}
	var totals seasonPlayerLogTotals
	totals.add(worknhl.ImportPlayerGameLogsBatchResult{PlayersProcessed: 2}, false)
	assert.Equal(t, "Imported game logs for 2 of 2 players in 1s.", totals.summary(regularOnly, "1s"))

	six := ImportSeasonPlayerLogsInput{PlayerIDs: make([]int64, 6)}
	totals.add(worknhl.ImportPlayerGameLogsBatchResult{PlayersProcessed: 1, PlayersWithoutLog: 2, PlayersUnreadable: 1}, false)
	assert.Equal(t, "Imported game logs for 3 of 6 players in 1s. 2 had no cached log. 1 logs were unreadable.",
		totals.summary(six, "1s"))

	withPlayoffs := ImportSeasonPlayerLogsInput{PlayerIDs: make([]int64, 6), PlayoffPlayerIDs: make([]int64, 4)}
	totals.add(worknhl.ImportPlayerGameLogsBatchResult{PlayersProcessed: 1, PlayersWithoutLog: 2, PlayersUnreadable: 1}, true)
	assert.Equal(t, "Imported game logs for 3 of 6 players and playoff game logs for 1 of 4 playoff players in 1s. "+
		"2 had no cached log. 1 logs were unreadable. 2 had no cached playoff log. 1 playoff logs were unreadable.",
		totals.summary(withPlayoffs, "1s"))
}

// TestImportSeasonPlayerLogsV2ImportsPlayoffLogs: the playoff players'
// playoff logs are imported in playoff batches, besides every player's
// regular-season log, each once, and the bar counts both.
func TestImportSeasonPlayerLogsV2ImportsPlayoffLogs(t *testing.T) {
	env := newImportSeasonPlayerLogsV2Env(t)
	saved := recordSavedReports(env)
	type logKey struct {
		id       int64
		playoffs bool
	}
	var mu sync.Mutex
	imported := make(map[logKey]int)
	var ia *worknhl.ImportActivities
	env.OnActivity(ia.ImportPlayerGameLogsBatch, mock.Anything, mock.Anything).
		Return(func(_ context.Context, in worknhl.ImportPlayerGameLogsBatchInput) (*worknhl.ImportPlayerGameLogsBatchResult, error) {
			mu.Lock()
			defer mu.Unlock()
			for _, id := range in.PlayerIDs {
				imported[logKey{id, in.Playoffs}]++
			}
			return &worknhl.ImportPlayerGameLogsBatchResult{PlayersProcessed: len(in.PlayerIDs)}, nil
		})
	regular := make([]int64, playerGameLogBatchSize+1)
	for i := range regular {
		regular[i] = int64(i + 1)
	}
	playoffs := []int64{2, 3}

	env.ExecuteWorkflow(ImportSeasonPlayerLogsV2Workflow,
		ImportSeasonPlayerLogsInput{Season: playerLogsFixtureSeason(), PlayerIDs: regular, PlayoffPlayerIDs: playoffs})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())

	want := make(map[logKey]int)
	for _, id := range regular {
		want[logKey{id, false}] = 1
	}
	for _, id := range playoffs {
		want[logKey{id, true}] = 1
	}
	assert.Equal(t, want, imported)
	require.Len(t, saved.last, 1)
	var report shared.ProgressReport
	for _, r := range saved.last {
		report = r
	}
	bar := report.Groups[GroupImportPlayerLogs].Bars[0]
	total := len(regular) + len(playoffs)
	assert.Equal(t, [2]int{total, total}, [2]int{bar.Current, bar.Total})
	assert.Contains(t, report.Groups[GroupImportPlayerLogs].CompletedMsg,
		"Imported game logs for 51 of 51 players and playoff game logs for 2 of 2 playoff players in ")
}
