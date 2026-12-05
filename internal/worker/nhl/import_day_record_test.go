package nhl

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/go-redis/redismock/v9"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/worker/yahoo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/testsuite"
)

const (
	recordTestGameID   = nhlapi.GameID(2024020001)
	recordTestSeasonID = 20232024
	// recordTestDayFiles is the schedule, five game files and the standings.
	recordTestDayFiles = 7
	// staleCacheReads is how many reads of the stale schedule entry the stale
	// cache would serve; more than the fingerprint and every day importer make.
	staleCacheReads = 20
)

// fakeDayImportStore keeps import records in memory, keyed by season and day.
type fakeDayImportStore struct {
	records map[string]sqlcdb.UpsertNHLDayImportParams
	upserts int
}

func newFakeDayImportStore() *fakeDayImportStore {
	return &fakeDayImportStore{records: map[string]sqlcdb.UpsertNHLDayImportParams{}}
}

func dayImportKey(season int32, day time.Time) string {
	return fmt.Sprintf("%d/%s", season, day.Format(time.DateOnly))
}

func (f *fakeDayImportStore) GetNHLDayImport(_ context.Context, arg sqlcdb.GetNHLDayImportParams) (sqlcdb.GetNHLDayImportRow, error) {
	record, ok := f.records[dayImportKey(arg.Season, arg.Date.Time)]
	if !ok {
		return sqlcdb.GetNHLDayImportRow{}, pgx.ErrNoRows
	}
	return sqlcdb.GetNHLDayImportRow{ImporterVersion: record.ImporterVersion, InputsHash: record.InputsHash}, nil
}

func (f *fakeDayImportStore) UpsertNHLDayImport(_ context.Context, arg sqlcdb.UpsertNHLDayImportParams) error {
	f.records[dayImportKey(arg.Season, arg.Date.Time)] = arg
	f.upserts++
	return nil
}

// fakeFeatureInputs records the seasons whose player feature inputs an
// import marked changed, failing with err when set and, like a database
// call, on a cancelled context.
type fakeFeatureInputs struct {
	seasons []int32
	err     error
	// deadlines records each call's context deadline (zero: none).
	deadlines []time.Time
}

func (f *fakeFeatureInputs) BumpPlayerFeatureInputRevision(ctx context.Context, season int32) error {
	deadline, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, deadline)
	if f.err != nil {
		return f.err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f.seasons = append(f.seasons, season)
	return nil
}

type ImportDayIfChangedSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	day     time.Time
	mem     *store.MemStorage
	records *fakeDayImportStore
	marks   *fakeFeatureInputs
}

func TestImportDayIfChangedSuite(t *testing.T) {
	suite.Run(t, new(ImportDayIfChangedSuite))
}

func (s *ImportDayIfChangedSuite) SetupTest() {
	s.day = time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	s.mem = store.NewMemStorage()
	s.records = newFakeDayImportStore()
	s.marks = &fakeFeatureInputs{}
	seedRegularSeasonSchedule(s.T(), s.mem, s.day, recordTestGameID)
	seedEmptyBoxscore(s.T(), s.mem, s.day, recordTestGameID)
	seedEmptyPlayByPlay(s.T(), s.mem, s.day, recordTestGameID)
	seedEmptyShiftChart(s.T(), s.mem, s.day, recordTestGameID)
	seedEmptyGameStory(s.T(), s.mem, s.day, recordTestGameID)
	seedEmptyStandings(s.T(), s.mem, s.day)
}

func (s *ImportDayIfChangedSuite) input(force bool) ImportDayIfChangedInput {
	return ImportDayIfChangedInput{
		ImportDayInput: ImportDayInput{Date: s.day, Season: 2023, SeasonID: recordTestSeasonID},
		Force:          force,
	}
}

// run executes ImportDayIfChanged with fresh query mocks; importing expects
// the day's one game to be upserted, skipping expects no query at all.
func (s *ImportDayIfChangedSuite) run(force, expectImport bool) ImportDayIfChangedResult {
	q := &MockQueries{}
	if expectImport {
		q.On("UpsertGame", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGameParams")).Return(nil).Once()
	}
	act := &ImportActivities{Storage: s.mem, GobCache: newImportTestGobCache(), Queries: q, DayImports: s.records,
		FeatureInputs: s.marks}
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(act.ImportDayIfChanged)
	future, err := env.ExecuteActivity(act.ImportDayIfChanged, s.input(force))
	s.Require().NoError(err)
	var result ImportDayIfChangedResult
	s.Require().NoError(future.Get(&result))
	q.AssertExpectations(s.T())
	return result
}

func (s *ImportDayIfChangedSuite) onlyRecord() sqlcdb.UpsertNHLDayImportParams {
	s.Require().Len(s.records.records, 1)
	for _, record := range s.records.records {
		return record
	}
	return sqlcdb.UpsertNHLDayImportParams{}
}

func (s *ImportDayIfChangedSuite) TestFirstImportRecordsFingerprint() {
	result := s.run(false, true)

	s.False(result.Skipped)
	record := s.onlyRecord()
	s.Equal(int32(recordTestSeasonID), record.Season)
	s.True(record.Date.Time.Equal(s.day))
	s.Equal(int32(DayImporterVersion), record.ImporterVersion)
	s.Equal(int32(recordTestDayFiles), record.InputFiles)
	s.NotEmpty(record.InputsHash)
	s.Equal([]int32{recordTestSeasonID}, s.marks.seasons, "an imported day marks its season's feature inputs")
}

func (s *ImportDayIfChangedSuite) TestUnchangedDayIsSkipped() {
	s.run(false, true)

	result := s.run(false, false)

	s.True(result.Skipped)
	s.Empty(result.Origins)
	s.Equal(1, s.records.upserts, "a skipped day is not recorded again")
	s.Len(s.marks.seasons, 1, "a skipped day changes no feature input")
}

func (s *ImportDayIfChangedSuite) TestRewrittenFileReimportsDay() {
	s.run(false, true)
	before := s.onlyRecord().InputsHash
	shiftChart := resource.ShiftChart{Date: s.day, GameID: recordTestGameID}.Path()
	data, err := s.mem.Read(context.Background(), shiftChart)
	s.Require().NoError(err)
	s.mem.SetFileWithTime(shiftChart, data, time.Now().Add(time.Minute))

	result := s.run(false, true)

	s.False(result.Skipped)
	s.NotEqual(before, s.onlyRecord().InputsHash)
	s.True(s.run(false, false).Skipped, "the new fingerprint is recorded")
}

func (s *ImportDayIfChangedSuite) TestFileAppearingChangesFingerprint() {
	s.run(false, true)
	series := resource.SeasonSeries{Date: s.day, GameID: recordTestGameID}.Path()
	s.Require().NoError(s.mem.Write(context.Background(), series, []byte("{}")))
	act := &ImportActivities{Storage: s.mem, GobCache: newImportTestGobCache()}

	fingerprint, err := act.dayInputsFingerprint(context.Background(), s.input(false).ImportDayInput)

	s.Require().NoError(err)
	s.NotEqual(s.onlyRecord().InputsHash, fingerprint.Hash)
	s.Equal(recordTestDayFiles, fingerprint.Files)
}

func (s *ImportDayIfChangedSuite) TestImporterVersionChangeReimportsDay() {
	s.run(false, true)
	for key, record := range s.records.records {
		record.ImporterVersion = DayImporterVersion - 1
		s.records.records[key] = record
	}

	result := s.run(false, true)

	s.False(result.Skipped)
	s.Equal(int32(DayImporterVersion), s.onlyRecord().ImporterVersion)
}

func (s *ImportDayIfChangedSuite) TestForceReimportsUnchangedDay() {
	s.run(false, true)

	result := s.run(true, true)

	s.False(result.Skipped)
	s.Equal(2, s.records.upserts)
}

func (s *ImportDayIfChangedSuite) TestFailedImportIsNotRecorded() {
	q := &MockQueries{}
	q.On("UpsertGame", mock.Anything, mock.Anything).Return(errors.New("db failure"))
	act := &ImportActivities{Storage: s.mem, GobCache: newImportTestGobCache(), Queries: q, DayImports: s.records,
		FeatureInputs: s.marks}
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(act.ImportDayIfChanged)

	_, err := env.ExecuteActivity(act.ImportDayIfChanged, s.input(false))

	s.Require().ErrorContains(err, "db failure")
	s.Empty(s.records.records)
	s.Equal([]int32{recordTestSeasonID}, s.marks.seasons, "a failed import may have written rows")
}

// A failed mark leaves the day unrecorded, so the retry imports and marks it
// again instead of skipping a day whose snapshots were never made stale.
func (s *ImportDayIfChangedSuite) TestFailedFeatureMarkIsNotRecorded() {
	s.marks.err = errors.New("revision down")
	q := &MockQueries{}
	q.On("UpsertGame", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGameParams")).Return(nil).Once()
	act := &ImportActivities{Storage: s.mem, GobCache: newImportTestGobCache(), Queries: q, DayImports: s.records,
		FeatureInputs: s.marks}
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(act.ImportDayIfChanged)

	_, err := env.ExecuteActivity(act.ImportDayIfChanged, s.input(false))

	s.Require().ErrorContains(err, "mark player feature inputs of 2024-01-15 changed: revision down")
	s.Empty(s.records.records)
	q.AssertExpectations(s.T())
}

func TestDayInputs_ListsYahooTeamFilesWithoutSchedule(t *testing.T) {
	day := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	const season = 2023
	act := &ImportActivities{Storage: store.NewMemStorage(), GobCache: newImportTestGobCache()}
	teams := []yahoo.TeamInfo{{LeagueID: 1, TeamID: 2}, {LeagueID: 1, TeamID: 3}, {LeagueID: 4, TeamID: 5}}

	inputs, err := act.dayInputs(context.Background(), ImportDayInput{Date: day, Season: season, TeamIDs: teams})

	require.NoError(t, err)
	paths := make([]string, len(inputs))
	for i, r := range inputs {
		paths[i] = r.Path()
	}
	require.Equal(t, []string{
		resource.DailySchedule{Date: day}.Path(),
		resource.DailyStandings{Date: day}.Path(),
		resource.Roster{LeagueID: 1, TeamID: 2, Date: day}.Path(),
		resource.TeamSummary{LeagueID: 1, TeamID: 2, Date: day}.Path(),
		resource.Roster{LeagueID: 1, TeamID: 3, Date: day}.Path(),
		resource.TeamSummary{LeagueID: 1, TeamID: 3, Date: day}.Path(),
		resource.Roster{LeagueID: 4, TeamID: 5, Date: day}.Path(),
		resource.TeamSummary{LeagueID: 4, TeamID: 5, Date: day}.Path(),
		resource.LeagueStandings{Season: season, LeagueID: 1, Date: day}.Path(),
		resource.LeagueStandings{Season: season, LeagueID: 4, Date: day}.Path(),
	}, paths, "one standings snapshot per league, after the team files")
}

// A league standings snapshot captured after the last import changes the
// fingerprint, so the day is imported again.
func TestDayInputsFingerprint_ChangesWhenStandingsAreCaptured(t *testing.T) {
	day := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	const season = 2023
	mem := store.NewMemStorage()
	act := &ImportActivities{Storage: mem, GobCache: newImportTestGobCache()}
	input := ImportDayInput{Date: day, Season: season, TeamIDs: []yahoo.TeamInfo{{LeagueID: 1, TeamID: 2}}}

	before, err := act.dayInputsFingerprint(context.Background(), input)
	require.NoError(t, err)
	standings := resource.LeagueStandings{Season: season, LeagueID: 1, Date: day}
	require.NoError(t, mem.Write(context.Background(), standings.Path(), []byte("<fantasy_content/>")))
	after, err := act.dayInputsFingerprint(context.Background(), input)
	require.NoError(t, err)

	require.NotEqual(t, before.Hash, after.Hash)
	require.Equal(t, before.Files, after.Files, "a missing snapshot is already an input")
}

// A season-series row that fails on database state (here the game's teams)
// is skipped by the importer without failing the day; the day must stay
// unrecorded so the next run retries it with the same files.
func (s *ImportDayIfChangedSuite) TestDayWithSkippedRowsIsNotRecorded() {
	data, err := json.Marshal(&nhlapi.SeasonSeriesMatchup{})
	s.Require().NoError(err)
	series := resource.SeasonSeries{Date: s.day, GameID: recordTestGameID}.Path()
	s.Require().NoError(s.mem.Write(context.Background(), series, data))
	q := &MockQueries{}
	q.On("UpsertGame", mock.Anything, mock.Anything).Return(nil).Once()
	q.On("GetGameTeamIDs", mock.Anything, int64(recordTestGameID)).
		Return(sqlcdb.GetGameTeamIDsRow{}, errors.New("game not visible yet")).Once()
	act := &ImportActivities{Storage: s.mem, GobCache: newImportTestGobCache(), Queries: q, DayImports: s.records,
		FeatureInputs: s.marks}
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(act.ImportDayIfChanged)

	future, err := env.ExecuteActivity(act.ImportDayIfChanged, s.input(false))

	s.Require().NoError(err)
	var result ImportDayIfChangedResult
	s.Require().NoError(future.Get(&result))
	s.False(result.Skipped)
	s.Equal(1, result.SkippedRows)
	s.Empty(s.records.records)
	q.AssertExpectations(s.T())
}

// A three-star row that fails on database state is skipped by the game story
// importer without failing the day; like a skipped season-series row, it
// keeps the day unrecorded.
func (s *ImportDayIfChangedSuite) TestDayWithSkippedGameStoryRowsIsNotRecorded() {
	seedGameStoryWithThreeStar(s.T(), s.mem, s.day)
	q := &MockQueries{}
	q.On("UpsertGame", mock.Anything, mock.Anything).Return(nil).Once()
	q.On("UpsertGameThreeStar", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGameThreeStarParams")).
		Return(errors.New("player not imported yet")).Once()
	act := &ImportActivities{Storage: s.mem, GobCache: newImportTestGobCache(), Queries: q, DayImports: s.records,
		FeatureInputs: s.marks}
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(act.ImportDayIfChanged)

	future, err := env.ExecuteActivity(act.ImportDayIfChanged, s.input(false))

	s.Require().NoError(err)
	var result ImportDayIfChangedResult
	s.Require().NoError(future.Get(&result))
	s.False(result.Skipped)
	s.Equal(1, result.SkippedRows)
	s.Empty(s.records.records)
	q.AssertExpectations(s.T())
}

// newStaleScheduleGobCache returns a cache whose Redis entry for the day's
// schedule is an older schedule without games, as left by a fetch whose Redis
// write failed after it rewrote the file. Every other read misses.
func newStaleScheduleGobCache(t *testing.T, day time.Time) *cache.GobCache {
	t.Helper()
	var stale bytes.Buffer
	require.NoError(t, gob.NewEncoder(&stale).Encode(&nhlapi.DailySchedule{Games: []nhlapi.ScheduleGame{}}))
	redisClient, mockRedis := redismock.NewClientMock()
	mockRedis.MatchExpectationsInOrder(false)
	scheduleKey := core.RedisKey(resource.DailySchedule{Date: day})
	keyPattern := core.RedisResourceKeyPrefix + ".*"
	for range staleCacheReads {
		mockRedis.ExpectGet(scheduleKey).SetVal(stale.String())
	}
	for range staleCacheReads {
		mockRedis.Regexp().ExpectGet(keyPattern).SetErr(redis.Nil)
		mockRedis.Regexp().CustomMatch(anyArgs).ExpectSet(keyPattern, "x", cache.GobCacheTTL).SetVal("OK")
	}
	return cache.NewGobCache(redisClient)
}

// The fingerprint stats the rewritten schedule in storage; the game it lists
// must be fingerprinted and imported, not the stale Redis entry's empty day,
// or the record would make every later run skip the unimported game.
func (s *ImportDayIfChangedSuite) TestStaleRedisEntryIsNotImported() {
	q := &MockQueries{}
	q.On("UpsertGame", mock.Anything, mock.AnythingOfType("sqlcdb.UpsertGameParams")).Return(nil).Once()
	act := &ImportActivities{Storage: s.mem, GobCache: newStaleScheduleGobCache(s.T(), s.day), Queries: q, DayImports: s.records,
		FeatureInputs: s.marks}
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(act.ImportDayIfChanged)

	future, err := env.ExecuteActivity(act.ImportDayIfChanged, s.input(false))

	s.Require().NoError(err)
	var result ImportDayIfChangedResult
	s.Require().NoError(future.Get(&result))
	s.False(result.Skipped)
	s.Equal(int32(recordTestDayFiles), s.onlyRecord().InputFiles)
	q.AssertExpectations(s.T())
}

func TestMarkFeatureInputsOutlivesACancelledActivity(t *testing.T) {
	marks := &fakeFeatureInputs{}
	act := &ImportActivities{FeatureInputs: marks}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.NoError(t, act.markFeatureInputs(ctx, recordTestSeasonID))

	assert.Equal(t, []int32{recordTestSeasonID}, marks.seasons,
		"rows were written before the cancellation, so the season must still be marked")
}

// TestMarkFeatureInputsIsBounded: the mark ignores the activity's
// cancellation but not its own deadline, so a stalled database cannot hold
// the activity forever.
func TestMarkFeatureInputsIsBounded(t *testing.T) {
	marks := &fakeFeatureInputs{}
	act := &ImportActivities{FeatureInputs: marks}
	before := time.Now()

	require.NoError(t, act.markFeatureInputs(context.Background(), recordTestSeasonID))

	require.Len(t, marks.deadlines, 1)
	deadline := marks.deadlines[0]
	require.False(t, deadline.IsZero(), "the mark must run under a deadline")
	assert.False(t, deadline.Before(before.Add(featureInputMarkTimeout)))
	assert.False(t, deadline.After(time.Now().Add(featureInputMarkTimeout)))
}
