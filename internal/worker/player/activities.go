// Package player holds ProcessPlayers' per-batch activities: deduplicating
// the consolidated boxscore player list (consolidate.go), importing each
// player's landing and matching it to a Yahoo ID (via internal/matching)
// from a Redis-cached ID pool (process_batch.go, yahoo_id_pool.go,
// yahoo_pool_ensure.go), the durable manifest that ProcessPlayers chains
// store their player list in and read it from, but only when the boxscore
// list is non-empty (manifest.go, manifest_activities.go, manifest_store.go;
// an empty list ends the chain with nothing to process), and the unmatched/verification reports (report_unmatched.go,
// verify_unmatched.go).
package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog/log"
	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/metrics"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/activity"
)

// PlayerCareerUpserter is the interface for player career database operations.
type PlayerCareerUpserter interface {
	UpsertPlayerAwardBatch(ctx context.Context, arg []sqlcdb.UpsertPlayerAwardBatchParams) *sqlcdb.UpsertPlayerAwardBatchBatchResults
	UpsertPlayerSeasonTotalBatch(ctx context.Context, arg []sqlcdb.UpsertPlayerSeasonTotalBatchParams) *sqlcdb.UpsertPlayerSeasonTotalBatchBatchResults
	UpsertInternationalSeasonTeam(ctx context.Context, arg sqlcdb.UpsertInternationalSeasonTeamParams) error
}

// NamesakeSeasonLister lists the NHL seasons of a player's namesakes, for
// the Yahoo matcher's seasons step.
type NamesakeSeasonLister interface {
	ListNamesakeNHLSeasons(ctx context.Context, arg sqlcdb.ListNamesakeNHLSeasonsParams) ([]sqlcdb.ListNamesakeNHLSeasonsRow, error)
}

// MatchedPlayerLister tells which NHL players already have a Yahoo ID, so
// phase 3 does not report a Yahoo player under a namesake matched to another
// Yahoo ID.
type MatchedPlayerLister interface {
	ListPlayerIDsWithYahooID(ctx context.Context, ids []int64) ([]int64, error)
}

// ActivityQueries is every pool-scoped query the player activities run, the single
// dependency NewActivities spreads over Queries, CareerQueries, LeaguePlayers,
// Namesakes and MatchedPlayers.
type ActivityQueries interface {
	PlayerUpserter
	PlayerCareerUpserter
	YahooLeaguePlayerLister
	NamesakeSeasonLister
	MatchedPlayerLister
}

var _ ActivityQueries = (*sqlcdb.Queries)(nil)

// Activities groups player-related activities with their dependencies.
// Queries, CareerQueries, LeaguePlayers, Namesakes and MatchedPlayers stay separate narrow seams for tests; the worker
// builds the struct with NewActivities.
type Activities struct {
	Storage       store.Storage
	NHLClient     shared.NHLClient
	RedisClient   *redis.Client
	GobCache      *cache.GobCache
	Queries       PlayerUpserter
	CareerQueries PlayerCareerUpserter
	// LeaguePlayers seeds the Yahoo ID pool with the Yahoo API's players.
	LeaguePlayers YahooLeaguePlayerLister
	// Namesakes gives the matcher the seasons of a player's NHL namesakes;
	// nil skips the seasons step (matching.MatchYahooIDBySeasons).
	Namesakes NamesakeSeasonLister
	// MatchedPlayers lets phase 3 skip NHL namesakes already matched to a
	// Yahoo ID; nil skips none.
	MatchedPlayers MatchedPlayerLister
	// YahooPlayerPages downloads public Yahoo Sports player pages, for the
	// birth dates the game player lists lack (yahoo_birth_dates.go); it must
	// apply the process's Yahoo rate limit. Nil: only stored pages are read.
	YahooPlayerPages shared.Downloader
	// Now is the clock that dates recorded Yahoo player page 404s and
	// checks their age and the age of cached player landings; nil: time.Now.
	Now                    func() time.Time
	BoxscorePlayerCacheTTL time.Duration
	// LandingMaxAge is the age past which an active player's cached landing
	// page is downloaded again (--player-landing-max-age), so its season
	// totals follow the season; zero: a cached landing is never downloaded
	// again.
	LandingMaxAge time.Duration
	// GameLogMaxAge is the age past which a cached player game log written
	// before its season was over is downloaded again
	// (--player-game-log-max-age), so the power-play points it alone carries
	// follow the season; zero: a cached game log is never downloaded again
	// (unless the workflow forces a refresh).
	GameLogMaxAge time.Duration
	// Manifests holds the durable player manifests and per-player errors of
	// ProcessPlayers chains.
	Manifests ProcessPlayersStore
}

// NewActivities returns a copy of deps with Queries, CareerQueries, LeaguePlayers,
// Namesakes and MatchedPlayers set to queries, so the worker cannot leave one nil; values already set in deps
// are replaced. Manifests stays the caller's: it is a transactional store,
// not a pool-scoped query.
func NewActivities(queries ActivityQueries, deps Activities) *Activities {
	deps.Queries = queries
	deps.CareerQueries = queries
	deps.LeaguePlayers = queries
	deps.Namesakes = queries
	deps.MatchedPlayers = queries
	return &deps
}

// --- Player landing activities ---

// FetchPlayerLandingsBatch fetches player landing pages for a batch of players.
func (a *Activities) FetchPlayerLandingsBatch(
	ctx context.Context,
	players []store.BoxscorePlayer,
) (shared.FetchStats, error) {
	result := shared.FetchStats{}

	for _, p := range players {
		status, err := a.cachePlayerLanding(ctx, p)
		if err != nil {
			return result, err
		}

		switch status {
		case playerLandingCached:
			result.CacheHits++
		case playerLandingDownloaded:
			result.Downloaded++
		case playerLandingMissing:
			result.Missing++
		}
	}

	log.Debug().
		Int("downloaded", result.Downloaded).
		Int("cache_hits", result.CacheHits).
		Int("missing", result.Missing).
		Int("batch_size", len(players)).
		Msg("Player landing batch complete")

	return result, nil
}

type playerLandingStatus int

const (
	playerLandingDownloaded playerLandingStatus = iota
	playerLandingCached
	playerLandingMissing
)

// cachePlayerLanding is the per-player step shared by every batch activity
// that needs a player's landing page in storage. It stops on cancellation,
// records a heartbeat so a long batch stays within the activity heartbeat
// timeout, downloads the landing if needed and counts the download metric.
func (a *Activities) cachePlayerLanding(ctx context.Context, p store.BoxscorePlayer) (playerLandingStatus, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	activity.RecordHeartbeat(ctx, p.ID)

	status, err := a.ensurePlayerLandingCached(ctx, nhl.PlayerID(p.ID), p)
	if err != nil {
		log.Error().Err(err).Int64("player_id", p.ID).Msg("Failed to download player landing")
		return 0, err
	}

	switch status {
	case playerLandingCached:
		metrics.IncDownload(core.PlayerLanding, metrics.ResultHit)
	case playerLandingDownloaded:
		metrics.IncDownload(core.PlayerLanding, metrics.ResultMiss)
	case playerLandingMissing:
		metrics.IncDownload(core.PlayerLanding, metrics.ResultMissing)
	}
	return status, nil
}

// ensurePlayerLandingCached downloads player landing data unless it is
// cached and current (cachedLandingState). A stale cached page is
// downloaded again. When that download fails, a cached page that parses
// is kept (keepStaleLanding); a cached page that does not parse is handled
// as a page never cached: a 404 marks the player missing and any other
// error is returned, so the batch retries. Returns a status indicating
// whether data was downloaded, already cached, or missing (404).
//
// fetch-player-landings and process-players may refresh the same stale page
// at the same time: both download it and both write it. Writes are atomic
// (a temp file renamed into place), so the duplicate costs one NHL request
// and is accepted rather than coordinated across workers.
func (a *Activities) ensurePlayerLandingCached(
	ctx context.Context,
	playerID nhl.PlayerID,
	boxscorePlayer store.BoxscorePlayer,
) (playerLandingStatus, error) {
	missingRes := resource.MissingPlayerLanding{PlayerID: playerID}
	landingRes := resource.PlayerLanding{PlayerID: playerID}

	if resource.Exists(ctx, a.Storage, missingRes) {
		log.Debug().Str("player_id", playerID.String()).Msg("Player landing already marked as missing")
		return playerLandingMissing, nil
	}

	cached, err := a.cachedLandingState(ctx, landingRes)
	if err != nil {
		return 0, err
	}
	if cached == landingCurrent {
		log.Debug().Str("player_id", playerID.String()).Msg("Player landing already cached")
		return playerLandingCached, nil
	}

	landing, err := a.NHLClient.PlayerLanding(ctx, playerID)
	if err != nil {
		notFound := errors.Is(err, nhl.ErrNotFound)
		// An unreadable page answering 404 is handled as a page never
		// cached: its bytes cannot stand in for the landing.
		if cached == landingStale || (cached == landingUnreadable && !notFound) {
			return a.keepStaleLanding(ctx, landingRes, cached, err)
		}
		if notFound {
			a.saveMissingPlayerLanding(ctx, missingRes, boxscorePlayer)
			return playerLandingMissing, nil
		}
		return 0, err
	}
	if err := resource.WriteParsed(ctx, a.Storage, landingRes, landing); err != nil {
		return 0, fmt.Errorf("write player %s landing to cache: %w", playerID.String(), err)
	}
	return playerLandingDownloaded, nil
}

// saveMissingPlayerLanding records that the NHL answered 404 for a player
// with no usable cached landing (none, or one that does not parse), so the page is not requested again.
func (a *Activities) saveMissingPlayerLanding(
	ctx context.Context,
	missingRes resource.MissingPlayerLanding,
	boxscorePlayer store.BoxscorePlayer,
) {
	missingInfo := store.MissingPlayerLandingData{
		FirstName: boxscorePlayer.FirstName,
		LastName:  boxscorePlayer.LastName,
		Position:  boxscorePlayer.Position,
	}
	playerID := missingRes.PlayerID.String()
	if err := resource.WriteParsed(ctx, a.Storage, missingRes, &missingInfo); err != nil {
		log.Warn().Err(err).Str("player_id", playerID).Msg("Failed to save missing player landing")
		return
	}
	log.Info().Str("player_id", playerID).Msg("Saved player as missing (404)")
}

// --- Boxscore player loading activities ---

// LoadSeasonBoxscorePlayers reads the cached boxscore player list from Redis
// for a single season.
func (a *Activities) LoadSeasonBoxscorePlayers(ctx context.Context, seasonStartYear int) ([]store.BoxscorePlayer, error) {
	season := nhl.NewSeason(seasonStartYear)
	players, err := cache.LoadBoxscorePlayers(ctx, a.RedisClient, season)
	if err != nil {
		return nil, fmt.Errorf("load boxscore players for %d: %w", season.ID(), err)
	}
	return players, nil
}

// LoadAllBoxscorePlayers loads the consolidated player set from Redis.
func (a *Activities) LoadAllBoxscorePlayers(ctx context.Context) ([]store.BoxscorePlayer, error) {
	return cache.LoadAllBoxscorePlayers(ctx, a.RedisClient)
}

// --- Player game log activities ---

// DownloadPlayerGameLogsInput specifies which player game logs to download.
type DownloadPlayerGameLogsInput struct {
	PlayerIDs   []int64 // NHL player IDs, whose regular-season logs are downloaded
	StartSeason int     // Season start year (e.g., 2024 for 2024-2025 season)
	// PlayoffPlayerIDs are the players whose playoff logs are downloaded
	// too: those of PlayerIDs who played a playoff game this season.
	PlayoffPlayerIDs []int64
	// RefreshCurrent overwrites cached files for this season. The workflow
	// decides which seasons get it (explicit season range, or the latest
	// season) — see FetchPlayerLogsWorkflow; activities must not gate it on
	// nhl.Current(), whose July-1 rollover froze just-ended seasons.
	RefreshCurrent bool
	TotalPlayers   int // Total players across all batches (for Redis progress reporting)
}

// DownloadPlayerGameLogsResult contains download statistics.
type DownloadPlayerGameLogsResult struct {
	Players    int // Number of players processed in this batch
	Downloaded int
	CacheHits  int
	// PlayoffLogsMissing counts the playoff logs the NHL API does not have
	// (not found); they are skipped, not errors.
	PlayoffLogsMissing int
	Errors             []string
}

// DownloadPlayerGameLogsBatch downloads player game logs for a batch of players.
func (a *Activities) DownloadPlayerGameLogsBatch(ctx context.Context, input DownloadPlayerGameLogsInput) (*DownloadPlayerGameLogsResult, error) {
	defer metrics.TrackActivityDuration("DownloadPlayerGameLogsBatch")()

	result := &DownloadPlayerGameLogsResult{
		Players: len(input.PlayerIDs),
	}

	if len(input.PlayerIDs) == 0 {
		return result, nil
	}

	season := nhl.NewSeason(input.StartSeason)
	playoffPlayers := make(map[int64]bool, len(input.PlayoffPlayerIDs))
	for _, id := range input.PlayoffPlayerIDs {
		playoffPlayers[id] = true
	}

	for _, playerID := range input.PlayerIDs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		activity.RecordHeartbeat(ctx, playerID)
		pid := nhl.PlayerID(playerID)
		if err := a.downloadPlayerLog(ctx, result, pid, season, nhl.GameTypeRegularSeason, input.RefreshCurrent); err != nil {
			return result, err
		}
		if !playoffPlayers[playerID] {
			continue
		}
		if err := a.downloadPlayerLog(ctx, result, pid, season, nhl.GameTypePlayoffs, input.RefreshCurrent); err != nil {
			return result, err
		}
	}

	log.Info().
		Int("players", len(input.PlayerIDs)).
		Int("start_season", input.StartSeason).
		Int("downloaded", result.Downloaded).
		Int("cache_hits", result.CacheHits).
		Int("playoff_logs_missing", result.PlayoffLogsMissing).
		Int("errors", len(result.Errors)).
		Msg("Download player game logs batch complete")

	return result, nil
}

// downloadPlayerLog downloads one player's log of one game type and counts
// the outcome in result: a download error is recorded in result.Errors, a
// playoff log the API does not have in result.PlayoffLogsMissing. Only a
// cancelled ctx is returned.
func (a *Activities) downloadPlayerLog(ctx context.Context, result *DownloadPlayerGameLogsResult, playerID nhl.PlayerID,
	season nhl.Season, gameType nhl.GameType, refresh bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	status, err := a.downloadPlayerGameLogToCache(ctx, playerID, season, gameType, gameLogDownloadOptions{refresh: refresh})
	switch {
	case err != nil && gameType == nhl.GameTypePlayoffs && errors.Is(err, nhl.ErrNotFound):
		log.Debug().Str("player_id", playerID.String()).Str("season", season.String()).Msg("No playoff game log, skipping")
		result.PlayoffLogsMissing++
	case err != nil:
		result.Errors = append(result.Errors, fmt.Sprintf("player %d season %s %s: %v", playerID, season, gameType, err))
	case status == gameLogDownloaded:
		result.Downloaded++
	default:
		result.CacheHits++
	}
	return nil
}

// gameLogDownloadStatus indicates the result of a download attempt.
type gameLogDownloadStatus int

const (
	gameLogDownloaded gameLogDownloadStatus = iota
	gameLogCached
)

// savedGameLogDeleteTimeout bounds deleteSavedGameLog, which runs detached
// from the activity's cancellation.
const savedGameLogDeleteTimeout = 10 * time.Second

// gameLogDownloadOptions controls download behavior.
type gameLogDownloadOptions struct {
	refresh bool // True if cached files for this season should be overwritten
}

// downloadPlayerGameLogToCache downloads a single player game log to cache.
// A cached log is used as is unless opts.refresh forces a download or it is
// stale (cachedGameLogState). When the download of a stale log fails, the
// log is kept (counted as a cache hit) and retried on the next run, except
// for a forced refresh or a cancelled context, which return the error.
func (a *Activities) downloadPlayerGameLogToCache(ctx context.Context, playerID nhl.PlayerID, season nhl.Season, gameType nhl.GameType, opts gameLogDownloadOptions) (gameLogDownloadStatus, error) {
	gameLogRes := resource.PlayerGameLog{PlayerID: playerID, Season: season, GameType: gameType}
	cached, err := a.cachedGameLogState(ctx, gameLogRes)
	if err != nil {
		metrics.IncDownload(core.PlayerGameLog, metrics.ResultError)
		return gameLogCached, err
	}
	logEvent := func(msg string) {
		log.Debug().Str("player_id", playerID.String()).Str("season", season.String()).
			Str("game_type", gameType.String()).Msg(msg)
	}
	switch {
	case cached == gameLogCurrent && !opts.refresh:
		logEvent("PlayerGameLog already cached")
		metrics.IncDownload(core.PlayerGameLog, metrics.ResultHit)
		return gameLogCached, nil
	case cached != gameLogAbsent:
		logEvent("Refreshing cached player log")
	}

	gameLog, err := a.NHLClient.PlayerGameLog(ctx, playerID, season, gameType)
	if err != nil {
		if cached == gameLogStale && !opts.refresh && ctx.Err() == nil {
			log.Warn().Err(err).Str("player_id", playerID.String()).Str("season", season.String()).
				Str("game_type", gameType.String()).Msg("Stale player game log refresh failed, using the cached log")
			metrics.IncDownload(core.PlayerGameLog, metrics.ResultHit)
			return gameLogCached, nil
		}
		metrics.IncDownload(core.PlayerGameLog, metrics.ResultError)
		return gameLogDownloaded, fmt.Errorf("download: %w", err)
	}

	return gameLogDownloaded, a.saveGameLog(ctx, gameLogRes, gameLog)
}

// saveGameLog writes a downloaded game log to the cache. Its Redis (gob)
// entry is removed before and after the write, so the import reads the new
// file rather than the replaced log until the entry's TTL, even when a
// concurrent import cached the old file while it was being replaced. When
// the first removal fails, the error is returned and the cached file is left
// unchanged; when the second fails, the new file is deleted and the error
// returned, so the next run downloads the log again and retries the removal
// instead of taking the new file as current and keeping a stale entry.
func (a *Activities) saveGameLog(ctx context.Context, gameLogRes resource.PlayerGameLog, gameLog *nhl.PlayerGameLog) error {
	content, err := json.Marshal(gameLog)
	if err != nil {
		metrics.IncDownload(core.PlayerGameLog, metrics.ResultError)
		return fmt.Errorf("marshal player %s season %s: %w", gameLogRes.PlayerID, gameLogRes.Season, err)
	}

	if err := a.invalidateGameLogGob(ctx, gameLogRes); err != nil {
		metrics.IncDownload(core.PlayerGameLog, metrics.ResultError)
		return fmt.Errorf("invalidate Redis cache: %w", err)
	}
	if err := resource.Write(ctx, a.Storage, gameLogRes, content); err != nil {
		metrics.IncDownload(core.PlayerGameLog, metrics.ResultError)
		return fmt.Errorf("save: %w", err)
	}
	if err := a.invalidateGameLogGob(ctx, gameLogRes); err != nil {
		metrics.IncDownload(core.PlayerGameLog, metrics.ResultError)
		err = fmt.Errorf("invalidate Redis cache after save: %w", err)
		if delErr := a.deleteSavedGameLog(ctx, gameLogRes); delErr != nil {
			return errors.Join(err, fmt.Errorf("delete saved log: %w", delErr))
		}
		return err
	}

	log.Info().
		Str("player_id", gameLogRes.PlayerID.String()).
		Str("season", gameLogRes.Season.String()).
		Str("game_type", gameLogRes.GameType.String()).
		Str("path", gameLogRes.Path()).
		Msg("Saved player game log")
	metrics.IncDownload(core.PlayerGameLog, metrics.ResultMiss)

	return nil
}

// deleteSavedGameLog removes a log saved by saveGameLog. It runs detached
// from ctx's cancellation, bounded by savedGameLogDeleteTimeout, because the
// failed invalidation it cleans up after is often ctx's own cancellation
// (activity timeout or Temporal cancel), which would otherwise stop the
// delete too and leave the new file taken as current with a stale gob entry.
func (a *Activities) deleteSavedGameLog(ctx context.Context, gameLogRes resource.PlayerGameLog) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), savedGameLogDeleteTimeout)
	defer cancel()
	return resource.Delete(ctx, a.Storage, gameLogRes)
}

// invalidateGameLogGob removes a game log's Redis (gob) entry; no gob cache
// is not an error.
func (a *Activities) invalidateGameLogGob(ctx context.Context, gameLogRes resource.PlayerGameLog) error {
	if err := a.GobCache.Delete(ctx, core.RedisKey(gameLogRes)); err != nil && !errors.Is(err, cache.ErrNilCache) {
		return err
	}
	return nil
}
