package nhl

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog/log"
	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/matching"
	"github.com/sperano/puckdb/internal/metrics"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/activity"
)

var redisSeasonsManifestKey = core.RedisKey(resource.SeasonsManifest{})

// seasonsUpserter defines the interface for upserting seasons.
type seasonsUpserter interface {
	UpsertSeason(ctx context.Context, arg sqlcdb.UpsertSeasonParams) error
}

// seasonTeamsUpserter defines the interface for upserting season teams.
type seasonTeamsUpserter interface {
	UpsertSeasonTeam(ctx context.Context, arg sqlcdb.UpsertSeasonTeamParams) error
}

// SeasonTeamAbbrevsLister lists a season's clubs. The activities that work
// team by team embed it in their own narrow interfaces.
type SeasonTeamAbbrevsLister interface {
	GetSeasonTeamAbbrevs(ctx context.Context, seasonID int32) ([]sqlcdb.GetSeasonTeamAbbrevsRow, error)
}

// SeasonRosterUpserter is the interface for season roster database operations.
type SeasonRosterUpserter interface {
	SeasonTeamAbbrevsLister
	EnsurePlayerExistsBatch(ctx context.Context, arg []sqlcdb.EnsurePlayerExistsBatchParams) *sqlcdb.EnsurePlayerExistsBatchBatchResults
	UpsertSeasonRosterBatch(ctx context.Context, arg []sqlcdb.UpsertSeasonRosterBatchParams) *sqlcdb.UpsertSeasonRosterBatchBatchResults
}

// ClubStatsUpserter is the interface for club stats database operations.
type ClubStatsUpserter interface {
	SeasonTeamAbbrevsLister
	EnsurePlayerExistsBatch(ctx context.Context, arg []sqlcdb.EnsurePlayerExistsBatchParams) *sqlcdb.EnsurePlayerExistsBatchBatchResults
	UpsertClubSkaterStatsBatch(ctx context.Context, arg []sqlcdb.UpsertClubSkaterStatsBatchParams) *sqlcdb.UpsertClubSkaterStatsBatchBatchResults
	UpsertClubGoalieStatsBatch(ctx context.Context, arg []sqlcdb.UpsertClubGoalieStatsBatchParams) *sqlcdb.UpsertClubGoalieStatsBatchBatchResults
}

// SeasonsQueries is every query the season activities run, the single
// dependency NewSeasonsActivities spreads over their narrow query fields.
type SeasonsQueries interface {
	seasonsUpserter
	seasonTeamsUpserter
	SeasonRosterUpserter
	UpcomingSeasonQueries
	ClubStatsUpserter
	EdgeStatsUpserter
}

var _ SeasonsQueries = (*sqlcdb.Queries)(nil)

// SeasonsActivities holds dependencies for season management activities:
// fetching season manifests, upserting seasons/teams, rosters, and club stats.
// Each query field is the narrow interface its activities use, so a test sets
// only the ones it exercises; the worker builds it with NewSeasonsActivities.
type SeasonsActivities struct {
	Storage             store.Storage
	GobCache            *cache.GobCache
	NHLClient           shared.NHLClient
	SeasonsUpserter     seasonsUpserter
	SeasonTeamsUpserter seasonTeamsUpserter
	RosterQueries       SeasonRosterUpserter
	UpcomingQueries     UpcomingSeasonQueries
	ClubStatsQueries    ClubStatsUpserter
	EdgeQueries         EdgeStatsUpserter
	RedisClient         *redis.Client // for progress tracking (nil-safe)
}

// NewSeasonsActivities returns a copy of deps with every query field set to
// queries, so the worker cannot leave one nil; query fields already set in
// deps are replaced.
func NewSeasonsActivities(queries SeasonsQueries, deps SeasonsActivities) *SeasonsActivities {
	deps.SeasonsUpserter = queries
	deps.SeasonTeamsUpserter = queries
	deps.RosterQueries = queries
	deps.UpcomingQueries = queries
	deps.ClubStatsQueries = queries
	deps.EdgeQueries = queries
	return &deps
}

// --- FetchSeasonsManifest ---

// FetchSeasonsManifestResult contains the result of fetching seasons data.
type FetchSeasonsManifestResult struct {
	Seasons []nhlapi.SeasonInfo
	Origin  core.DataOrigin
}

// FetchSeasonsManifest fetches season data and filters by input range.
// The cached file decides freshness: while it is younger than
// config.DefaultSeasonsManifestStaleTTL, the Redis gob copy (else the file)
// is served; once it is older, missing or cannot be stat'ed, the manifest is
// downloaded again, whatever Redis holds. Redis is never trusted alone: its
// TTL is renewed by every reader that repopulates it from the file
// (cache.GetSeasons included), so a Redis-first lookup could serve one
// download for days and freeze the in-progress season's StandingsEnd, the
// last day the season sync fetches and imports. A fresh file that does not
// parse (with no Redis copy) is downloaded again too, with no fallback. If the
// API fails but a parseable stale file exists, the stale file is served.
func (a *SeasonsActivities) FetchSeasonsManifest(ctx context.Context, input *model.SeasonsInput) (FetchSeasonsManifestResult, error) {
	cached, fresh := a.readCachedManifest(ctx)
	if fresh {
		response, origin, err := a.freshManifest(ctx, cached)
		if err == nil {
			return FetchSeasonsManifestResult{Origin: origin, Seasons: filterSeasons(response.Seasons, input, time.Now())}, nil
		}
		log.Warn().Err(err).Msg("Fresh seasons manifest does not parse, will refresh")
		cached = nil
	}
	return a.downloadSeasonsManifest(ctx, input, cached)
}

// readCachedManifest returns the cached manifest file's bytes (nil when
// absent or unreadable) and whether it is fresh enough to serve without a
// download.
func (a *SeasonsActivities) readCachedManifest(ctx context.Context) ([]byte, bool) {
	manifestRes := resource.SeasonsManifest{}
	if !resource.Exists(ctx, a.Storage, manifestRes) {
		return nil, false
	}
	data, err := resource.Read(ctx, a.Storage, manifestRes)
	if err != nil {
		log.Debug().Err(err).Msg("Seasons manifest read failed, will refresh")
		return nil, false
	}
	info, err := resource.Stat(ctx, a.Storage, manifestRes)
	if err != nil {
		log.Debug().Err(err).Msg("Seasons manifest stat failed, will refresh")
		return data, false
	}
	if time.Since(info.ModTime()) > config.DefaultSeasonsManifestStaleTTL {
		log.Debug().Time("mod_time", info.ModTime()).Msg("Seasons manifest is stale, will refresh")
		return data, false
	}
	return data, true
}

// freshManifest serves a fresh cached manifest: the Redis gob copy when
// present, else the parsed file, which then repopulates Redis.
func (a *SeasonsActivities) freshManifest(ctx context.Context, data []byte) (nhlapi.SeasonsResponse, core.DataOrigin, error) {
	if response, ok, _ := a.GobCache.Get[nhlapi.SeasonsResponse](ctx, redisSeasonsManifestKey); ok {
		log.Debug().Int("count", len(response.Seasons)).Msg("Seasons manifest loaded from Redis")
		metrics.IncDownload(core.SeasonsManifest, metrics.ResultRedisHit)
		return response, core.OriginRedis, nil
	}
	response, err := resource.SeasonsManifest{}.Parse(data)
	if err != nil {
		return nhlapi.SeasonsResponse{}, core.OriginFileSystem, err
	}
	metrics.IncDownload(core.SeasonsManifest, metrics.ResultFSHit)
	gobCacheSeasons(ctx, a.GobCache, response)
	return response, core.OriginFileSystem, nil
}

// downloadSeasonsManifest fetches the manifest from the NHL API and persists
// it to the file and Redis, falling back to staleData (the expired cached
// file, nil when none) when the API fails.
func (a *SeasonsActivities) downloadSeasonsManifest(ctx context.Context, input *model.SeasonsInput, staleData []byte) (FetchSeasonsManifestResult, error) {
	seasons, err := a.NHLClient.SeasonStandingManifest(ctx)
	if err != nil {
		if len(staleData) > 0 {
			staleResponse, unmarshalErr := resource.SeasonsManifest{}.Parse(staleData)
			if unmarshalErr == nil {
				log.Warn().Err(err).Int("count", len(staleResponse.Seasons)).Msg("API fetch failed, using stale seasons manifest")
				metrics.IncDownload(core.SeasonsManifest, metrics.ResultStaleFallback)
				gobCacheSeasons(ctx, a.GobCache, staleResponse)
				return FetchSeasonsManifestResult{
					Origin:  core.OriginFileSystem,
					Seasons: filterSeasons(staleResponse.Seasons, input, time.Now()),
				}, nil
			}
		}
		metrics.IncDownload(core.SeasonsManifest, metrics.ResultError)
		return FetchSeasonsManifestResult{}, err
	}

	// API success - persist to both caches. Filesystem persistence is
	// best-effort: if Format or Write fails we keep going since the caller
	// already has the data in memory. Skip the Write on a Format error
	// instead of persisting empty bytes that would corrupt the cache and
	// break the next Parse.
	manifestRes := resource.SeasonsManifest{}
	response := nhlapi.SeasonsResponse{Seasons: seasons}
	data, err := manifestRes.Format(response)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to format seasons manifest, skipping filesystem write")
	} else if writeErr := resource.Write(ctx, a.Storage, manifestRes, data); writeErr != nil {
		log.Warn().Err(writeErr).Msg("Failed to write seasons manifest to filesystem")
	}
	gobCacheSeasons(ctx, a.GobCache, response)
	log.Info().Int("count", len(seasons)).Msg("Seasons manifest downloaded from API")
	metrics.IncDownload(core.SeasonsManifest, metrics.ResultAPIFetch)
	return FetchSeasonsManifestResult{
		Origin:  core.OriginRemoteNHLAPI,
		Seasons: filterSeasons(seasons, input, time.Now()),
	}, nil
}

// filterSeasons filters nhlapi.SeasonInfo by input range and drops seasons
// that have not started yet (the NHL manifest publishes the upcoming season
// months before puck drop; there is nothing to fetch or import for it).
func filterSeasons(seasons []nhlapi.SeasonInfo, input *model.SeasonsInput, now time.Time) []nhlapi.SeasonInfo {
	var result []nhlapi.SeasonInfo
	for _, s := range seasons {
		if s.StandingsStart.Time.After(now) {
			continue
		}
		if input != nil {
			startYear := s.ID.StartYear()
			if input.StartSeason != nil && startYear < *input.StartSeason {
				continue
			}
			if input.EndSeason != nil && startYear > *input.EndSeason {
				continue
			}
		}
		result = append(result, s)
	}
	return result
}

// --- UpsertSeasons ---

// UpsertSeasonsResult contains results from upserting seasons to database.
type UpsertSeasonsResult struct {
	SeasonsUpserted int `json:"seasonsUpserted"`
}

// UpsertSeasons reads seasons from cache and upserts to database.
func (a *SeasonsActivities) UpsertSeasons(ctx context.Context) (UpsertSeasonsResult, error) {
	logger := activity.GetLogger(ctx)
	result := UpsertSeasonsResult{}

	seasons, origin, err := cache.GetSeasons(ctx, a.Storage, a.GobCache)
	if err != nil {
		return result, fmt.Errorf("read seasons from %s: %w", origin, err)
	}

	for _, s := range seasons {
		params := sqlcdb.UpsertSeasonParams{
			ID:             int32(s.ID.ID()),
			StandingsStart: pgtype.Date{Time: s.StandingsStart.Time, Valid: true},
			StandingsEnd:   pgtype.Date{Time: s.StandingsEnd.Time, Valid: true},
		}
		if err := a.SeasonsUpserter.UpsertSeason(ctx, params); err != nil {
			return result, fmt.Errorf("upsert season %d: %w", s.ID.ID(), err)
		}
		result.SeasonsUpserted++
	}

	logger.Info("Seasons upserted", "count", result.SeasonsUpserted)
	return result, nil
}

// --- InitializeSeasonTeamsActivity ---

// DownloadSeasonStandingsResult contains statistics from downloading standings for a season.
// Standings data provides team information for each season, used to populate season_teams.
type DownloadSeasonStandingsResult struct {
	Season    nhlapi.Season
	TeamCount int
	FromCache bool
}

// UpsertSeasonTeamsResult contains results from upserting season teams to database.
type UpsertSeasonTeamsResult struct {
	Season        nhlapi.Season `json:"seasonId"`
	TeamsUpserted int           `json:"teamsUpserted"`
}

// InitializeSeasonTeamsResult contains the combined result of downloading standings and upserting teams for a season.
type InitializeSeasonTeamsResult struct {
	Season         nhlapi.Season                 `json:"season"`
	DownloadResult DownloadSeasonStandingsResult `json:"downloadResult"`
	UpsertResult   UpsertSeasonTeamsResult       `json:"upsertResult"`
}

// InitializeSeasonTeamsActivity downloads standings and upserts teams for a single season.
// seasonID is the full season identifier (e.g., 20242025), not the start season.
func (a *SeasonsActivities) InitializeSeasonTeamsActivity(ctx context.Context, season nhlapi.Season) (InitializeSeasonTeamsResult, error) {
	result := InitializeSeasonTeamsResult{Season: season}

	downloadResult, err := a.downloadSeasonStandings(ctx, season)
	if err != nil {
		return result, fmt.Errorf("download season standings: %w", err)
	}
	result.DownloadResult = downloadResult

	upsertResult, err := a.upsertSeasonTeams(ctx, season)
	if err != nil {
		return result, fmt.Errorf("upsert season teams: %w", err)
	}
	result.UpsertResult = upsertResult

	return result, nil
}

// downloadSeasonStandings downloads league standings for a single season.
func (a *SeasonsActivities) downloadSeasonStandings(ctx context.Context, season nhlapi.Season) (DownloadSeasonStandingsResult, error) {
	standings, origin, err := shared.FetchOrCache(ctx, a.Storage, a.GobCache, resource.SeasonStandings{Season: season},
		func(ctx context.Context) ([]nhlapi.Standing, error) {
			return a.NHLClient.LeagueStandingsForSeason(ctx, season)
		},
	)
	if err != nil {
		return DownloadSeasonStandingsResult{Season: season}, err
	}

	fromCache := origin != core.OriginRemoteNHLAPI
	if fromCache {
		log.Debug().Int("season", season.ID()).Int("teams", len(standings)).Str("origin", origin.String()).Msg("Season standings loaded from cache")
	} else {
		log.Info().Int("season", season.ID()).Int("teams", len(standings)).Msg("Season standings downloaded from API")
	}
	return DownloadSeasonStandingsResult{Season: season, TeamCount: len(standings), FromCache: fromCache}, nil
}

// upsertSeasonTeams reads standings from cache and upserts teams to database.
func (a *SeasonsActivities) upsertSeasonTeams(ctx context.Context, season nhlapi.Season) (UpsertSeasonTeamsResult, error) {
	result := UpsertSeasonTeamsResult{Season: season}

	standingsRes := resource.SeasonStandings{Season: season}
	standings, _, err := a.GobCache.ReadParsedCached(ctx, a.Storage, standingsRes)
	if err != nil {
		return result, fmt.Errorf("read season standings from cache: %w", err)
	}

	for _, s := range standings {
		teamID, err := matching.LookupTeamIDForSeason(s.TeamAbbrev.String(), season.ID())
		if err != nil {
			return result, fmt.Errorf("season %d team %s: %w", season.ID(), s.TeamAbbrev.String(), err)
		}
		params := sqlcdb.UpsertSeasonTeamParams{
			Season:           int32(season.ID()),
			TeamID:           teamID,
			FranchiseID:      pgtype.Int8{Valid: false},
			FullName:         s.TeamName.String(),
			Abbrev:           s.TeamAbbrev.String(),
			LogoUrl:          pgtype.Text{String: s.TeamLogo, Valid: s.TeamLogo != ""},
			DivisionName:     pgtype.Text{String: s.DivisionName, Valid: true},
			DivisionAbbrev:   pgtype.Text{String: s.DivisionAbbrev, Valid: true},
			ConferenceName:   pgconv.PtrToText(s.ConferenceName),
			ConferenceAbbrev: pgconv.PtrToText(s.ConferenceAbbrev),
		}

		if err := a.SeasonTeamsUpserter.UpsertSeasonTeam(ctx, params); err != nil {
			return result, fmt.Errorf("upsert season team %s for season %d: %w", s.TeamAbbrev.String(), season.ID(), err)
		}
		result.TeamsUpserted++
	}

	return result, nil
}

// gobCacheSeasons stores the seasons manifest in Redis using gob encoding.
func gobCacheSeasons(ctx context.Context, gobCache *cache.GobCache, response nhlapi.SeasonsResponse) {
	if err := gobCache.Set(ctx, redisSeasonsManifestKey, response); err != nil && !errors.Is(err, cache.ErrNilCache) {
		log.Warn().Err(err).Msg("Failed to cache seasons manifest in Redis")
	}
}
