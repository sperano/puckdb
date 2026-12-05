package nhl

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/go-redis/redismock/v9"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/testsuite"
)

// =============================================================================
// mockBatchResultsImport is a zero-error pgx.BatchResults for import tests.
// (The import_rosters_test.go already defines mockBatchResults in the same
// package, so we reuse it here — no redeclaration needed.)
// =============================================================================

// zeroBatchResults always succeeds — used when we need a no-op batch result.
type zeroBatchResults struct{}

func (zeroBatchResults) Exec() (pgconn.CommandTag, error) {
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}
func (zeroBatchResults) Query() (pgx.Rows, error) { return nil, nil }
func (zeroBatchResults) QueryRow() pgx.Row        { return nil }
func (zeroBatchResults) Close() error             { return nil }
func (zeroBatchResults) Tx() pgx.Tx               { return nil }

// errBatchResults always returns an error from Exec.
type errBatchResults struct{ err error }

func (e errBatchResults) Exec() (pgconn.CommandTag, error) {
	return pgconn.NewCommandTag(""), e.err
}
func (e errBatchResults) Query() (pgx.Rows, error) { return nil, nil }
func (e errBatchResults) QueryRow() pgx.Row        { return nil }
func (e errBatchResults) Close() error             { return nil }
func (e errBatchResults) Tx() pgx.Tx               { return nil }

// =============================================================================
// MockQueries implements the full ImportQueries composite interface for ImportActivities.
// =============================================================================

type MockQueries struct {
	mock.Mock
}

func (m *MockQueries) UpsertGame(ctx context.Context, arg sqlcdb.UpsertGameParams) error {
	return m.Called(ctx, arg).Error(0)
}

func (m *MockQueries) UpsertGameSkaterStatsBatch(ctx context.Context, arg []sqlcdb.UpsertGameSkaterStatsBatchParams) *sqlcdb.UpsertGameSkaterStatsBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewUpsertGameSkaterStatsBatchBatchResults(zeroBatchResults{}, len(arg))
}

func (m *MockQueries) UpsertGameGoalieStatsBatch(ctx context.Context, arg []sqlcdb.UpsertGameGoalieStatsBatchParams) *sqlcdb.UpsertGameGoalieStatsBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewUpsertGameGoalieStatsBatchBatchResults(zeroBatchResults{}, len(arg))
}

func (m *MockQueries) UpsertGameBroadcastBatch(ctx context.Context, arg []sqlcdb.UpsertGameBroadcastBatchParams) *sqlcdb.UpsertGameBroadcastBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewUpsertGameBroadcastBatchBatchResults(zeroBatchResults{}, len(arg))
}

func (m *MockQueries) UpdateSkaterGameLogStats(ctx context.Context, arg sqlcdb.UpdateSkaterGameLogStatsParams) error {
	return m.Called(ctx, arg).Error(0)
}

func (m *MockQueries) UpsertGameThreeStar(ctx context.Context, arg sqlcdb.UpsertGameThreeStarParams) error {
	return m.Called(ctx, arg).Error(0)
}

func (m *MockQueries) UpsertGoalHighlight(ctx context.Context, arg sqlcdb.UpsertGoalHighlightParams) error {
	return m.Called(ctx, arg).Error(0)
}

func (m *MockQueries) UpsertShootoutAttempt(ctx context.Context, arg sqlcdb.UpsertShootoutAttemptParams) error {
	return m.Called(ctx, arg).Error(0)
}

func (m *MockQueries) GetTeamIDByAbbrev(ctx context.Context, arg sqlcdb.GetTeamIDByAbbrevParams) (int64, error) {
	args := m.Called(ctx, arg)
	return args.Get(0).(int64), args.Error(1)
}

func (m *MockQueries) UpsertPlayEventBatch(ctx context.Context, arg []sqlcdb.UpsertPlayEventBatchParams) *sqlcdb.UpsertPlayEventBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewUpsertPlayEventBatchBatchResults(zeroBatchResults{}, len(arg))
}

// UpsertShiftBatch fails every row when the expectation returns an error.
func (m *MockQueries) UpsertShiftBatch(ctx context.Context, arg []sqlcdb.UpsertShiftBatchParams) *sqlcdb.UpsertShiftBatchBatchResults {
	if err, ok := m.Called(ctx, arg).Get(0).(error); ok {
		return sqlcdb.NewUpsertShiftBatchBatchResults(errBatchResults{err: err}, len(arg))
	}
	return sqlcdb.NewUpsertShiftBatchBatchResults(zeroBatchResults{}, len(arg))
}

func (m *MockQueries) DeleteEvenStrengthPairTOIForGame(ctx context.Context, gameID int64) error {
	return m.Called(ctx, gameID).Error(0)
}

func (m *MockQueries) DeleteEvenStrengthSkaterGamesForGame(ctx context.Context, gameID int64) error {
	return m.Called(ctx, gameID).Error(0)
}

func (m *MockQueries) ListEvenStrengthShiftsForGame(ctx context.Context, gameID int64) ([]sqlcdb.ListEvenStrengthShiftsForGameRow, error) {
	args := m.Called(ctx, gameID)
	return args.Get(0).([]sqlcdb.ListEvenStrengthShiftsForGameRow), args.Error(1)
}

func (m *MockQueries) ListEvenStrengthGoalsForGame(ctx context.Context, gameID int64) ([]sqlcdb.ListEvenStrengthGoalsForGameRow, error) {
	args := m.Called(ctx, gameID)
	return args.Get(0).([]sqlcdb.ListEvenStrengthGoalsForGameRow), args.Error(1)
}

func (m *MockQueries) InsertEvenStrengthPairTOI(ctx context.Context, arg sqlcdb.InsertEvenStrengthPairTOIParams) (int64, error) {
	args := m.Called(ctx, arg)
	return args.Get(0).(int64), args.Error(1)
}

func (m *MockQueries) InsertEvenStrengthSkaterGames(ctx context.Context, arg sqlcdb.InsertEvenStrengthSkaterGamesParams) (int64, error) {
	args := m.Called(ctx, arg)
	return args.Get(0).(int64), args.Error(1)
}

func (m *MockQueries) UpsertGameOfficial(ctx context.Context, arg sqlcdb.UpsertGameOfficialParams) error {
	return m.Called(ctx, arg).Error(0)
}

func (m *MockQueries) UpsertGameCoach(ctx context.Context, arg sqlcdb.UpsertGameCoachParams) error {
	return m.Called(ctx, arg).Error(0)
}

func (m *MockQueries) UpsertGameScratch(ctx context.Context, arg sqlcdb.UpsertGameScratchParams) error {
	return m.Called(ctx, arg).Error(0)
}

func (m *MockQueries) GetGameTeamIDs(ctx context.Context, id int64) (sqlcdb.GetGameTeamIDsRow, error) {
	args := m.Called(ctx, id)
	return args.Get(0).(sqlcdb.GetGameTeamIDsRow), args.Error(1)
}

func (m *MockQueries) UpsertStandingsSnapshotBatch(ctx context.Context, arg []sqlcdb.UpsertStandingsSnapshotBatchParams) *sqlcdb.UpsertStandingsSnapshotBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewUpsertStandingsSnapshotBatchBatchResults(zeroBatchResults{}, len(arg))
}

func (m *MockQueries) GetSeasonTeamAbbrevs(ctx context.Context, season int32) ([]sqlcdb.GetSeasonTeamAbbrevsRow, error) {
	args := m.Called(ctx, season)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]sqlcdb.GetSeasonTeamAbbrevsRow), args.Error(1)
}

// =============================================================================
// MockClubStatsUpserter implements ClubStatsUpserter.
// =============================================================================

type MockClubStatsUpserter struct {
	mock.Mock
	// ensured records each EnsurePlayerExistsBatch call's rows; every call
	// fails with ensureErr when it is set.
	ensured   [][]sqlcdb.EnsurePlayerExistsBatchParams
	ensureErr error
}

func (m *MockClubStatsUpserter) EnsurePlayerExistsBatch(_ context.Context, arg []sqlcdb.EnsurePlayerExistsBatchParams) *sqlcdb.EnsurePlayerExistsBatchBatchResults {
	m.ensured = append(m.ensured, arg)
	return sqlcdb.NewEnsurePlayerExistsBatchBatchResults(&mockBatchResults{ExecErr: m.ensureErr}, len(arg))
}

func (m *MockClubStatsUpserter) GetSeasonTeamAbbrevs(ctx context.Context, seasonID int32) ([]sqlcdb.GetSeasonTeamAbbrevsRow, error) {
	args := m.Called(ctx, seasonID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]sqlcdb.GetSeasonTeamAbbrevsRow), args.Error(1)
}

func (m *MockClubStatsUpserter) UpsertClubSkaterStatsBatch(ctx context.Context, arg []sqlcdb.UpsertClubSkaterStatsBatchParams) *sqlcdb.UpsertClubSkaterStatsBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewUpsertClubSkaterStatsBatchBatchResults(zeroBatchResults{}, len(arg))
}

func (m *MockClubStatsUpserter) UpsertClubGoalieStatsBatch(ctx context.Context, arg []sqlcdb.UpsertClubGoalieStatsBatchParams) *sqlcdb.UpsertClubGoalieStatsBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewUpsertClubGoalieStatsBatchBatchResults(zeroBatchResults{}, len(arg))
}

// =============================================================================
// MockSeasonRosterUpserter implements SeasonRosterUpserter.
// =============================================================================

type MockSeasonRosterUpserter struct {
	mock.Mock
}

func (m *MockSeasonRosterUpserter) GetSeasonTeamAbbrevs(ctx context.Context, seasonID int32) ([]sqlcdb.GetSeasonTeamAbbrevsRow, error) {
	args := m.Called(ctx, seasonID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]sqlcdb.GetSeasonTeamAbbrevsRow), args.Error(1)
}

func (m *MockSeasonRosterUpserter) EnsurePlayerExistsBatch(ctx context.Context, arg []sqlcdb.EnsurePlayerExistsBatchParams) *sqlcdb.EnsurePlayerExistsBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewEnsurePlayerExistsBatchBatchResults(zeroBatchResults{}, len(arg))
}

func (m *MockSeasonRosterUpserter) UpsertSeasonRosterBatch(ctx context.Context, arg []sqlcdb.UpsertSeasonRosterBatchParams) *sqlcdb.UpsertSeasonRosterBatchBatchResults {
	m.Called(ctx, arg)
	return sqlcdb.NewUpsertSeasonRosterBatchBatchResults(zeroBatchResults{}, len(arg))
}

// =============================================================================
// Test helpers
// =============================================================================

// newImportTestGobCache builds a permissive gob cache for import tests.
func newImportTestGobCache() *cache.GobCache {
	redisClient, mockRedis := redismock.NewClientMock()
	mockRedis.MatchExpectationsInOrder(false)
	keyPattern := core.RedisResourceKeyPrefix + ".*"
	for range 40 {
		mockRedis.Regexp().ExpectGet(keyPattern).SetErr(redis.Nil)
		mockRedis.Regexp().CustomMatch(anyArgs).ExpectSet(keyPattern, "x", cache.GobCacheTTL).SetVal("OK")
	}
	return cache.NewGobCache(redisClient)
}

// seedRegularSeasonSchedule writes a valid daily schedule with one final regular-season game.
func seedRegularSeasonSchedule(t *testing.T, mem *store.MemStorage, day time.Time, gameID nhlapi.GameID) {
	t.Helper()
	schedule := &nhlapi.DailySchedule{
		Games: []nhlapi.ScheduleGame{
			{ID: gameID, GameState: nhlapi.GameStateOff, GameType: nhlapi.GameTypeRegularSeason},
		},
	}
	data, err := json.Marshal(schedule)
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), resource.DailySchedule{Date: day}.Path(), data))
}

// seedEmptySchedule writes a valid daily schedule with no games.
func seedEmptySchedule(t *testing.T, mem *store.MemStorage, day time.Time) {
	t.Helper()
	data, err := json.Marshal(&nhlapi.DailySchedule{Games: []nhlapi.ScheduleGame{}})
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), resource.DailySchedule{Date: day}.Path(), data))
}

// seedEmptyBoxscore writes a JSON-parseable boxscore with no players.
func seedEmptyBoxscore(t *testing.T, mem *store.MemStorage, day time.Time, gameID nhlapi.GameID) {
	t.Helper()
	b := createTestBoxscore(gameID)
	data, err := json.Marshal(b)
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), resource.Boxscore{Date: day, GameID: gameID}.Path(), data))
}

func seedEmptyPlayByPlay(t *testing.T, mem *store.MemStorage, day time.Time, gameID nhlapi.GameID) {
	t.Helper()
	data, err := json.Marshal(&nhlapi.PlayByPlay{
		Season:            nhlapi.NewSeason(2024),
		GameType:          nhlapi.GameTypeRegularSeason,
		GameState:         nhlapi.GameStateOff,
		GameScheduleState: nhlapi.GameScheduleStateOK,
		PeriodDescriptor:  nhlapi.PeriodDescriptor{PeriodType: nhlapi.PeriodTypeRegulation},
	})
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), resource.PlayByPlay{Date: day, GameID: gameID}.Path(), data))
}

func seedEmptyShiftChart(t *testing.T, mem *store.MemStorage, day time.Time, gameID nhlapi.GameID) {
	t.Helper()
	data, err := json.Marshal(&nhlapi.ShiftChart{})
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), resource.ShiftChart{Date: day, GameID: gameID}.Path(), data))
}

func seedEmptyGameStory(t *testing.T, mem *store.MemStorage, day time.Time, gameID nhlapi.GameID) {
	t.Helper()
	// Summary must be non-nil because processGameStory dereferences it unconditionally.
	// GameType, GameState, GameScheduleState, and Season must all be valid because nhlapi
	// uses custom MarshalJSON/UnmarshalJSON that rejects zero/empty values.
	data, err := json.Marshal(&nhlapi.GameStory{
		Season:            nhlapi.NewSeason(2023),
		GameType:          nhlapi.GameTypeRegularSeason,
		GameState:         nhlapi.GameStateOff,
		GameScheduleState: nhlapi.GameScheduleStateOK,
		Summary:           &nhlapi.GameSummary{},
	})
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), resource.GameStory{Date: day, GameID: gameID}.Path(), data))
}

func seedEmptyStandings(t *testing.T, mem *store.MemStorage, day time.Time) {
	t.Helper()
	data, err := json.Marshal([]nhlapi.Standing{})
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), resource.DailyStandings{Date: day}.Path(), data))
}

// =============================================================================
// ImportGameStoryForDate tests
// =============================================================================

type ImportGameStorySuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
	day time.Time
}

func (s *ImportGameStorySuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
	s.day = time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
}

func TestImportGameStorySuite(t *testing.T) {
	suite.Run(t, new(ImportGameStorySuite))
}

func (s *ImportGameStorySuite) newActivities(mem *store.MemStorage, q ImportQueries) *ImportActivities {
	return &ImportActivities{
		Storage:  mem,
		GobCache: newImportTestGobCache(),
		Queries:  q,
	}
}

func (s *ImportGameStorySuite) TestNoScheduleFile_ReturnsEmpty() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportGameStoryForDate)

	input := ImportGameStoryForDateInput{Season: 20232024, Date: s.day}
	future, err := s.env.ExecuteActivity(act.ImportGameStoryForDate, input)
	s.Require().NoError(err)

	var result *ImportGameStoryForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(0, result.GamesProcessed)
	q.AssertNotCalled(s.T(), "UpsertGameThreeStar")
}

func (s *ImportGameStorySuite) TestEmptySchedule_ReturnsEmpty() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	seedEmptySchedule(s.T(), mem, s.day)

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportGameStoryForDate)

	input := ImportGameStoryForDateInput{Season: 20232024, Date: s.day}
	future, err := s.env.ExecuteActivity(act.ImportGameStoryForDate, input)
	s.Require().NoError(err)

	var result *ImportGameStoryForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(0, result.GamesProcessed)
}

func (s *ImportGameStorySuite) TestGameWithNoStoryFile_SkipsGame() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)
	// No game story file written.

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportGameStoryForDate)

	input := ImportGameStoryForDateInput{Season: 20232024, Date: s.day}
	future, err := s.env.ExecuteActivity(act.ImportGameStoryForDate, input)
	s.Require().NoError(err)

	var result *ImportGameStoryForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(1, result.GamesProcessed)
	s.Equal(0, result.ThreeStarsImported)
}

func (s *ImportGameStorySuite) TestGameWithThreeStars_UpsertsCalled() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)

	star1 := nhlapi.ThreeStar{Star: 1, PlayerID: nhlapi.PlayerID(8478402)}
	star2 := nhlapi.ThreeStar{Star: 2, PlayerID: nhlapi.PlayerID(8477934)}
	stars := []nhlapi.ThreeStar{star1, star2}
	story := &nhlapi.GameStory{
		Season:            nhlapi.NewSeason(2024),
		GameType:          nhlapi.GameTypeRegularSeason,
		GameState:         nhlapi.GameStateOff,
		GameScheduleState: nhlapi.GameScheduleStateOK,
		Summary: &nhlapi.GameSummary{
			ThreeStars: stars,
		},
	}
	data, err := json.Marshal(story)
	s.Require().NoError(err)
	s.Require().NoError(mem.Write(context.Background(), resource.GameStory{Date: s.day, GameID: gameID}.Path(), data))

	q.On("UpsertGameThreeStar", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGameThreeStarParams")).Return(nil).Times(2)

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportGameStoryForDate)

	input := ImportGameStoryForDateInput{Season: 20232024, Date: s.day}
	future, err := s.env.ExecuteActivity(act.ImportGameStoryForDate, input)
	s.Require().NoError(err)

	var result *ImportGameStoryForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(1, result.GamesProcessed)
	s.Empty(result.Errors, "unexpected errors: %v", result.Errors)
	s.Equal(2, result.ThreeStarsImported)
	q.AssertExpectations(s.T())
}

func (s *ImportGameStorySuite) TestGameStoryWithGoalHighlights_UpsertsCalled() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)

	story := &nhlapi.GameStory{
		Season:            nhlapi.NewSeason(2024),
		GameType:          nhlapi.GameTypeRegularSeason,
		GameState:         nhlapi.GameStateOff,
		GameScheduleState: nhlapi.GameScheduleStateOK,
		Summary: &nhlapi.GameSummary{
			Scoring: []nhlapi.PeriodScoring{
				{
					PeriodDescriptor: nhlapi.PeriodDescriptor{Number: 1, PeriodType: nhlapi.PeriodTypeRegulation},
					Goals: []nhlapi.GoalSummary{
						{EventID: 42, PlayerID: nhlapi.PlayerID(8478402), TimeInPeriod: "05:00"},
						{EventID: 43, PlayerID: nhlapi.PlayerID(8477934), TimeInPeriod: "10:00"},
					},
				},
			},
		},
	}
	data, err := json.Marshal(story)
	s.Require().NoError(err)
	s.Require().NoError(mem.Write(context.Background(), resource.GameStory{Date: s.day, GameID: gameID}.Path(), data))

	q.On("UpsertGoalHighlight", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGoalHighlightParams")).Return(nil).Times(2)

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportGameStoryForDate)

	input := ImportGameStoryForDateInput{Season: 20232024, Date: s.day}
	future, err := s.env.ExecuteActivity(act.ImportGameStoryForDate, input)
	s.Require().NoError(err)

	var result *ImportGameStoryForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(2, result.HighlightsImported)
	q.AssertExpectations(s.T())
}

func (s *ImportGameStorySuite) TestThreeStarUpsertError_RecordedInErrors() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)

	stars := []nhlapi.ThreeStar{{Star: 1, PlayerID: nhlapi.PlayerID(1)}}
	story := &nhlapi.GameStory{
		Season:            nhlapi.NewSeason(2024),
		GameType:          nhlapi.GameTypeRegularSeason,
		GameState:         nhlapi.GameStateOff,
		GameScheduleState: nhlapi.GameScheduleStateOK,
		Summary:           &nhlapi.GameSummary{ThreeStars: stars},
	}
	data, err := json.Marshal(story)
	s.Require().NoError(err)
	s.Require().NoError(mem.Write(context.Background(), resource.GameStory{Date: s.day, GameID: gameID}.Path(), data))

	q.On("UpsertGameThreeStar", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGameThreeStarParams")).Return(errors.New("db error"))

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportGameStoryForDate)

	input := ImportGameStoryForDateInput{Season: 20232024, Date: s.day}
	future, err := s.env.ExecuteActivity(act.ImportGameStoryForDate, input)
	s.Require().NoError(err) // processGameStory errors are accumulated, not returned

	var result *ImportGameStoryForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(0, result.ThreeStarsImported)
	s.NotEmpty(result.Errors)
}

// =============================================================================
// ImportPlayByPlayForDate tests
// =============================================================================

type ImportPlayByPlaySuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
	day time.Time
}

func (s *ImportPlayByPlaySuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
	s.day = time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
}

func TestImportPlayByPlaySuite(t *testing.T) {
	suite.Run(t, new(ImportPlayByPlaySuite))
}

func (s *ImportPlayByPlaySuite) newActivities(mem *store.MemStorage, q ImportQueries) *ImportActivities {
	return &ImportActivities{
		Storage:  mem,
		GobCache: newImportTestGobCache(),
		Queries:  q,
	}
}

func (s *ImportPlayByPlaySuite) TestNoScheduleFile_ReturnsEmpty() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportPlayByPlayForDate)

	input := ImportPlayByPlayForDateInput{shared.DateSeasonInput{Date: s.day, Season: 2023}}
	future, err := s.env.ExecuteActivity(act.ImportPlayByPlayForDate, input)
	s.Require().NoError(err)

	var result ImportPlayByPlayForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(0, result.GamesProcessed)
	s.Equal(0, result.EventsImported)
}

func (s *ImportPlayByPlaySuite) TestNonFinalGame_IsSkipped() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	// PRE state game — shouldSkipGame returns true
	schedule := &nhlapi.DailySchedule{
		Games: []nhlapi.ScheduleGame{
			{ID: nhlapi.GameID(2024020001), GameState: nhlapi.GameStatePreGame, GameType: nhlapi.GameTypeRegularSeason},
		},
	}
	data, err := json.Marshal(schedule)
	s.Require().NoError(err)
	s.Require().NoError(mem.Write(context.Background(), resource.DailySchedule{Date: s.day}.Path(), data))

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportPlayByPlayForDate)

	input := ImportPlayByPlayForDateInput{shared.DateSeasonInput{Date: s.day, Season: 2023}}
	future, err := s.env.ExecuteActivity(act.ImportPlayByPlayForDate, input)
	s.Require().NoError(err)

	var result ImportPlayByPlayForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(0, result.GamesProcessed)
}

func (s *ImportPlayByPlaySuite) TestMissingPBPFile_ReturnsError() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)
	// No PBP file written.

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportPlayByPlayForDate)

	input := ImportPlayByPlayForDateInput{shared.DateSeasonInput{Date: s.day, Season: 2023}}
	_, err := s.env.ExecuteActivity(act.ImportPlayByPlayForDate, input)
	s.Require().Error(err)
	s.Contains(err.Error(), "play-by-play file missing")
}

func (s *ImportPlayByPlaySuite) TestEmptyPlays_SkipsBatch() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)
	seedEmptyPlayByPlay(s.T(), mem, s.day, gameID)

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportPlayByPlayForDate)

	input := ImportPlayByPlayForDateInput{shared.DateSeasonInput{Date: s.day, Season: 2023}}
	future, err := s.env.ExecuteActivity(act.ImportPlayByPlayForDate, input)
	s.Require().NoError(err)

	var result ImportPlayByPlayForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(0, result.GamesProcessed)
	s.Equal(0, result.EventsImported)
	q.AssertNotCalled(s.T(), "UpsertPlayEventBatch")
}

func (s *ImportPlayByPlaySuite) TestWithPlays_CallsBatch() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)

	pbp := &nhlapi.PlayByPlay{
		Season:            nhlapi.NewSeason(2024),
		GameType:          nhlapi.GameTypeRegularSeason,
		GameState:         nhlapi.GameStateOff,
		GameScheduleState: nhlapi.GameScheduleStateOK,
		PeriodDescriptor:  nhlapi.PeriodDescriptor{PeriodType: nhlapi.PeriodTypeRegulation},
		Plays: []nhlapi.PlayEvent{
			{EventID: 1, TypeCode: 505, TypeDescKey: "shot-on-goal", PeriodDescriptor: nhlapi.PeriodDescriptor{PeriodType: nhlapi.PeriodTypeRegulation}},
			{EventID: 2, TypeCode: 516, TypeDescKey: "goal", PeriodDescriptor: nhlapi.PeriodDescriptor{PeriodType: nhlapi.PeriodTypeRegulation}},
		},
	}
	data, err := json.Marshal(pbp)
	s.Require().NoError(err)
	s.Require().NoError(mem.Write(context.Background(), resource.PlayByPlay{Date: s.day, GameID: gameID}.Path(), data))

	q.On("UpsertPlayEventBatch", mock.Anything, mock.MatchedBy(func(params []sqlcdb.UpsertPlayEventBatchParams) bool {
		return len(params) == 2
	})).Return(nil)

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportPlayByPlayForDate)

	input := ImportPlayByPlayForDateInput{shared.DateSeasonInput{Date: s.day, Season: 2023}}
	future, err := s.env.ExecuteActivity(act.ImportPlayByPlayForDate, input)
	s.Require().NoError(err)

	var result ImportPlayByPlayForDateResult
	s.Require().NoError(future.Get(&result))
	s.Equal(1, result.GamesProcessed)
	s.Equal(2, result.EventsImported)
	q.AssertExpectations(s.T())
}

// =============================================================================
// ImportStandingsForDate tests
// =============================================================================

type ImportStandingsSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
	day time.Time
}

func (s *ImportStandingsSuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
	s.day = time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
}

func TestImportStandingsSuite(t *testing.T) {
	suite.Run(t, new(ImportStandingsSuite))
}

func (s *ImportStandingsSuite) newActivities(mem *store.MemStorage, q ImportQueries) *ImportActivities {
	return &ImportActivities{
		Storage:  mem,
		GobCache: newImportTestGobCache(),
		Queries:  q,
	}
}

func (s *ImportStandingsSuite) TestNoStandingsFile_Noop() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportStandingsForDate)

	input := shared.DateSeasonInput{Date: s.day, Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportStandingsForDate, input)
	s.Require().NoError(err)
	q.AssertNotCalled(s.T(), "UpsertStandingsSnapshotBatch")
}

func (s *ImportStandingsSuite) TestEmptyStandings_Noop() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	seedEmptyStandings(s.T(), mem, s.day)

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportStandingsForDate)

	input := shared.DateSeasonInput{Date: s.day, Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportStandingsForDate, input)
	s.Require().NoError(err)
	q.AssertNotCalled(s.T(), "UpsertStandingsSnapshotBatch")
}

func (s *ImportStandingsSuite) TestWithStandings_CallsBatch() {
	mem := store.NewMemStorage()
	q := &MockQueries{}

	confName := "Eastern"
	confAbbrev := "E"
	standings := []nhlapi.Standing{
		{
			TeamAbbrev:       nhlapi.LocalizedString{Default: "MTL"},
			DivisionName:     "Atlantic",
			DivisionAbbrev:   "A",
			ConferenceName:   &confName,
			ConferenceAbbrev: &confAbbrev,
			Wins:             30, Losses: 20, OTLosses: 5, Points: 65,
		},
		{
			TeamAbbrev:     nhlapi.LocalizedString{Default: "TOR"},
			DivisionName:   "Atlantic",
			DivisionAbbrev: "A",
			Wins:           28, Losses: 22, OTLosses: 5, Points: 61,
		},
	}
	data, err := json.Marshal(standings)
	s.Require().NoError(err)
	s.Require().NoError(mem.Write(context.Background(), resource.DailyStandings{Date: s.day}.Path(), data))

	q.On("GetSeasonTeamAbbrevs", mock.Anything, int32(20232024)).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{
			{TeamID: 8, Abbrev: "MTL"},
			{TeamID: 10, Abbrev: "TOR"},
		}, nil)
	q.On("UpsertStandingsSnapshotBatch", mock.Anything, mock.MatchedBy(func(params []sqlcdb.UpsertStandingsSnapshotBatchParams) bool {
		if len(params) != 2 {
			return false
		}
		return params[0].TeamID == 8 && params[1].TeamID == 10 &&
			params[0].Season == 20232024 && params[1].Season == 20232024
	})).Return(nil)

	act := s.newActivities(mem, q)
	s.env.RegisterActivity(act.ImportStandingsForDate)

	input := shared.DateSeasonInput{Date: s.day, Season: 2023}
	_, err = s.env.ExecuteActivity(act.ImportStandingsForDate, input)
	s.Require().NoError(err)
	q.AssertExpectations(s.T())
}

// =============================================================================
// ImportPlayerGameLogsBatch tests
// =============================================================================

type ImportPlayerGameLogsBatchSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env   *testsuite.TestActivityEnvironment
	marks *fakeFeatureInputs
}

func (s *ImportPlayerGameLogsBatchSuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
	s.marks = &fakeFeatureInputs{}
}

func TestImportPlayerGameLogsBatchSuite(t *testing.T) {
	suite.Run(t, new(ImportPlayerGameLogsBatchSuite))
}

func (s *ImportPlayerGameLogsBatchSuite) TestEmptyPlayerIDs_ReturnsEmpty() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	act := &ImportActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		Queries:       q,
		FeatureInputs: s.marks,
	}
	s.env.RegisterActivity(act.ImportPlayerGameLogsBatch)

	input := ImportPlayerGameLogsBatchInput{
		Season:    nhlapi.NewSeason(2023),
		PlayerIDs: []int64{},
	}
	future, err := s.env.ExecuteActivity(act.ImportPlayerGameLogsBatch, input)
	s.Require().NoError(err)

	var result *ImportPlayerGameLogsBatchResult
	s.Require().NoError(future.Get(&result))
	s.Equal(0, result.PlayersProcessed)
	s.Equal(0, result.GamesUpdated)
}

func (s *ImportPlayerGameLogsBatchSuite) TestPlayerWithNoFile_IsSkipped() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	act := &ImportActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		Queries:       q,
		FeatureInputs: s.marks,
	}
	s.env.RegisterActivity(act.ImportPlayerGameLogsBatch)

	input := ImportPlayerGameLogsBatchInput{
		Season:    nhlapi.NewSeason(2023),
		PlayerIDs: []int64{8478402, 8477934},
	}
	future, err := s.env.ExecuteActivity(act.ImportPlayerGameLogsBatch, input)
	s.Require().NoError(err)

	var result *ImportPlayerGameLogsBatchResult
	s.Require().NoError(future.Get(&result))
	s.Equal(0, result.PlayersProcessed)
}

func (s *ImportPlayerGameLogsBatchSuite) TestPlayerWithZeroStatEntries_ProcessedWithNoUpdates() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	season := nhlapi.NewSeason(2023)
	playerID := int64(8478402)

	gameLog := &nhlapi.PlayerGameLog{
		Season:   season,
		GameType: nhlapi.GameTypeRegularSeason,
		GameLog: []nhlapi.GameLog{
			{GameID: nhlapi.GameID(2024020001), HomeRoadFlag: nhlapi.HomeRoadHome, PowerPlayPoints: 0},
		},
	}
	data, err := json.Marshal(gameLog)
	s.Require().NoError(err)
	res := resource.PlayerGameLog{
		PlayerID: nhlapi.NewPlayerID(playerID),
		Season:   season,
		GameType: nhlapi.GameTypeRegularSeason,
	}
	s.Require().NoError(mem.Write(context.Background(), res.Path(), data))

	act := &ImportActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		Queries:       q,
		FeatureInputs: s.marks,
	}
	s.env.RegisterActivity(act.ImportPlayerGameLogsBatch)

	input := ImportPlayerGameLogsBatchInput{
		Season:    season,
		PlayerIDs: []int64{playerID},
	}
	future, err := s.env.ExecuteActivity(act.ImportPlayerGameLogsBatch, input)
	s.Require().NoError(err)

	var result *ImportPlayerGameLogsBatchResult
	s.Require().NoError(future.Get(&result))
	s.Equal(1, result.PlayersProcessed)
	s.Equal(0, result.GamesUpdated)
	s.Empty(s.marks.seasons, "no updated row, no feature input changed")
}

func (s *ImportPlayerGameLogsBatchSuite) TestPlayerWithPPP_UpdatesCalled() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	season := nhlapi.NewSeason(2023)
	playerID := int64(8478402)
	gwg := 1

	gameLog := &nhlapi.PlayerGameLog{
		Season:   season,
		GameType: nhlapi.GameTypeRegularSeason,
		GameLog: []nhlapi.GameLog{
			{GameID: nhlapi.GameID(2024020001), HomeRoadFlag: nhlapi.HomeRoadHome, PowerPlayPoints: 2, GameWinningGoals: &gwg},
		},
	}
	data, err := json.Marshal(gameLog)
	s.Require().NoError(err)
	res := resource.PlayerGameLog{
		PlayerID: nhlapi.NewPlayerID(playerID),
		Season:   season,
		GameType: nhlapi.GameTypeRegularSeason,
	}
	s.Require().NoError(mem.Write(context.Background(), res.Path(), data))

	q.On("UpdateSkaterGameLogStats", mock.Anything, mock.AnythingOfType("sqlcdb.UpdateSkaterGameLogStatsParams")).Return(nil)

	act := &ImportActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		Queries:       q,
		FeatureInputs: s.marks,
	}
	s.env.RegisterActivity(act.ImportPlayerGameLogsBatch)

	input := ImportPlayerGameLogsBatchInput{
		Season:    season,
		PlayerIDs: []int64{playerID},
	}
	future, err := s.env.ExecuteActivity(act.ImportPlayerGameLogsBatch, input)
	s.Require().NoError(err)

	var result *ImportPlayerGameLogsBatchResult
	s.Require().NoError(future.Get(&result))
	s.Equal(1, result.PlayersProcessed)
	s.Equal(1, result.GamesUpdated)
	s.Equal([]int32{20232024}, s.marks.seasons, "power-play points are a feature input")
	q.AssertExpectations(s.T())
}

// seedPPPGameLog caches a game log of playerID with power-play points in
// one game, regular-season or playoff.
func (s *ImportPlayerGameLogsBatchSuite) seedPPPGameLog(mem *store.MemStorage, playerID int64, gameType nhlapi.GameType) {
	season := nhlapi.NewSeason(2023)
	data, err := json.Marshal(&nhlapi.PlayerGameLog{
		Season: season, GameType: gameType,
		GameLog: []nhlapi.GameLog{{GameID: nhlapi.GameID(2024020001), HomeRoadFlag: nhlapi.HomeRoadHome, PowerPlayPoints: 1}},
	})
	s.Require().NoError(err)
	res := resource.PlayerGameLog{PlayerID: nhlapi.NewPlayerID(playerID), Season: season, GameType: gameType}
	s.Require().NoError(mem.Write(context.Background(), res.Path(), data))
}

func (s *ImportPlayerGameLogsBatchSuite) runBatch(q *MockQueries, mem *store.MemStorage,
	input ImportPlayerGameLogsBatchInput) error {
	act := &ImportActivities{Storage: mem, GobCache: newImportTestGobCache(), Queries: q, FeatureInputs: s.marks}
	s.env.RegisterActivity(act.ImportPlayerGameLogsBatch)
	_, err := s.env.ExecuteActivity(act.ImportPlayerGameLogsBatch, input)
	return err
}

func (s *ImportPlayerGameLogsBatchSuite) TestPlayoffUpdates_DoNotMarkFeatureInputs() {
	mem := store.NewMemStorage()
	const playerID = int64(8478402)
	s.seedPPPGameLog(mem, playerID, nhlapi.GameTypePlayoffs)
	q := &MockQueries{}
	q.On("UpdateSkaterGameLogStats", mock.Anything, mock.AnythingOfType("sqlcdb.UpdateSkaterGameLogStatsParams")).Return(nil).Once()

	err := s.runBatch(q, mem, ImportPlayerGameLogsBatchInput{
		Season: nhlapi.NewSeason(2023), PlayerIDs: []int64{playerID}, Playoffs: true,
	})

	s.Require().NoError(err)
	s.Empty(s.marks.seasons, "playoff games feed no player feature")
	q.AssertExpectations(s.T())
}

func (s *ImportPlayerGameLogsBatchSuite) TestFailedUpdate_StillMarksTheRowsWrittenBefore() {
	mem := store.NewMemStorage()
	const first, second = int64(8478402), int64(8477934)
	s.seedPPPGameLog(mem, first, nhlapi.GameTypeRegularSeason)
	s.seedPPPGameLog(mem, second, nhlapi.GameTypeRegularSeason)
	q := &MockQueries{}
	q.On("UpdateSkaterGameLogStats", mock.Anything, mock.MatchedBy(func(p sqlcdb.UpdateSkaterGameLogStatsParams) bool {
		return p.PlayerID == first
	})).Return(nil).Once()
	q.On("UpdateSkaterGameLogStats", mock.Anything, mock.MatchedBy(func(p sqlcdb.UpdateSkaterGameLogStatsParams) bool {
		return p.PlayerID == second
	})).Return(errors.New("db failure")).Once()

	err := s.runBatch(q, mem, ImportPlayerGameLogsBatchInput{Season: nhlapi.NewSeason(2023), PlayerIDs: []int64{first, second}})

	s.Require().ErrorContains(err, "import game log for player 8477934: db failure")
	s.Equal([]int32{20232024}, s.marks.seasons)
	q.AssertExpectations(s.T())
}

func (s *ImportPlayerGameLogsBatchSuite) TestFailedFeatureMark_FailsTheBatch() {
	mem := store.NewMemStorage()
	const playerID = int64(8478402)
	s.seedPPPGameLog(mem, playerID, nhlapi.GameTypeRegularSeason)
	s.marks.err = errors.New("revision down")
	q := &MockQueries{}
	q.On("UpdateSkaterGameLogStats", mock.Anything, mock.AnythingOfType("sqlcdb.UpdateSkaterGameLogStatsParams")).Return(nil).Once()

	err := s.runBatch(q, mem, ImportPlayerGameLogsBatchInput{Season: nhlapi.NewSeason(2023), PlayerIDs: []int64{playerID}})

	s.Require().ErrorContains(err, "mark player feature inputs of season 20232024 changed: revision down")
}

// =============================================================================
// CollectSeasonSkaters tests
// =============================================================================

type CollectSeasonSkatersSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
}

func (s *CollectSeasonSkatersSuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
}

func TestCollectSeasonSkatersSuite(t *testing.T) {
	suite.Run(t, new(CollectSeasonSkatersSuite))
}

func (s *CollectSeasonSkatersSuite) TestEmptyDateRange_ReturnsEmpty() {
	mem := store.NewMemStorage()
	act := &ImportActivities{Storage: mem, GobCache: newImportTestGobCache()}
	s.env.RegisterActivity(act.CollectSeasonSkaters)

	// End before start — no iteration.
	endDate := time.Date(2024, 1, 5, 0, 0, 0, 0, time.UTC)
	input := CollectSeasonSkatersInput{
		Season: nhlapi.SeasonInfo{
			ID:             nhlapi.NewSeason(2023),
			StandingsStart: nhlapi.DateFromTime(time.Date(2024, 1, 10, 0, 0, 0, 0, time.UTC)),
			StandingsEnd:   nhlapi.DateFromTime(endDate),
		},
		EndDate: endDate,
	}
	future, err := s.env.ExecuteActivity(act.CollectSeasonSkaters, input)
	s.Require().NoError(err)

	var manifest SeasonSkaterManifest
	s.Require().NoError(future.Get(&manifest))
	s.Empty(manifest.PlayerIDs)
}

func (s *CollectSeasonSkatersSuite) TestSingleDayWithPlayers_CollectsIDs() {
	mem := store.NewMemStorage()
	day := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	gameID := nhlapi.GameID(2024020001)

	seedBoxscoreDay(s.T(), mem, day, gameID, []nhlapi.SkaterStats{
		{PlayerID: nhlapi.PlayerID(8478402), Name: nhlapi.LocalizedString{Default: "Player One"}, Position: "C"},
		{PlayerID: nhlapi.PlayerID(8477934), Name: nhlapi.LocalizedString{Default: "Player Two"}, Position: "LW"},
	})

	act := &ImportActivities{Storage: mem, GobCache: newImportTestGobCache()}
	s.env.RegisterActivity(act.CollectSeasonSkaters)

	input := CollectSeasonSkatersInput{
		Season: nhlapi.SeasonInfo{
			ID:             nhlapi.NewSeason(2023),
			StandingsStart: nhlapi.DateFromTime(day),
			StandingsEnd:   nhlapi.DateFromTime(day),
		},
		EndDate: day,
	}
	future, err := s.env.ExecuteActivity(act.CollectSeasonSkaters, input)
	s.Require().NoError(err)

	var manifest SeasonSkaterManifest
	s.Require().NoError(future.Get(&manifest))
	s.Equal([]int64{8477934, 8478402}, manifest.PlayerIDs, "unique skaters, ascending")
}

// =============================================================================
// importClubStats (SeasonsActivities) tests
// =============================================================================

type ImportClubStatsSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
}

func (s *ImportClubStatsSuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
}

func TestImportClubStatsSuite(t *testing.T) {
	suite.Run(t, new(ImportClubStatsSuite))
}

func (s *ImportClubStatsSuite) TestGetTeamsError_ReturnsError() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return(nil, errors.New("db error"))

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache(), ClubStatsQueries: q}
	s.env.RegisterActivity(act.ImportClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportClubStats, input)
	s.Require().Error(err)
	s.Contains(err.Error(), "get season teams")
}

func (s *ImportClubStatsSuite) TestNoTeams_LogsWarning_ReturnsNil() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{}, nil)

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache(), ClubStatsQueries: q}
	s.env.RegisterActivity(act.ImportClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportClubStats, input)
	s.Require().NoError(err)
	q.AssertExpectations(s.T())
}

func (s *ImportClubStatsSuite) TestTeamWithNoCacheFile_Skipped() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache(), ClubStatsQueries: q}
	s.env.RegisterActivity(act.ImportClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportClubStats, input)
	s.Require().NoError(err)
	// Batch methods should not have been called.
	q.AssertNotCalled(s.T(), "UpsertClubSkaterStatsBatch")
	q.AssertNotCalled(s.T(), "UpsertClubGoalieStatsBatch")
}

func (s *ImportClubStatsSuite) TestWithSkaterStats_CallsBatch() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	for _, gameType := range gameTypesToFetch {
		clubStats := &nhlapi.ClubStats{
			Season:   nhlapi.NewSeason(2023),
			GameType: gameType,
			Skaters: []nhlapi.ClubSkaterStats{
				{PlayerID: nhlapi.PlayerID(8478402), GamesPlayed: 60, Goals: 30},
			},
			Goalies: []nhlapi.ClubGoalieStats{},
		}
		res := resource.ClubStatsResource{Season: nhlapi.NewSeason(2023), TeamAbbrev: "EDM", GameType: gameType}
		data, err := json.Marshal(clubStats)
		s.Require().NoError(err)
		s.Require().NoError(mem.Write(context.Background(), res.Path(), data))
	}

	q.On("UpsertClubSkaterStatsBatch", mock.Anything, mock.MatchedBy(func(params []sqlcdb.UpsertClubSkaterStatsBatchParams) bool {
		return len(params) == 1
	})).Return(nil).Times(len(gameTypesToFetch))

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache(), ClubStatsQueries: q}
	s.env.RegisterActivity(act.ImportClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportClubStats, input)
	s.Require().NoError(err)
	q.AssertExpectations(s.T())
}

// =============================================================================
// ImportSeasonRosters (SeasonsActivities) tests
// =============================================================================

type ImportSeasonRostersSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
}

func (s *ImportSeasonRostersSuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
}

func TestImportSeasonRostersSuite(t *testing.T) {
	suite.Run(t, new(ImportSeasonRostersSuite))
}

func (s *ImportSeasonRostersSuite) TestGetTeamsError_ReturnsError() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return(nil, errors.New("db error"))

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache(), RosterQueries: q}
	s.env.RegisterActivity(act.ImportSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportSeasonRosters, input)
	s.Require().Error(err)
	s.Contains(err.Error(), "get season teams")
}

func (s *ImportSeasonRostersSuite) TestNoTeams_ReturnsNil() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{}, nil)

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache(), RosterQueries: q}
	s.env.RegisterActivity(act.ImportSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportSeasonRosters, input)
	s.Require().NoError(err)
}

func (s *ImportSeasonRostersSuite) TestTeamWithNoCacheFile_Skipped() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache(), RosterQueries: q}
	s.env.RegisterActivity(act.ImportSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.ImportSeasonRosters, input)
	s.Require().NoError(err)
	q.AssertNotCalled(s.T(), "EnsurePlayerExistsBatch")
	q.AssertNotCalled(s.T(), "UpsertSeasonRosterBatch")
}

func (s *ImportSeasonRostersSuite) TestWithRosterData_CallsBatch() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	players := testRosterPlayers()
	roster := &nhlapi.Roster{Forwards: players[:1], Defensemen: players[1:]}
	data, err := json.Marshal(roster)
	s.Require().NoError(err)
	res := resource.SeasonRoster{Season: nhlapi.NewSeason(2023), TeamAbbrev: "EDM"}
	s.Require().NoError(mem.Write(context.Background(), res.Path(), data))

	q.On("EnsurePlayerExistsBatch", mock.Anything, mock.Anything).Return(nil)
	q.On("UpsertSeasonRosterBatch", mock.Anything, mock.Anything).Return(nil)

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache(), RosterQueries: q}
	s.env.RegisterActivity(act.ImportSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err = s.env.ExecuteActivity(act.ImportSeasonRosters, input)
	s.Require().NoError(err)
	q.AssertExpectations(s.T())
}

// =============================================================================
// FetchSeasonRosters tests
// =============================================================================

type FetchSeasonRostersSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
}

func (s *FetchSeasonRostersSuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
}

func TestFetchSeasonRostersSuite(t *testing.T) {
	suite.Run(t, new(FetchSeasonRostersSuite))
}

func (s *FetchSeasonRostersSuite) TestGetTeamsError_ReturnsError() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return(nil, errors.New("db error"))

	act := &SeasonsActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		RosterQueries: q,
		NHLClient:     &MockNHLClient{},
	}
	s.env.RegisterActivity(act.FetchSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchSeasonRosters, input)
	s.Require().Error(err)
	s.Contains(err.Error(), "get season teams")
}

func (s *FetchSeasonRostersSuite) TestNoTeams_ReturnsNil() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{}, nil)

	act := &SeasonsActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		RosterQueries: q,
		NHLClient:     &MockNHLClient{},
	}
	s.env.RegisterActivity(act.FetchSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchSeasonRosters, input)
	s.Require().NoError(err)
}

func (s *FetchSeasonRostersSuite) TestCacheHit_DoesNotCallAPI() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	client := &MockNHLClient{}

	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	seedSettledClubSchedule(s.T(), mem, 2023, "EDM")
	season := nhlapi.NewSeason(2023)
	res := resource.SeasonRoster{Season: nhlapi.NewSeason(2023), TeamAbbrev: "EDM"}
	roster := &nhlapi.Roster{}
	data, err := json.Marshal(roster)
	s.Require().NoError(err)
	s.Require().NoError(mem.Write(context.Background(), res.Path(), data))

	act := &SeasonsActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		RosterQueries: q,
		NHLClient:     client,
	}
	s.env.RegisterActivity(act.FetchSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err = s.env.ExecuteActivity(act.FetchSeasonRosters, input)
	s.Require().NoError(err)
	client.AssertNotCalled(s.T(), "RosterSeason", mock.Anything, mock.Anything, season)
}

func (s *FetchSeasonRostersSuite) TestCacheMiss_CallsAPI() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	client := &MockNHLClient{}

	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	season := nhlapi.NewSeason(2023)
	roster := &nhlapi.Roster{Forwards: testRosterPlayers()[:1]}
	client.On("RosterSeason", mock.Anything, "EDM", season).Return(roster, nil)

	act := &SeasonsActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		RosterQueries: q,
		NHLClient:     client,
	}
	s.env.RegisterActivity(act.FetchSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchSeasonRosters, input)
	s.Require().NoError(err)
	client.AssertExpectations(s.T())
	assert.True(s.T(), mem.Exists(context.Background(), resource.SeasonRoster{Season: nhlapi.NewSeason(2023), TeamAbbrev: "EDM"}.Path()))
}

func (s *FetchSeasonRostersSuite) TestAPINotFound_IsSkipped() {
	mem := store.NewMemStorage()
	q := &MockSeasonRosterUpserter{}
	client := &MockNHLClient{}

	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	season := nhlapi.NewSeason(2023)
	client.On("RosterSeason", mock.Anything, "EDM", season).Return(nil, nhlapi.ErrNotFound)

	act := &SeasonsActivities{
		Storage:       mem,
		GobCache:      newImportTestGobCache(),
		RosterQueries: q,
		NHLClient:     client,
	}
	s.env.RegisterActivity(act.FetchSeasonRosters)

	input := FetchSeasonRostersInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchSeasonRosters, input)
	s.Require().NoError(err)
	client.AssertExpectations(s.T())
}

// =============================================================================
// FetchClubStats tests
// =============================================================================

type FetchClubStatsSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
}

func (s *FetchClubStatsSuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
}

func TestFetchClubStatsSuite(t *testing.T) {
	suite.Run(t, new(FetchClubStatsSuite))
}

func (s *FetchClubStatsSuite) TestGetTeamsError_ReturnsError() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return(nil, errors.New("db error"))

	act := &SeasonsActivities{
		Storage:          mem,
		GobCache:         newImportTestGobCache(),
		ClubStatsQueries: q,
		NHLClient:        &MockNHLClient{},
	}
	s.env.RegisterActivity(act.FetchClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchClubStats, input)
	s.Require().Error(err)
	s.Contains(err.Error(), "get season teams")
}

func (s *FetchClubStatsSuite) TestNoTeams_ReturnsNil() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{}, nil)

	act := &SeasonsActivities{
		Storage:          mem,
		GobCache:         newImportTestGobCache(),
		ClubStatsQueries: q,
		NHLClient:        &MockNHLClient{},
	}
	s.env.RegisterActivity(act.FetchClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchClubStats, input)
	s.Require().NoError(err)
}

func (s *FetchClubStatsSuite) TestCacheHit_DoesNotCallAPI() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	client := &MockNHLClient{}

	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	seedSettledClubSchedule(s.T(), mem, 2023, "EDM")
	for _, gameType := range gameTypesToFetch {
		res := resource.ClubStatsResource{Season: nhlapi.NewSeason(2023), TeamAbbrev: "EDM", GameType: gameType}
		stats := &nhlapi.ClubStats{Season: nhlapi.NewSeason(2023), GameType: gameType}
		data, err := json.Marshal(stats)
		s.Require().NoError(err)
		s.Require().NoError(mem.Write(context.Background(), res.Path(), data))
	}

	act := &SeasonsActivities{
		Storage:          mem,
		GobCache:         newImportTestGobCache(),
		ClubStatsQueries: q,
		NHLClient:        client,
	}
	s.env.RegisterActivity(act.FetchClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchClubStats, input)
	s.Require().NoError(err)
	client.AssertNotCalled(s.T(), "ClubStats")
}

func (s *FetchClubStatsSuite) TestCacheMiss_CallsAPI() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	client := &MockNHLClient{}

	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	season := nhlapi.NewSeason(2023)
	for _, gameType := range gameTypesToFetch {
		stats := &nhlapi.ClubStats{Season: season, GameType: gameType}
		client.On("ClubStats", mock.Anything, "EDM", season, gameType).Return(stats, nil)
	}

	act := &SeasonsActivities{
		Storage:          mem,
		GobCache:         newImportTestGobCache(),
		ClubStatsQueries: q,
		NHLClient:        client,
	}
	s.env.RegisterActivity(act.FetchClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchClubStats, input)
	s.Require().NoError(err)
	client.AssertExpectations(s.T())
}

func (s *FetchClubStatsSuite) TestAPINotFound_IsSkipped() {
	mem := store.NewMemStorage()
	q := &MockClubStatsUpserter{}
	client := &MockNHLClient{}

	q.On("GetSeasonTeamAbbrevs", mock.Anything, mock.AnythingOfType("int32")).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 22, Abbrev: "EDM"}}, nil)

	season := nhlapi.NewSeason(2023)
	for _, gameType := range gameTypesToFetch {
		client.On("ClubStats", mock.Anything, "EDM", season, gameType).Return(nil, nhlapi.ErrNotFound)
	}

	act := &SeasonsActivities{
		Storage:          mem,
		GobCache:         newImportTestGobCache(),
		ClubStatsQueries: q,
		NHLClient:        client,
	}
	s.env.RegisterActivity(act.FetchClubStats)

	input := FetchClubStatsInput{Season: 2023}
	_, err := s.env.ExecuteActivity(act.FetchClubStats, input)
	s.Require().NoError(err)
	client.AssertExpectations(s.T())
}

// =============================================================================
// importDay tests
// =============================================================================

type ImportDaySuite struct {
	suite.Suite
	day time.Time
}

func (s *ImportDaySuite) SetupTest() {
	s.day = time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
}

func TestImportDaySuite(t *testing.T) {
	suite.Run(t, new(ImportDaySuite))
}

func (s *ImportDaySuite) newActivities(mem *store.MemStorage, q ImportQueries) *ImportActivities {
	return &ImportActivities{
		Storage:  mem,
		GobCache: newImportTestGobCache(),
		Queries:  q,
	}
}

// seedAllImportData seeds all cache files required by importDay with a single
// regular-season final game that has no players, goals, or officials.
// Season series is intentionally omitted so processSeasonSeries returns early
// (no file → no GetGameTeamIDs call needed).
func (s *ImportDaySuite) seedAllImportData(mem *store.MemStorage, gameID nhlapi.GameID) {
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)
	seedEmptyBoxscore(s.T(), mem, s.day, gameID)
	seedEmptyPlayByPlay(s.T(), mem, s.day, gameID)
	seedEmptyShiftChart(s.T(), mem, s.day, gameID)
	seedEmptyGameStory(s.T(), mem, s.day, gameID)
	// SeasonSeries intentionally omitted — processSeasonSeries is a no-op without it.
	seedEmptyStandings(s.T(), mem, s.day)
}

func (s *ImportDaySuite) TestNoFiles_ReturnsEmptyCounts() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	// All sub-methods are no-ops when no schedule file exists.

	act := s.newActivities(mem, q)
	input := ImportDayInput{
		Date:     s.day,
		Season:   2023,
		SeasonID: 20232024,
		TeamIDs:  nil,
	}
	probe, _ := runImportDayWith(s.T(), act, input)

	s.Empty(probe.Err)
	s.Equal(core.OriginCounts{}, probe.Result.Origins)
}

func (s *ImportDaySuite) TestWithCachedGame_ProcessesAllStages() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	s.seedAllImportData(mem, gameID)

	// The empty boxscore has no players so no skater/goalie batch calls happen.
	// UpsertGame will be called once for the game.
	// Empty standings file → UpsertStandingsSnapshotBatch is not called.
	// Season series file omitted → GetGameTeamIDs is not called.
	q.On("UpsertGame", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGameParams")).Return(nil)

	act := s.newActivities(mem, q)
	input := ImportDayInput{
		Date:     s.day,
		Season:   2023,
		SeasonID: 20232024,
		TeamIDs:  nil,
	}
	probe, _ := runImportDayWith(s.T(), act, input)

	s.Empty(probe.Err)
	q.AssertExpectations(s.T())
}

func (s *ImportDaySuite) TestBoxscoreImportError_PropagatesError() {
	mem := store.NewMemStorage()
	q := &MockQueries{}
	gameID := nhlapi.GameID(2024020001)
	seedRegularSeasonSchedule(s.T(), mem, s.day, gameID)
	seedEmptyBoxscore(s.T(), mem, s.day, gameID)

	q.On("UpsertGame", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGameParams")).
		Return(errors.New("db failure"))

	act := s.newActivities(mem, q)
	input := ImportDayInput{
		Date:     s.day,
		Season:   2023,
		SeasonID: 20232024,
	}
	probe, _ := runImportDayWith(s.T(), act, input)

	s.Contains(probe.Err, "import boxscores")
	s.Require().ErrorContains(probe.Cause, "db failure")
}
