package player

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/fixtures/metricsfixtures"
	"github.com/sperano/puckdb/internal/metrics"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	gameLogTestMaxAge = 24 * time.Hour
	// cachedLogPPP and servedLogPPP tell the cached log from the one the NHL
	// API serves now.
	cachedLogPPP = 2
	servedLogPPP = 11
)

var (
	// gameLogTestNow is mid-season 2026-27.
	gameLogTestNow     = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	gameLogTestCurrent = nhl.NewSeason(2026)
	gameLogTestPast    = nhl.NewSeason(2025)
)

func gameLogTestRes(season nhl.Season) resource.PlayerGameLog {
	return resource.PlayerGameLog{PlayerID: refreshTestPlayerID, Season: season, GameType: nhl.GameTypeRegularSeason}
}

// testGameLog is a one-game log with ppp power-play points.
func testGameLog(season nhl.Season, ppp int) *nhl.PlayerGameLog {
	return &nhl.PlayerGameLog{
		Season:   season,
		GameType: nhl.GameTypeRegularSeason,
		GameLog:  []nhl.GameLog{{GameID: nhl.GameID(2026020001), HomeRoadFlag: nhl.HomeRoadHome, PowerPlayPoints: ppp}},
	}
}

// cacheGameLog stores a log with ppp power-play points written at written.
func cacheGameLog(t *testing.T, mem *store.MemStorage, season nhl.Season, ppp int, written time.Time) {
	t.Helper()
	data, err := json.Marshal(testGameLog(season, ppp))
	require.NoError(t, err)
	mem.SetFileWithTime(gameLogTestRes(season).Path(), data, written)
}

// cachedPPP reads the cached log's power-play points.
func cachedPPP(t *testing.T, s store.Storage, season nhl.Season) int {
	t.Helper()
	gameLog, err := resource.ReadParsed(context.Background(), s, gameLogTestRes(season))
	require.NoError(t, err)
	require.Len(t, gameLog.GameLog, 1)
	return gameLog.GameLog[0].PowerPlayPoints
}

func gameLogTestActivities(s store.Storage, client *MockNHLClient, maxAge time.Duration) *Activities {
	return &Activities{
		Storage:       s,
		NHLClient:     client,
		GameLogMaxAge: maxAge,
		Now:           func() time.Time { return gameLogTestNow },
	}
}

func downloadTestGameLog(ctx context.Context, act *Activities, season nhl.Season, refresh bool) (gameLogDownloadStatus, error) {
	return act.downloadPlayerGameLogToCache(ctx, refreshTestPlayerID, season, nhl.GameTypeRegularSeason,
		gameLogDownloadOptions{refresh: refresh})
}

func TestDownloadPlayerGameLogRedownloadsStaleLog(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		season  nhl.Season
		written time.Time
	}{
		{"current season older than max age", gameLogTestCurrent, gameLogTestNow.Add(-gameLogTestMaxAge)},
		{"past season written the day before it was over", gameLogTestPast,
			time.Date(2026, time.June, 30, 23, 59, 59, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mem := store.NewMemStorage()
			cacheGameLog(t, mem, tc.season, cachedLogPPP, tc.written)
			client := &MockNHLClient{}
			client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, tc.season, nhl.GameTypeRegularSeason).
				Return(testGameLog(tc.season, servedLogPPP), nil)

			status, err := downloadTestGameLog(context.Background(), gameLogTestActivities(mem, client, gameLogTestMaxAge), tc.season, false)

			require.NoError(t, err)
			assert.Equal(t, gameLogDownloaded, status)
			assert.Equal(t, servedLogPPP, cachedPPP(t, mem, tc.season))
			client.AssertExpectations(t)
		})
	}
}

func TestDownloadPlayerGameLogKeepsCurrentLog(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		season  nhl.Season
		written time.Time
		maxAge  time.Duration
	}{
		{"younger than max age", gameLogTestCurrent, gameLogTestNow.Add(-gameLogTestMaxAge + time.Second), gameLogTestMaxAge},
		{"written when its season was over", gameLogTestPast, time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC), gameLogTestMaxAge},
		{"max age zero", gameLogTestCurrent, gameLogTestNow.AddDate(0, -1, 0), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mem := store.NewMemStorage()
			cacheGameLog(t, mem, tc.season, cachedLogPPP, tc.written)
			client := &MockNHLClient{}

			status, err := downloadTestGameLog(context.Background(), gameLogTestActivities(mem, client, tc.maxAge), tc.season, false)

			require.NoError(t, err)
			assert.Equal(t, gameLogCached, status)
			assert.Equal(t, cachedLogPPP, cachedPPP(t, mem, tc.season))
			client.AssertNotCalled(t, "PlayerGameLog", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestDownloadPlayerGameLogKeepsStaleLogWhenRefreshFails(t *testing.T) {
	t.Parallel()
	mem := store.NewMemStorage()
	cacheGameLog(t, mem, gameLogTestCurrent, cachedLogPPP, gameLogTestNow.Add(-gameLogTestMaxAge))
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Return(nil, errors.New("API timeout"))

	status, err := downloadTestGameLog(context.Background(), gameLogTestActivities(mem, client, gameLogTestMaxAge), gameLogTestCurrent, false)

	require.NoError(t, err)
	assert.Equal(t, gameLogCached, status)
	assert.Equal(t, cachedLogPPP, cachedPPP(t, mem, gameLogTestCurrent))
	client.AssertExpectations(t)
}

func TestDownloadPlayerGameLogReturnsCancellationOfStaleRefresh(t *testing.T) {
	t.Parallel()
	mem := store.NewMemStorage()
	cacheGameLog(t, mem, gameLogTestCurrent, cachedLogPPP, gameLogTestNow.Add(-gameLogTestMaxAge))
	ctx, cancel := context.WithCancel(context.Background())
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Run(func(mock.Arguments) { cancel() }).Return(nil, context.Canceled)

	_, err := downloadTestGameLog(ctx, gameLogTestActivities(mem, client, gameLogTestMaxAge), gameLogTestCurrent, false)

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, cachedLogPPP, cachedPPP(t, mem, gameLogTestCurrent))
}

func TestDownloadPlayerGameLogReturnsFailedForcedRefresh(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		written time.Time
	}{
		{"current log", gameLogTestNow},
		{"stale log", gameLogTestNow.Add(-gameLogTestMaxAge)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mem := store.NewMemStorage()
			cacheGameLog(t, mem, gameLogTestCurrent, cachedLogPPP, tc.written)
			client := &MockNHLClient{}
			client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
				Return(nil, errors.New("API timeout"))

			_, err := downloadTestGameLog(context.Background(), gameLogTestActivities(mem, client, gameLogTestMaxAge), gameLogTestCurrent, true)

			require.EqualError(t, err, "download: API timeout")
			assert.Equal(t, cachedLogPPP, cachedPPP(t, mem, gameLogTestCurrent))
		})
	}
}

// TestDownloadPlayerGameLogCountsKeptStaleLogAsHit is not parallel: it
// compares the process-global download counter before and after.
func TestDownloadPlayerGameLogCountsKeptStaleLogAsHit(t *testing.T) {
	mem := store.NewMemStorage()
	cacheGameLog(t, mem, gameLogTestCurrent, cachedLogPPP, gameLogTestNow.Add(-gameLogTestMaxAge))
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Return(nil, errors.New("API timeout"))
	hits := metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultHit)
	errs := metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultError)

	_, err := downloadTestGameLog(context.Background(), gameLogTestActivities(mem, client, gameLogTestMaxAge), gameLogTestCurrent, false)

	require.NoError(t, err)
	assert.Equal(t, hits+1, metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultHit))
	assert.Equal(t, errs, metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultError))
}

// gameLogGobActivities returns activities whose gob cache is a miniredis
// server, primed with the cached log's power-play points through a read.
func gameLogGobActivities(t *testing.T, client *MockNHLClient) (*Activities, *miniredis.Miniredis) {
	t.Helper()
	mem := store.NewMemStorage()
	cacheGameLog(t, mem, gameLogTestCurrent, cachedLogPPP, gameLogTestNow.Add(-gameLogTestMaxAge))
	server := miniredis.RunT(t)
	act := gameLogTestActivities(mem, client, gameLogTestMaxAge)
	act.GobCache = cache.NewGobCache(redis.NewClient(&redis.Options{Addr: server.Addr()}))
	require.Equal(t, cachedLogPPP, gobCachedPPP(t, act))
	return act, server
}

// gobCachedPPP reads the log's power-play points the way the import does.
func gobCachedPPP(t *testing.T, act *Activities) int {
	t.Helper()
	gameLog, _, err := act.GobCache.ReadParsedCached(context.Background(), act.Storage, gameLogTestRes(gameLogTestCurrent))
	require.NoError(t, err)
	require.Len(t, gameLog.GameLog, 1)
	return gameLog.GameLog[0].PowerPlayPoints
}

func TestDownloadPlayerGameLogRefreshInvalidatesGobCache(t *testing.T) {
	t.Parallel()
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Return(testGameLog(gameLogTestCurrent, servedLogPPP), nil)
	act, _ := gameLogGobActivities(t, client)

	status, err := downloadTestGameLog(context.Background(), act, gameLogTestCurrent, false)

	require.NoError(t, err)
	assert.Equal(t, gameLogDownloaded, status)
	assert.Equal(t, servedLogPPP, gobCachedPPP(t, act))
}

// Not parallel: it reads the process-wide download counters.
func TestDownloadPlayerGameLogKeepsFileWhenGobInvalidationFails(t *testing.T) {
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Return(testGameLog(gameLogTestCurrent, servedLogPPP), nil)
	act, server := gameLogGobActivities(t, client)
	server.SetError("redis down")
	errs := metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultError)

	_, err := downloadTestGameLog(context.Background(), act, gameLogTestCurrent, false)

	require.EqualError(t, err, "invalidate Redis cache: redis down")
	assert.Equal(t, cachedLogPPP, cachedPPP(t, act.Storage, gameLogTestCurrent))
	assert.Equal(t, errs+1, metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultError))
}

// onWriteStorage runs beforeWrite before each write, standing in for what
// another process does while the log is being replaced.
type onWriteStorage struct {
	*store.MemStorage
	beforeWrite func()
}

func (s *onWriteStorage) Write(ctx context.Context, path string, data []byte) error {
	s.beforeWrite()
	return s.MemStorage.Write(ctx, path, data)
}

// gameLogConcurrentActivities is gameLogGobActivities over a storage whose
// writes first run beforeWrite(act, server).
func gameLogConcurrentActivities(t *testing.T, client *MockNHLClient, beforeWrite func(*Activities, *miniredis.Miniredis)) (*Activities, *miniredis.Miniredis) {
	t.Helper()
	act, server := gameLogGobActivities(t, client)
	s := &onWriteStorage{MemStorage: act.Storage.(*store.MemStorage)}
	s.beforeWrite = func() { beforeWrite(act, server) }
	act.Storage = s
	return act, server
}

func TestDownloadPlayerGameLogRefreshInvalidatesGobRepopulatedDuringWrite(t *testing.T) {
	t.Parallel()
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Return(testGameLog(gameLogTestCurrent, servedLogPPP), nil)
	// A concurrent import misses Redis after the first invalidation and
	// caches the old file again before it is replaced.
	act, _ := gameLogConcurrentActivities(t, client, func(act *Activities, _ *miniredis.Miniredis) {
		require.Equal(t, cachedLogPPP, gobCachedPPP(t, act))
	})

	_, err := downloadTestGameLog(context.Background(), act, gameLogTestCurrent, false)

	require.NoError(t, err)
	assert.Equal(t, servedLogPPP, gobCachedPPP(t, act))
}

// Not parallel: it reads the process-wide download counters.
func TestDownloadPlayerGameLogReturnsFailedInvalidationAfterWrite(t *testing.T) {
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Return(testGameLog(gameLogTestCurrent, servedLogPPP), nil)
	act, server := failFirstPostWriteInvalidation(t, client)
	errs := metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultError)
	misses := metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultMiss)

	_, err := downloadTestGameLog(context.Background(), act, gameLogTestCurrent, false)

	require.EqualError(t, err, "invalidate Redis cache after save: redis down")
	assert.False(t, resource.Exists(context.Background(), act.Storage, gameLogTestRes(gameLogTestCurrent)),
		"the saved log must be deleted so the next run downloads it again")
	assert.Equal(t, errs+1, metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultError))
	assert.Equal(t, misses, metricsfixtures.DownloadCount(t, core.PlayerGameLog, metrics.ResultMiss))

	// The old log a concurrent import cached during the write is still in
	// Redis; the retry downloads the log again and removes it.
	server.SetError("")
	require.Equal(t, cachedLogPPP, gobCachedPPP(t, act))
	status, err := downloadTestGameLog(context.Background(), act, gameLogTestCurrent, false)

	require.NoError(t, err)
	assert.Equal(t, gameLogDownloaded, status)
	assert.Equal(t, servedLogPPP, gobCachedPPP(t, act))
}

// failFirstPostWriteInvalidation is gameLogConcurrentActivities whose first
// write sees a concurrent import cache the old log, then Redis fail, so the
// invalidation after that write fails.
func failFirstPostWriteInvalidation(t *testing.T, client *MockNHLClient) (*Activities, *miniredis.Miniredis) {
	t.Helper()
	first := true
	return gameLogConcurrentActivities(t, client, func(act *Activities, server *miniredis.Miniredis) {
		if !first {
			return
		}
		first = false
		require.Equal(t, cachedLogPPP, gobCachedPPP(t, act))
		server.SetError("redis down")
	})
}

// deleteFailStorage is onWriteStorage whose deletes fail.
type deleteFailStorage struct {
	*onWriteStorage
	deleteErr error
}

func (s *deleteFailStorage) Delete(context.Context, string) error { return s.deleteErr }

func TestDownloadPlayerGameLogJoinsFailedDeleteAfterFailedInvalidation(t *testing.T) {
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Return(testGameLog(gameLogTestCurrent, servedLogPPP), nil)
	act, _ := failFirstPostWriteInvalidation(t, client)
	act.Storage = &deleteFailStorage{onWriteStorage: act.Storage.(*onWriteStorage), deleteErr: errors.New("disk gone")}

	_, err := downloadTestGameLog(context.Background(), act, gameLogTestCurrent, false)

	require.EqualError(t, err, "invalidate Redis cache after save: redis down\ndelete saved log: disk gone")
}

// cancelCheckingDeleteStorage is onWriteStorage whose deletes, like
// FSStorage's, refuse a cancelled context.
type cancelCheckingDeleteStorage struct {
	*onWriteStorage
}

func (s *cancelCheckingDeleteStorage) Delete(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.onWriteStorage.Delete(ctx, path)
}

func TestDownloadPlayerGameLogDeletesSavedLogWhenCancelledDuringWrite(t *testing.T) {
	t.Parallel()
	client := &MockNHLClient{}
	client.On("PlayerGameLog", mock.Anything, refreshTestPlayerID, gameLogTestCurrent, nhl.GameTypeRegularSeason).
		Return(testGameLog(gameLogTestCurrent, servedLogPPP), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The activity is cancelled while the log is written, so the
	// invalidation after the write fails with the cancellation.
	act, _ := gameLogConcurrentActivities(t, client, func(*Activities, *miniredis.Miniredis) { cancel() })
	act.Storage = &cancelCheckingDeleteStorage{onWriteStorage: act.Storage.(*onWriteStorage)}

	_, err := downloadTestGameLog(ctx, act, gameLogTestCurrent, false)

	require.ErrorIs(t, err, context.Canceled)
	assert.EqualError(t, err, "invalidate Redis cache after save: context canceled")
	assert.False(t, resource.Exists(context.Background(), act.Storage, gameLogTestRes(gameLogTestCurrent)),
		"the saved log must be deleted even though the activity context is cancelled")
}

func TestDownloadPlayerGameLogReturnsStatError(t *testing.T) {
	t.Parallel()
	statErr := errors.New("disk gone")
	s := &statFailStorage{MemStorage: store.NewMemStorage(), statErr: statErr}
	client := &MockNHLClient{}

	_, err := downloadTestGameLog(context.Background(), gameLogTestActivities(s, client, gameLogTestMaxAge), gameLogTestCurrent, false)

	require.ErrorIs(t, err, statErr)
	assert.EqualError(t, err, "stat player 8478402 game log: disk gone")
	client.AssertNotCalled(t, "PlayerGameLog", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}
