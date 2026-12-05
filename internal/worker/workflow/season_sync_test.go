package workflow

import (
	"testing"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/store"
	worknhl "github.com/sperano/puckdb/internal/worker/nhl"
	workplayer "github.com/sperano/puckdb/internal/worker/player"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

const (
	// seasonFanOutTestYear is an Edge-eligible season so every fan-out
	// workflow under test starts one child for it.
	seasonFanOutTestYear        = 2023
	seasonFanOutTestConcurrency = 2
	seasonFanOutTestPlayers     = 3
	// seasonSyncTestDefaultConcurrency is the worker default flag in the
	// season sync concurrency test: above seasonSyncTestMaxConcurrency.
	seasonSyncTestDefaultConcurrency = 7
	seasonSyncTestMaxConcurrency     = 3
)

// seasonFanOutCase registers one parent workflow and the activities and child
// workflows it reaches. wantRefresh is the RefreshCurrent value the child must
// receive, for the workflows that pass one.
type seasonFanOutCase struct {
	name     string
	workflow any
	register func(env *testsuite.TestWorkflowEnvironment, wantRefresh bool)
}

func seasonFanOutCases() []seasonFanOutCase {
	var (
		ba *worknhl.BoxscoreActivities
		pa *workplayer.Activities
	)
	return []seasonFanOutCase{
		{"FetchEdgeSeasonsWorkflow", FetchEdgeSeasonsWorkflow,
			func(env *testsuite.TestWorkflowEnvironment, wantRefresh bool) {
				env.RegisterWorkflow(FetchEdgeWorkflow)
				env.OnWorkflow(FetchEdgeWorkflow, mock.Anything, mock.MatchedBy(func(in FetchEdgeWorkflowInput) bool {
					return in.RefreshCurrent == wantRefresh
				})).Return(core.OriginCounts{}, nil).Once()
			}},
		{"ImportEdgeSeasonsWorkflow", ImportEdgeSeasonsWorkflow,
			func(env *testsuite.TestWorkflowEnvironment, _ bool) {
				env.RegisterWorkflow(ImportEdgeWorkflow)
				env.OnWorkflow(ImportEdgeWorkflow, mock.Anything, mock.Anything).Return(core.OriginCounts{}, nil).Once()
			}},
		{"ImportPlayerLogsWorkflow", ImportPlayerLogsWorkflow,
			func(env *testsuite.TestWorkflowEnvironment, _ bool) {
				env.RegisterWorkflow(ImportSeasonPlayerLogsV2Workflow)
				var ia *worknhl.ImportActivities
				env.OnActivity(ia.CollectSeasonSkaters, mock.Anything, mock.Anything).
					Return(worknhl.SeasonSkaterManifest{PlayerIDs: make([]int64, seasonFanOutTestPlayers)}, nil).Once()
				env.OnWorkflow(ImportSeasonPlayerLogsV2Workflow, mock.Anything, mock.Anything).Return(core.OriginCounts{}, nil).Once()
			}},
		{"FetchPlayerLogsWorkflow", FetchPlayerLogsWorkflow,
			func(env *testsuite.TestWorkflowEnvironment, wantRefresh bool) {
				env.RegisterWorkflow(FetchSeasonPlayerLogsWorkflow)
				env.OnActivity(pa.LoadSeasonBoxscorePlayers, mock.Anything, seasonFanOutTestYear).
					Return(make([]store.BoxscorePlayer, seasonFanOutTestPlayers), nil).Once()
				env.OnWorkflow(FetchSeasonPlayerLogsWorkflow, mock.Anything, mock.MatchedBy(func(in FetchSeasonPlayerLogsInput) bool {
					return in.RefreshCurrent == wantRefresh
				})).Return(nil).Once()
			}},
		{"ExtractBoxscorePlayersWorkflow", ExtractBoxscorePlayersWorkflow,
			func(env *testsuite.TestWorkflowEnvironment, _ bool) {
				env.OnActivity(ba.ExtractAndSaveBoxscorePlayers, mock.Anything, mock.Anything).Return(core.OriginCounts{}, nil).Once()
				env.OnActivity(pa.ConsolidateBoxscorePlayersActivity, mock.Anything, mock.Anything).
					Return(workplayer.ConsolidatePlayersResult{TotalPlayers: seasonFanOutTestPlayers, UniquePlayers: seasonFanOutTestPlayers}, nil).Once()
			}},
	}
}

// explicitSeasonsInput sets every SeasonsInput field the fan-out workflows read.
func explicitSeasonsInput() *model.SeasonsInput {
	start, end, concurrency, refresh := seasonFanOutTestYear, seasonFanOutTestYear, seasonFanOutTestConcurrency, true
	return &model.SeasonsInput{
		StartSeason:              &start,
		EndSeason:                &end,
		SeasonConcurrency:        &concurrency,
		RefreshCurrentEdge:       &refresh,
		RefreshCurrentPlayerLogs: &refresh,
	}
}

// TestSeasonFanOutWorkflowsInput runs every season fan-out parent with an
// omitted input (GraphQL leaves the optional argument nil) and with an explicit
// one. A nil dereference would surface as a workflow PanicError here; on a
// worker it fails the workflow task forever and the run never leaves "running".
func TestSeasonFanOutWorkflowsInput(t *testing.T) {
	inputs := []struct {
		name string
		// input is what the workflow receives; wantManifest is what the
		// manifest activity must receive after normalization.
		input, wantManifest *model.SeasonsInput
		wantRefresh         bool
	}{
		{"omitted", nil, &model.SeasonsInput{}, false},
		{"explicit", explicitSeasonsInput(), explicitSeasonsInput(), true},
	}
	for _, tc := range seasonFanOutCases() {
		for _, in := range inputs {
			t.Run(tc.name+"/"+in.name, func(t *testing.T) {
				var ts testsuite.WorkflowTestSuite
				env := ts.NewTestWorkflowEnvironment()
				env.RegisterWorkflow(tc.workflow)
				var sa *worknhl.SeasonsActivities
				env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, in.wantManifest).Return(worknhl.FetchSeasonsManifestResult{
					Seasons: []nhl.SeasonInfo{testSeasonW(seasonFanOutTestYear, "2023-10-10", "2023-10-12")},
					Origin:  core.OriginFileSystem,
				}, nil).Once()
				tc.register(env, in.wantRefresh)

				env.ExecuteWorkflow(tc.workflow, in.input)

				require.True(t, env.IsWorkflowCompleted())
				assert.NoError(t, env.GetWorkflowError())
				env.AssertExpectations(t)
			})
		}
	}
}

func TestNormalizeSeasonsInput(t *testing.T) {
	assert.Equal(t, &model.SeasonsInput{}, normalizeSeasonsInput(nil))
	explicit := explicitSeasonsInput()
	assert.Same(t, explicit, normalizeSeasonsInput(explicit))
}

// Each season child runs under the workflow ID its parent bar reads progress
// from; a bar keyed to any other ID would stay at 0.
func TestSeasonSync_ChildWorkflowIDsAreBarSourceKeys(t *testing.T) {
	for _, mode := range []seasonSyncMode{seasonSyncFetch, seasonSyncImport} {
		t.Run(seasonSyncVerb(mode), func(t *testing.T) {
			env, tl := newGroupsTestEnv(t, mode, nil, nil)

			executeSeasonSyncParent(env, mode)

			require.NoError(t, env.GetWorkflowError())
			report := queryProgress(t, env)
			var sourceKeys []string
			for _, group := range []int{groupYahooMetadata, groupNHLSeasons} {
				for _, bar := range report.Groups[group].Bars {
					sourceKeys = append(sourceKeys, bar.ProgressSourceKey)
				}
			}
			startedIDs := make([]string, 0, len(tl.started))
			for id := range tl.started {
				startedIDs = append(startedIDs, id)
			}
			assert.ElementsMatch(t, []string{yahooSeasonSourceKey(mode)(preseasonTestYear),
				nhlSeasonSourceKey(mode)(preseasonTestYear)}, startedIDs)
			for _, key := range sourceKeys {
				assert.Contains(t, startedIDs, key)
			}
			assert.NotEmpty(t, sourceKeys)
		})
	}
}

// The NHL group's completion names what its children count: fetch counts
// the schedule behind each unit of progress, import every cached file read.
func TestSeasonSync_NHLGroupCountLabel(t *testing.T) {
	for _, tc := range []struct {
		mode seasonSyncMode
		want string
	}{
		{seasonSyncFetch, "(schedule reads: 100% filesystem)"},
		{seasonSyncImport, "(cache reads: 100% filesystem)"},
	} {
		t.Run(seasonSyncAction(tc.mode), func(t *testing.T) {
			withYahooSnapshot(t, shared.YahooSeasonsSnapshot{})
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			mockProgressSaves(env)
			mockNoUpcomingSeason(env)
			nhlChild, nhlArgs := any(FetchNHLSeasonWorkflow), []any{mock.Anything, mock.Anything}
			if tc.mode == seasonSyncImport {
				nhlChild, nhlArgs = ImportNHLSeasonWorkflow, append(nhlArgs, mock.Anything)
			}
			env.RegisterWorkflow(nhlChild)
			var sa *worknhl.SeasonsActivities
			var pa *worknhl.PlayoffActivities
			env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, mock.Anything).Return(worknhl.FetchSeasonsManifestResult{
				Seasons: []nhl.SeasonInfo{testSeasonW(preseasonTestYear, "2026-09-29", "2026-10-01")},
			}, nil)
			env.OnActivity(pa.ListSeasonTeams, mock.Anything, preseasonTestYear).Return([]string{"MTL"}, nil)
			env.OnWorkflow(nhlChild, nhlArgs...).Return(core.OriginCounts{core.OriginFileSystem: 1}, nil).Once()

			executeSeasonSyncParent(env, tc.mode)

			require.NoError(t, env.GetWorkflowError())
			report := queryProgress(t, env)
			assert.Contains(t, report.Groups[groupNHLSeasons].CompletedMsg, tc.want)
			env.AssertExpectations(t)
		})
	}
}

// seasonSyncConcurrencyProbe returns the season concurrency the season sync
// workflows snapshot for input.
func seasonSyncConcurrencyProbe(ctx workflow.Context, input *model.SeasonsInput) (int, error) {
	cfg, err := snapshotSeasonSyncConfig(ctx, input)
	return cfg.Concurrency, err
}

// The season sync snapshot resolves its concurrency like the fan-out: the
// code default, the worker's default flag for an omitted or zero request
// value, an explicit value over that flag, both capped by the maximum flag.
func TestSnapshotSeasonSyncConfigConcurrency(t *testing.T) {
	for _, tc := range []struct {
		name     string
		override *int
		def, max int
		want     int
	}{
		{"code default", nil, 0, 0, config.DefaultSeasonConcurrency},
		{"default flag, omitted", nil, seasonSyncTestDefaultConcurrency, 0, seasonSyncTestDefaultConcurrency},
		{"default flag, zero", intPtr(0), seasonSyncTestDefaultConcurrency, 0, seasonSyncTestDefaultConcurrency},
		{"override wins over default flag", intPtr(1), seasonSyncTestDefaultConcurrency, 0, 1},
		{"default flag capped", nil, seasonSyncTestDefaultConcurrency, seasonSyncTestMaxConcurrency, seasonSyncTestMaxConcurrency},
		{"override capped", intPtr(seasonSyncTestMaxConcurrency + 1), 0, seasonSyncTestMaxConcurrency, seasonSyncTestMaxConcurrency},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withYahooSnapshot(t, shared.YahooSeasonsSnapshot{})
			setViperInt(t, config.FlagDefaultSeasonConcurrency, tc.def)
			setViperInt(t, config.FlagMaxSeasonConcurrency, tc.max)
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.RegisterWorkflow(seasonSyncConcurrencyProbe)

			env.ExecuteWorkflow(seasonSyncConcurrencyProbe, &model.SeasonsInput{SeasonConcurrency: tc.override})

			require.True(t, env.IsWorkflowCompleted())
			require.NoError(t, env.GetWorkflowError())
			var got int
			require.NoError(t, env.GetWorkflowResult(&got))
			assert.Equal(t, tc.want, got)
		})
	}
}
