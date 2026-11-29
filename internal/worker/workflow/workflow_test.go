package workflow

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"sync"
	"testing"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/graph/model"
	worknhl "github.com/sperano/puckdb/internal/worker/nhl"
	workplayer "github.com/sperano/puckdb/internal/worker/player"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/testsuite"
)

// recordLastSavedReport records every progress report the workflow saves and
// returns a func giving the last one (nil before the first save). Saves run
// as local activities on their own goroutines, hence the lock.
func recordLastSavedReport(env *testsuite.TestWorkflowEnvironment) func() *shared.ProgressReport {
	var (
		mu   sync.Mutex
		last *shared.ProgressReport
	)
	env.OnActivity(((*shared.ProgressActivities)(nil)).Save,
		mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(func(_ context.Context, _, _ string, data []byte) error {
			var report shared.ProgressReport
			if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&report); err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			last = &report
			return nil
		}).Maybe()
	return func() *shared.ProgressReport {
		mu.Lock()
		defer mu.Unlock()
		return last
	}
}

// requireTotalIsBarSum checks that a saved report's Total is the sum of its
// bars' totals and equals want, so a report whose bars were never sized
// (both zero) cannot pass.
func requireTotalIsBarSum(t *testing.T, report *shared.ProgressReport, want int) {
	t.Helper()
	require.NotNil(t, report, "no progress report was saved")
	barSum := 0
	for _, group := range report.Groups {
		for _, bar := range group.Bars {
			barSum += bar.Total
		}
	}
	require.Equal(t, want, barSum, "sum of the bars' totals")
	require.Equal(t, barSum, report.Total, "report Total must equal the sum of the bars' totals")
}

// testSeasonW creates a nhl.SeasonInfo for workflow tests.
func testSeasonW(year int, startDate, endDate string) nhl.SeasonInfo {
	return nhl.SeasonInfo{
		ID:             nhl.NewSeason(year),
		StandingsStart: nhl.MustParseDate(startDate),
		StandingsEnd:   nhl.MustParseDate(endDate),
	}
}

// Workflow test suite for FetchSeasons workflows
type FetchSeasonsWorkflowTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestWorkflowEnvironment
}

func (s *FetchSeasonsWorkflowTestSuite) SetupTest() {
	previousLoader := loadYahooSeasons
	loadYahooSeasons = func() shared.YahooSeasonsSnapshot { return shared.YahooSeasonsSnapshot{} }
	s.T().Cleanup(func() { loadYahooSeasons = previousLoader })
	s.env = s.NewTestWorkflowEnvironment()
	s.env.RegisterWorkflow(FetchSeasonsWorkflow)
	s.env.RegisterWorkflow(FetchNHLSeasonWorkflow)
	s.env.RegisterWorkflow(FetchYahooSeasonWorkflow)
	// The per-season counter sizes playoff bars via ListSeasonTeams.
	var pa *worknhl.PlayoffActivities
	s.env.OnActivity(pa.ListSeasonTeams, mock.Anything, mock.Anything).Return([]string{"TOR", "MTL"}, nil).Maybe()
	mockNoUpcomingSeason(s.env)
}

func (s *FetchSeasonsWorkflowTestSuite) AfterTest(suiteName, testName string) {
	s.env.AssertExpectations(s.T())
}

func TestFetchSeasonsWorkflowTestSuite(t *testing.T) {
	suite.Run(t, new(FetchSeasonsWorkflowTestSuite))
}

// Test FetchSeasonsWorkflow with mocked child workflows
func (s *FetchSeasonsWorkflowTestSuite) TestFetchSeasonsWorkflow_Success() {
	input := &model.SeasonsInput{}
	result := worknhl.FetchSeasonsManifestResult{
		Seasons: []nhl.SeasonInfo{
			testSeasonW(2023, "2024-04-14", "2024-04-15"),
		},
		Origin: core.OriginFileSystem,
	}

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(result, nil)
	// Mock the child workflow for each season
	s.env.OnWorkflow(FetchNHLSeasonWorkflow, mock.Anything, mock.Anything).Return(core.OriginCounts{core.OriginRedis: 1}, nil)

	s.env.ExecuteWorkflow(FetchSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())
}

// Test FetchSeasonsWorkflow handles activity error
func (s *FetchSeasonsWorkflowTestSuite) TestFetchSeasonsWorkflow_FetchSeasonsError() {
	input := &model.SeasonsInput{}
	expectedErr := errors.New("failed to fetch seasons")

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(worknhl.FetchSeasonsManifestResult{}, expectedErr)

	s.env.ExecuteWorkflow(FetchSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
}

// Test FetchSeasonsWorkflow handles child workflow error
func (s *FetchSeasonsWorkflowTestSuite) TestFetchSeasonsWorkflow_ChildWorkflowError() {
	input := &model.SeasonsInput{}
	result := worknhl.FetchSeasonsManifestResult{
		Seasons: []nhl.SeasonInfo{
			testSeasonW(2023, "2024-04-14", "2024-04-15"),
		},
		Origin: core.OriginFileSystem,
	}
	expectedErr := errors.New("child workflow failed")

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(result, nil)
	// Mock the child workflow to return an error
	s.env.OnWorkflow(FetchNHLSeasonWorkflow, mock.Anything, mock.Anything).Return((core.OriginCounts)(nil), expectedErr)

	s.env.ExecuteWorkflow(FetchSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
}

// Test FetchSeasonsWorkflow with no seasons
func (s *FetchSeasonsWorkflowTestSuite) TestFetchSeasonsWorkflow_NoSeasons() {
	input := &model.SeasonsInput{}
	result := worknhl.FetchSeasonsManifestResult{
		Seasons: []nhl.SeasonInfo{},
		Origin:  core.OriginFileSystem,
	}

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(result, nil)

	s.env.ExecuteWorkflow(FetchSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())
}

// --- InitializeWorkflow tests ---

type InitializeWorkflowTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestWorkflowEnvironment
}

func (s *InitializeWorkflowTestSuite) SetupTest() {
	s.env = s.NewTestWorkflowEnvironment()
	s.env.RegisterWorkflow(InitializeWorkflow)
}

func (s *InitializeWorkflowTestSuite) AfterTest(suiteName, testName string) {
	s.env.AssertExpectations(s.T())
}

func TestInitializeWorkflowTestSuite(t *testing.T) {
	suite.Run(t, new(InitializeWorkflowTestSuite))
}

func (s *InitializeWorkflowTestSuite) TestInitializeWorkflow_Success() {
	s.mockInitializeSuccess(initializeTestSeasons())

	s.env.ExecuteWorkflow(InitializeWorkflow)

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())

	var result InitializeResult
	s.NoError(s.env.GetWorkflowResult(&result))
	s.Equal(core.OriginRemoteNHLAPI, result.FranchisesOrigin)
	s.Equal(32, result.FranchisesUpserted)
	s.Equal(core.OriginFileSystem, result.SeasonsOrigin)
	s.Equal(3, result.SeasonsUpserted)
	s.Equal(90, result.SeasonTeamsUpserted) // 3 seasons × 30 teams each
}

func (s *InitializeWorkflowTestSuite) TestInitializeWorkflow_FetchFranchisesError() {
	var fa *worknhl.FranchiseActivities
	s.env.OnActivity(fa.FetchFranchises, mock.Anything).Return(
		worknhl.FetchFranchisesResult{}, errors.New("NHL API error"))

	s.env.ExecuteWorkflow(InitializeWorkflow)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
	s.Contains(s.env.GetWorkflowError().Error(), "NHL API error")
}

func (s *InitializeWorkflowTestSuite) TestInitializeWorkflow_UpsertFranchisesError() {
	var fa *worknhl.FranchiseActivities
	s.env.OnActivity(fa.FetchFranchises, mock.Anything).Return(
		worknhl.FetchFranchisesResult{}, nil)
	s.env.OnActivity(fa.UpsertFranchises, mock.Anything).Return(
		worknhl.UpsertFranchisesResult{}, errors.New("database error"))

	s.env.ExecuteWorkflow(InitializeWorkflow)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
	s.Contains(s.env.GetWorkflowError().Error(), "database error")
}

func (s *InitializeWorkflowTestSuite) TestInitializeWorkflow_FetchSeasonsError() {
	var fa *worknhl.FranchiseActivities
	s.env.OnActivity(fa.FetchFranchises, mock.Anything).Return(
		worknhl.FetchFranchisesResult{}, nil)
	s.env.OnActivity(fa.UpsertFranchises, mock.Anything).Return(
		worknhl.UpsertFranchisesResult{FranchisesUpserted: 32}, nil)
	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, mock.Anything).Return(
		worknhl.FetchSeasonsManifestResult{}, errors.New("manifest fetch error"))

	s.env.ExecuteWorkflow(InitializeWorkflow)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
	s.Contains(s.env.GetWorkflowError().Error(), "manifest fetch error")
}

func (s *InitializeWorkflowTestSuite) TestInitializeWorkflow_UpsertSeasonsError() {
	var fa *worknhl.FranchiseActivities
	s.env.OnActivity(fa.FetchFranchises, mock.Anything).Return(
		worknhl.FetchFranchisesResult{}, nil)
	s.env.OnActivity(fa.UpsertFranchises, mock.Anything).Return(
		worknhl.UpsertFranchisesResult{FranchisesUpserted: 32}, nil)
	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, mock.Anything).Return(
		worknhl.FetchSeasonsManifestResult{
			Seasons: []nhl.SeasonInfo{testSeasonW(2023, "2023-10-10", "2024-04-18")},
			Origin:  core.OriginFileSystem,
		}, nil)
	s.env.OnActivity(sa.UpsertSeasons, mock.Anything).Return(
		worknhl.UpsertSeasonsResult{}, errors.New("seasons db error"))

	s.env.ExecuteWorkflow(InitializeWorkflow)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
	s.Contains(s.env.GetWorkflowError().Error(), "seasons db error")
}

// --- ImportSeasonsWorkflow tests ---

type ImportSeasonsWorkflowTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestWorkflowEnvironment
}

func (s *ImportSeasonsWorkflowTestSuite) SetupTest() {
	previousLoader := loadYahooSeasons
	loadYahooSeasons = func() shared.YahooSeasonsSnapshot { return shared.YahooSeasonsSnapshot{} }
	s.T().Cleanup(func() { loadYahooSeasons = previousLoader })
	s.env = s.NewTestWorkflowEnvironment()
	s.env.RegisterWorkflow(ImportSeasonsWorkflow)
	s.env.RegisterWorkflow(ImportNHLSeasonWorkflow)
	s.env.RegisterWorkflow(ImportYahooSeasonWorkflow)
	// The per-season counter sizes playoff bars via ListSeasonTeams.
	var pa *worknhl.PlayoffActivities
	s.env.OnActivity(pa.ListSeasonTeams, mock.Anything, mock.Anything).Return([]string{"TOR", "MTL"}, nil).Maybe()
	mockNoUpcomingSeason(s.env)
}

func (s *ImportSeasonsWorkflowTestSuite) AfterTest(suiteName, testName string) {
	s.env.AssertExpectations(s.T())
}

func TestImportSeasonsWorkflowTestSuite(t *testing.T) {
	suite.Run(t, new(ImportSeasonsWorkflowTestSuite))
}

// Test ImportSeasonsWorkflow with mocked child workflows
func (s *ImportSeasonsWorkflowTestSuite) TestImportSeasonsWorkflow_Success() {
	input := &model.SeasonsInput{}
	result := worknhl.FetchSeasonsManifestResult{
		Seasons: []nhl.SeasonInfo{
			testSeasonW(2023, "2023-10-10", "2023-10-12"),
		},
		Origin: core.OriginFileSystem,
	}

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(result, nil)
	s.env.OnWorkflow(ImportNHLSeasonWorkflow, mock.Anything, mock.Anything, mock.Anything).Return(core.OriginCounts{}, nil)

	s.env.ExecuteWorkflow(ImportSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())
}

// Test ImportSeasonsWorkflow handles activity error
func (s *ImportSeasonsWorkflowTestSuite) TestImportSeasonsWorkflow_FetchSeasonsError() {
	input := &model.SeasonsInput{}
	expectedErr := errors.New("failed to fetch seasons")

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(worknhl.FetchSeasonsManifestResult{}, expectedErr)

	s.env.ExecuteWorkflow(ImportSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
}

// Test ImportSeasonsWorkflow handles child workflow error in Phase 1
func (s *ImportSeasonsWorkflowTestSuite) TestImportSeasonsWorkflow_ChildWorkflowError() {
	input := &model.SeasonsInput{}
	result := worknhl.FetchSeasonsManifestResult{
		Seasons: []nhl.SeasonInfo{
			testSeasonW(2023, "2023-10-10", "2023-10-12"),
		},
		Origin: core.OriginFileSystem,
	}
	expectedErr := errors.New("child workflow failed")

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(result, nil)
	s.env.OnWorkflow(ImportNHLSeasonWorkflow, mock.Anything, mock.Anything, mock.Anything).Return(core.OriginCounts{}, expectedErr)

	s.env.ExecuteWorkflow(ImportSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
}

// Test ImportSeasonsWorkflow with no seasons
func (s *ImportSeasonsWorkflowTestSuite) TestImportSeasonsWorkflow_NoSeasons() {
	input := &model.SeasonsInput{}
	result := worknhl.FetchSeasonsManifestResult{
		Seasons: []nhl.SeasonInfo{},
		Origin:  core.OriginFileSystem,
	}

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(result, nil)

	s.env.ExecuteWorkflow(ImportSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())
}

// Test ImportSeasonsWorkflow with multiple seasons (parallel processing)
func (s *ImportSeasonsWorkflowTestSuite) TestImportSeasonsWorkflow_MultipleSeasons() {
	input := &model.SeasonsInput{}
	result := worknhl.FetchSeasonsManifestResult{
		Seasons: []nhl.SeasonInfo{
			testSeasonW(2022, "2022-10-07", "2022-10-09"),
			testSeasonW(2023, "2023-10-10", "2023-10-12"),
			testSeasonW(2024, "2024-10-08", "2024-10-10"),
		},
		Origin: core.OriginFileSystem,
	}

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(result, nil)
	s.env.OnWorkflow(ImportNHLSeasonWorkflow, mock.Anything, mock.Anything, mock.Anything).Return(core.OriginCounts{}, nil)

	s.env.ExecuteWorkflow(ImportSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())
}

// Test ImportSeasonsWorkflow with custom concurrency
func (s *ImportSeasonsWorkflowTestSuite) TestImportSeasonsWorkflow_WithConcurrency() {
	concurrency := 2
	input := &model.SeasonsInput{
		SeasonConcurrency: &concurrency,
	}
	result := worknhl.FetchSeasonsManifestResult{
		Seasons: []nhl.SeasonInfo{
			testSeasonW(2022, "2022-10-07", "2022-10-09"),
			testSeasonW(2023, "2023-10-10", "2023-10-12"),
		},
		Origin: core.OriginFileSystem,
	}

	var sa *worknhl.SeasonsActivities
	s.env.OnActivity(sa.FetchSeasonsManifest, mock.Anything, input).Return(result, nil)
	s.env.OnWorkflow(ImportNHLSeasonWorkflow, mock.Anything, mock.Anything, mock.Anything).Return(core.OriginCounts{}, nil)

	s.env.ExecuteWorkflow(ImportSeasonsWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())
}

// --- ProcessPlayersWorkflow tests ---

type ProcessPlayersWorkflowTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestWorkflowEnvironment
}

func (s *ProcessPlayersWorkflowTestSuite) SetupTest() {
	s.env = s.NewTestWorkflowEnvironment()
	s.env.RegisterWorkflow(ProcessPlayersWorkflow)
	s.env.RegisterWorkflow(ProcessPlayersWorkflowContinueV2)
}

func (s *ProcessPlayersWorkflowTestSuite) AfterTest(suiteName, testName string) {
	s.env.AssertExpectations(s.T())
}

func TestProcessPlayersWorkflowTestSuite(t *testing.T) {
	suite.Run(t, new(ProcessPlayersWorkflowTestSuite))
}

// Test ProcessPlayersWorkflow handles a manifest creation failure in Phase 1.
func (s *ProcessPlayersWorkflowTestSuite) TestProcessPlayersWorkflow_Phase1_ChildError() {
	input := &ProcessPlayersInput{}

	var playerAct *workplayer.Activities
	s.env.OnActivity(playerAct.CreateProcessPlayersManifest, mock.Anything, mock.Anything).Return(
		workplayer.CreatedManifest{}, errors.New("redis unavailable"))

	s.env.ExecuteWorkflow(ProcessPlayersWorkflow, input)

	s.True(s.env.IsWorkflowCompleted())
	s.Error(s.env.GetWorkflowError())
	s.Contains(s.env.GetWorkflowError().Error(), "redis unavailable")
}
