package config

import (
	"errors"
	"fmt"
	"time"
)

// Application defaults
const (
	DefaultTemporalNamespace = "puckdb"
	DefaultUser              = "eric"
	DefaultLogLevel          = LogLevelInfo
	DefaultImportLogLevel    = LogLevelInfo
	DefaultYahooSeasonsFile  = "yahoo-seasons.yaml"
)

// Curiosity streak refresh defaults (`curiosity refresh-streaks`).
const (
	// DefaultCuriosityFromSeason is the first NHL season (1917-18).
	DefaultCuriosityFromSeason = 1917
	// DefaultCuriosityToSeason (0) is the current season.
	DefaultCuriosityToSeason = 0
)

// Win-probability evaluation defaults (`winprob eval`).
const (
	DefaultWinProbFirstTrainingSeason = 0
	DefaultWinProbFirstHoldoutSeason  = 0
	DefaultWinProbLastHoldoutSeason   = 0
	DefaultWinProbGameType            = "regular_season"
	DefaultWinProbRidge               = 0.001
	DefaultWinProbOutput              = ""
)

// Log file defaults
const (
	DefaultLogFile       = ""        // empty = stdout/stderr
	DefaultImportLogFile = "default" // special value = use platform default path
	DefaultLogMaxSize    = 10        // MB before rotation
	DefaultLogMaxBackups = 3         // old files to keep
	DefaultLogMaxAge     = 30        // days to keep old files
	DefaultLogCompress   = false     // don't gzip old files
)

// Server port defaults
const (
	DefaultAPIHost     = "localhost"
	DefaultAPIPort     = 8787
	DefaultWorkerPort  = 8788
	DefaultMetricsPort = 8789
	DefaultMCPPort     = 8790
)

// MCP server defaults
const (
	// DefaultMCPToolsets serves only the public NHL tools; the Yahoo league
	// and news tools are opt-in with --mcp-toolsets (e.g. nhl,yahoo,news).
	DefaultMCPToolsets = "nhl"
	// DefaultMCPYahooLeagues is empty: the yahoo toolset serves every league.
	DefaultMCPYahooLeagues = ""
	// DefaultMCPAPIKeysFile is empty: with --mcp-allow-unauthenticated also
	// unset, the HTTP endpoint then refuses every request.
	DefaultMCPAPIKeysFile = ""
	// DefaultMCPAllowUnauthenticated keeps the HTTP endpoint closed until an
	// operator explicitly opts out of authentication.
	DefaultMCPAllowUnauthenticated = false
)

// Temporal defaults
const (
	DefaultTemporalHostPort             = "localhost:7233"
	DefaultTemporalRetryInitialInterval = 30
	DefaultTemporalRetryMaxInterval     = 300
	DefaultTemporalRetryMaxAttempts     = 20
)

// Worker concurrency defaults
const (
	DefaultWorkerQueue                = "tasks"
	DefaultWorkerMaxWorkflowPollers   = 2
	DefaultWorkerMaxActivityPollers   = 2
	DefaultWorkerMaxWorkflowExecution = 50
	DefaultWorkerMaxActivityExecution = 50
)

// Download concurrency defaults
const (
	DefaultMaxSeasonConcurrency    = 10
	DefaultDayConcurrency          = 20
	DefaultGameDownloadConcurrency = 8
	// DefaultYahooTeamDownloadConcurrency only matters when the Yahoo rate
	// limit exceeds what one sequential download loop can use (about one
	// request per HTTP round trip); at the default DefaultYahooRateLimit,
	// shared by the whole deployment, one loop can already use every token.
	DefaultYahooTeamDownloadConcurrency = 4
)

// Yahoo player download defaults
const (
	DefaultYahooPlayerPoolMaxAge         = 12 // hours
	DefaultYahooPlayerPoolMaxAgeInSeason = 24 // hours
	DefaultYahooGamePlayerListMaxAge     = 24 // hours
	DefaultYahooPoolLeagueConcurrency    = 3
	// DefaultYahooGamePlayerListConcurrency is how many seasons' game player
	// lists download at once. Each season walks its pages one at a time, so
	// no page is fetched past a list's end; the seasons' pages spread over
	// the worker replicas, all paced by the Yahoo rate limiter.
	DefaultYahooGamePlayerListConcurrency = 4
)

// Yahoo request rate limit defaults. With the default deployment scope the
// limit is shared by every process of the deployment through a Redis token
// bucket (shared.DeploymentRateLimiter): the worker replicas together send at
// most DefaultYahooRateLimit requests per second, and the live draft polls
// (api, sync draft) as much again in a bucket of their own
// (shared.YahooDraftRateLimitKey), so they never queue behind a season sync.
// Yahoo throttled (HTTP 999) a 16-replica worker sending up to 4 req/s
// (2026-11-25), and an uncached season refetch achieved about 1.5 req/s
// through the retries, so 2 req/s is a conservative deployment-wide rate.
// A burst of 2 lets a live draft poll (status, then results) run back to back.
const (
	DefaultYahooRateLimit      = 2.0 // requests per second, deployment-wide by default
	DefaultYahooRateBurst      = 2
	DefaultYahooRateLimitScope = YahooRateLimitScopeDeployment
	// DefaultYahooRateMaxWait (seconds) bounds a request's queueing for its
	// slot. At 2 req/s it admits about 240 queued requests, so a FetchDay
	// fails fast and retries later instead of outliving its start-to-close
	// timeout while thousands of downloads of other activities queue ahead.
	DefaultYahooRateMaxWait = 120
)

// Values of --yahoo-rate-limit-scope.
const (
	// YahooRateLimitScopeDeployment shares one token bucket in Redis among
	// every process of the deployment.
	YahooRateLimitScopeDeployment = "deployment"
	// YahooRateLimitScopeProcess gives each process its own token bucket, so
	// the deployment's rate is the limit times its number of processes.
	YahooRateLimitScopeProcess = "process"
)

// NHL player landing download defaults
const (
	DefaultPlayerLandingConcurrency    = 20   // Concurrent activities
	DefaultMaxPlayerLandingConcurrency = 20   // Cap on concurrent activities
	DefaultPlayerLandingBatchSize      = 50   // Players per activity
	DefaultPlayerLandingPlayersPerExec = 2000 // Players before ContinueAsNew
	DefaultPlayerLandingMaxAge         = 24   // hours
	// MaxPlayerLandingMaxAge bounds --player-landing-max-age (hours, one
	// year), so the hours never overflow a time.Duration.
	MaxPlayerLandingMaxAge = 24 * 365
)

// Asset download defaults
const (
	// DefaultAssetClassConcurrency is the number of FetchAssetBatch activities
	// that run concurrently within one asset class child workflow.
	DefaultAssetClassConcurrency = 16

	// DefaultMaxAssetClassConcurrency is the number of asset class child
	// workflows the parent FetchAssetsWorkflow runs concurrently (Phase 4).
	DefaultMaxAssetClassConcurrency = 3

	// DefaultAssetBatchSize is the number of assets processed per FetchAssetBatch
	// activity. Kept in sync with worker/asset.DefaultAssetBatchSize; defined here
	// to avoid importing worker/asset from the config package.
	DefaultAssetBatchSize = 100
)

// Process players workflow defaults
const (
	DefaultProcessPlayersConcurrency = 10 // Concurrent batch activities
	DefaultProcessPlayersBatchSize   = 50 // Players per batch activity
)

// Player game logs download defaults
const (
	DefaultPlayerLogsBatchSize        = 10 // Players per batch (smaller = more frequent progress)
	DefaultPlayerLogsBatchConcurrency = 10 // Concurrent batches
	DefaultPlayerGameLogMaxAge        = 24 // hours
	// MaxPlayerGameLogMaxAge bounds --player-game-log-max-age (hours, one
	// year), so the hours never overflow a time.Duration.
	MaxPlayerGameLogMaxAge = 24 * 365
)

// Cache defaults
const (
	DefaultGobCacheTTL            = 60
	DefaultGobCacheConfig         = "" // empty = no per-type config, use flat TTL
	DefaultBoxscorePlayerCacheTTL = 60
)

// DefaultSeasonsManifestStaleTTL is the age after which the cached NHL
// seasons manifest file is downloaded again. The manifest carries the
// in-progress season's standingsEnd, the last day the season fetch and
// import cover, and it moves every day: a daily sync must never find the
// previous run's download still fresh, which a 24 h TTL allowed whenever the
// previous download came a few minutes later in its run (the fetch then
// stopped one day behind the import). An hour is far below the gap between
// two scheduled syncs and still lets one sync's workflows share a download,
// so its fetch and import cover the same days.
const DefaultSeasonsManifestStaleTTL = time.Hour

// Redis defaults
const (
	DefaultRedisURL = "localhost:6379"
	DefaultRedisDB  = 0
	// A new pod can be refused by Valkey's NetworkPolicy for a few seconds
	// until its IP reaches the allow list, so short-lived commands retry
	// their first connection (see cache.WaitReady).
	DefaultRedisReadyRetries    = 3
	DefaultRedisReadyRetryDelay = 5 * time.Second
)

// PostgreSQL defaults
const (
	DefaultPostgresHost         = "localhost"
	DefaultPostgresUser         = "puckdb"
	DefaultPostgresDatabase     = "puckdb"
	DefaultPostgresPort         = 5432
	DefaultPostgresSSLMode      = "disable"
	DefaultPostgresTimeZone     = "America/Los_Angeles"
	DefaultPostgresMaxIdleConns = 2
	DefaultPostgresMaxOpenConns = 5
)

// Schema wait defaults (api and mcp-server startup, database.WaitForSchema).
const (
	// DefaultSchemaWaitSeconds bounds the startup wait for the worker's
	// migration. It stays below the api's liveness budget (Kubernetes'
	// default probe: three failures 10 s apart), which kills a pod that
	// serves no /ping for about 30 s anyway.
	DefaultSchemaWaitSeconds = 25
	// MaxSchemaWaitSeconds bounds --schema-wait-seconds (one hour).
	MaxSchemaWaitSeconds = 3600
	// DefaultSchemaWaitInterval is the pause between two reads of the
	// recorded migration version.
	DefaultSchemaWaitInterval = time.Second
)

// Metrics collection defaults
const (
	DefaultCacheIntervalSeconds = 300
	DefaultRedisIntervalSeconds = 60
	DefaultDBIntervalSeconds    = 300
)

// CLI client defaults
var DefaultAPIServerAddr = fmt.Sprintf("http://%s:%d", DefaultAPIHost, DefaultAPIPort)

// Workflow polling defaults
const (
	DefaultWorkflowStartupDelay = 500 * time.Millisecond
	DefaultWorkflowPollInterval = 2 * time.Second
	MaxWorkflowPollBackoff      = 30 * time.Second
	MaxConsecutiveQueryFailures = 10
	// MaxAlreadyRunningWaits bounds how many runs of a step's workflow,
	// started by someone else, sync waits for before starting its own.
	MaxAlreadyRunningWaits = 3
)

// UI defaults
const (
	DefaultSpinnerInterval  = 125 * time.Millisecond
	DefaultProgressBarWidth = 80 // Fallback inner width when terminal size is unavailable
	MinProgressBarWidth     = 24 // Minimum inner width (3 gradient segments)
	ProgressLabelAreaWidth  = 17 // Fixed width for label + x/y area (x/y right-aligned within)
	ProgressLineOverhead    = 27 // Non-bar chars per line: spinner/indent(2) + labelArea(17) + brackets(2) + spaces(2) + pct(4)
)

// Database operations defaults
const (
	DefaultDBInitLockTTL      = 60 * time.Second
	DefaultDBProvisionLockTTL = 60 * time.Second
)

// HTTP/GraphQL server defaults
const (
	DefaultHTTPClientTimeout     = 60 * time.Second
	DefaultCancelTimeout         = 10 * time.Second
	DefaultGraphQLQueryCacheSize = 1000
	DefaultGraphQLAPQCacheSize   = 100
)

// Yahoo access check defaults
const (
	DefaultYahooCheckSeason = 0 // latest season in the Yahoo seasons config
	// DefaultYahooCheckTimeout bounds the whole check (token load and
	// refresh, then every call), so a hang still ends in an emailed ERROR.
	DefaultYahooCheckTimeout = 5 * time.Minute
)

// Notification email defaults
const (
	DefaultSMTPPort = 587
	// DefaultSMTPTimeout bounds one whole SMTP conversation (dial to QUIT).
	DefaultSMTPTimeout = 30 * time.Second
)

// GraphQL resolver timeout defaults
const (
	DefaultQueryTimeout         = 30 * time.Second
	DefaultChildWorkflowTimeout = 5 * time.Second
	DefaultWorkflowTaskTimeout  = 60 * time.Second
)

// Progress persistence defaults
const (
	// DefaultDayLoopProgressSaveEvery keeps every day visible to Temporal
	// queries while publishing the Redis report every tenth completion.
	// Changing it changes workflow command order: deploy it with no NHL
	// season workflow running.
	DefaultDayLoopProgressSaveEvery = 10
	// DefaultProgressLocalActivityTimeout bounds each local activity that
	// reads, writes or deletes a workflow's ProgressReport in Redis
	// (shared.WithProgressLocalActivityOptions). Every bar increment runs
	// one, so an unreachable Redis costs a workflow task at most this long
	// per progress update.
	DefaultProgressLocalActivityTimeout = 5 * time.Second
)

// Database connection defaults
const (
	DefaultDBConnMaxLifetime  = 5 * time.Minute
	DefaultSlowQueryThreshold = 2 * time.Second
)

// Worker processing defaults
const (
	EnrichmentLogInterval = 10
)

// Temporal workflow defaults
const (
	DefaultWorkflowExecutionTimeout    = 180 // minutes
	DefaultActivityStartToCloseTimeout = 10  // minutes
	DefaultFetchDayActivityTimeout     = 60  // minutes; Yahoo download activities, see shared.YahooDownloadActivityOptions
	DefaultActivityHeartbeatTimeout    = 60  // seconds
	DefaultBackoffCoefficient          = 2.0
	DefaultSeasonConcurrency           = 5
)

// Time constants
const (
	DateFormat = time.DateOnly
)

// File system constants
const (
	DirPermOwnerRWX = 0700 // Owner read/write/execute only
)

// Maurice AI chat defaults
const (
	DefaultOllamaBaseURL        = "http://localhost:11434/v1"
	DefaultMauriceModel         = "claude-sonnet-5-5"
	DefaultMauriceConfig        = ""    // empty = ~/.puckdb/maurice.yaml
	DefaultMauriceMaxTokens     = 16384 // = maurice.DefaultMaxTokens (see there why)
	DefaultMauriceMaxHistory    = 50
	DefaultMauriceMaxToolRounds = 25
	// DefaultMauriceEffort is medium, the starting point Anthropic gives for
	// multistep tool use on Claude Sonnet 5.5 (whose own default is high):
	// less of max_tokens goes to thinking after a long tool chain.
	DefaultMauriceEffort = "medium"
	// DefaultMauriceFinalAnswerEffort is low: a final-answer retry writes the answer
	// from the tool results already gathered, it needs no further reasoning.
	DefaultMauriceFinalAnswerEffort = "low"
	// DefaultMauriceYahooLeagues is empty: Maurice names teams of every league.
	DefaultMauriceYahooLeagues = ""
	// DefaultMauriceTimeZone is the instance's default time zone of a member
	// with none stored: most members are in New York.
	DefaultMauriceTimeZone = "America/New_York"
)

// Admin authorization defaults
const (
	// DefaultAdminGroup is the Authentik group whose members are granted
	// access to the @admin-guarded GraphQL fields: the admin mutations and,
	// with reporting enabled, the Maurice reporting queries.
	DefaultAdminGroup = "puckdb-admins"
	// DefaultAllUsers makes `user reset-team-offer` reset only the named
	// user.
	DefaultAllUsers = false
	// DefaultMauriceReportingEnabled leaves the Maurice reporting fields
	// off.
	DefaultMauriceReportingEnabled = false
	// DefaultMauriceMembersAdminEnabled leaves the Maurice members admin
	// fields off.
	DefaultMauriceMembersAdminEnabled = false
	// DefaultInviteURLs names no instance: sendMauriceInvites is refused.
	DefaultInviteURLs = ""
	// DefaultMauriceAccessRecipes gates no instance: no access is
	// reported and no invitation waits.
	DefaultMauriceAccessRecipes = ""
	// DefaultAccessEmailsFile makes `user record-access` read stdin.
	DefaultAccessEmailsFile = ""
	// DefaultMemberActive makes `user set-active` make the member active.
	DefaultMemberActive = true
)

// Login provider defaults
const (
	// DefaultAuthProvider is the API's login provider: the Authentik
	// forward-auth headers (appuser.ProviderAuthentik).
	DefaultAuthProvider = "authentik"
	// DefaultMauriceMembers is empty: no members file; the api reads the
	// instance's members from the database.
	DefaultMauriceMembers = ""
	// DefaultInviteURL is empty: `user send-invites` requires the address.
	DefaultInviteURL = ""
	// DefaultInviteDryRun sends the invitations.
	DefaultInviteDryRun = false
	// DefaultInviteResend resends no invitation.
	DefaultInviteResend = ""
	// DefaultInviteLanguage sends the bilingual invitation, French then
	// English (memberinvite.ChoiceBoth).
	DefaultInviteLanguage = "both"
)

// Draft helper report defaults
const (
	DefaultDraftSeason       = 0 // none named: each command says what it requires or falls back to
	DefaultDraftLeagues      = ""
	DefaultDraftOutput       = ""
	DefaultDraftStaleAfter   = 24 // hours
	DefaultDraftLegacyLeague = ""
	// The watch cadence is deliberately configurable: Yahoo live-draft
	// latency and throttling must be measured before tightening it.
	DefaultDraftPollIntervalSeconds = 30
	DefaultDraftMaxBackoffSeconds   = 300
	DefaultDraftFinalTimeoutSeconds = 20
	DefaultDraftRound               = 0
	DefaultDraftPick                = 0
	DefaultDraftTeamKey             = ""
	DefaultDraftPlayerKey           = ""
	DefaultDraftCost                = 0
	DefaultDraftResolution          = ""
)

// Draft ranking defaults
const (
	DefaultDraftLeague    = ""
	DefaultDraftPositions = ""
	DefaultDraftPlayers   = ""
	DefaultDraftFormat    = "table"
	DefaultDraftScenario  = "" // the base news scenario when available, else the baseline
	DefaultDraftSearch    = ""
	DefaultDraftSort      = "overall_rank"
	DefaultDraftDirection = "" // each sort field's natural direction
	DefaultDraftOffset    = 0
	DefaultDraftLimit     = 0  // every matching player
	DefaultDraftSnapshot  = "" // the league's latest snapshot
	// DefaultDraftKeepSnapshots is how many ranking snapshots the worker
	// keeps per league.
	DefaultDraftKeepSnapshots = 10
	// Refresh settings of the refresh-draft-rankings sync step.
	DefaultDraftBenchPolicy        = "included"
	DefaultDraftWorkloadCaps       = false
	DefaultDraftUncertaintyPenalty = "" // no penalty
)

// DefaultCurrentSeason leaves the season selection to --season,
// --from-season and --to-season.
const DefaultCurrentSeason = false

// DefaultPlainProgressInterval is the shortest time between two progress
// lines sync writes when its output is not a terminal (a CronJob's log):
// the animated display would redraw every DefaultSpinnerInterval.
const DefaultPlainProgressInterval = time.Minute

// DefaultReimportDays leaves NHL days whose cached files and importer
// version are unchanged since their last import alone.
const DefaultReimportDays = false

// Player news defaults (draft helper)
const (
	DefaultNewsSourcesFile = "" // built-in source set
	// DefaultNewsProcessBatchSize is how many article versions one
	// processing activity handles.
	DefaultNewsProcessBatchSize = 200
	// DefaultNewsIncidentWindowHours: reports of the same category for a
	// player within this many hours of an incident's span join it (14 days,
	// so weekly injury updates stay one incident).
	DefaultNewsIncidentWindowHours = 14 * 24
	// DefaultNewsRetentionDays keeps articles and incidents this long after
	// they were last seen or reported (an offseason injury must still be
	// visible at draft time).
	DefaultNewsRetentionDays = 400
	// DefaultNewsKeepVersions is the number of versions kept per article
	// (versions backing an incident are always kept).
	DefaultNewsKeepVersions      = 20
	DefaultNewsFetchMaxAttempts  = 4
	DefaultNewsFetchRetryInitial = 30  // seconds
	DefaultNewsFetchRetryMax     = 900 // seconds
	// DefaultNewsScheduleMinutes of 0 leaves the periodic refresh off.
	DefaultNewsScheduleMinutes = 0
	DefaultNewsForce           = false
	DefaultNewsOnly            = ""
	DefaultNewsSeason          = 0 // the current season
	DefaultNewsSinceDays       = 14
	DefaultNewsLimit           = 50
	DefaultNewsPlayerNHLID     = 0
	DefaultNewsPlayerYahooID   = 0
	DefaultNewsOutput          = ""
)

// Player news event extraction defaults (draft helper). Extraction calls a
// paid or local LLM, so it is off until enabled.
const (
	DefaultNewsExtractEnabled  = false
	DefaultNewsExtractProvider = "anthropic"
	DefaultNewsExtractModel    = "claude-haiku-4-5-20251001"
	// DefaultNewsExtractReasoningEffort of "" sends no reasoning effort, so
	// the provider's default applies.
	DefaultNewsExtractReasoningEffort = ""
	// DefaultNewsExtractMaxOutputTokens bounds one reply (a few events).
	DefaultNewsExtractMaxOutputTokens = 2048
	// DefaultNewsExtractMaxInputChars bounds the article text sent per
	// call; the longest NHL.com stories seen are about 26,000 characters.
	DefaultNewsExtractMaxInputChars = 24_000
	// DefaultNewsExtractBatchSize is how many versions one activity handles.
	DefaultNewsExtractBatchSize = 10
	// DefaultNewsExtractConcurrency is how many model calls one activity
	// makes at once.
	DefaultNewsExtractConcurrency = 2
	// DefaultNewsExtractMaxCalls and DefaultNewsExtractMaxTokens cap one
	// refresh's model calls and tokens (prompt plus completion); versions
	// left over wait for the next refresh.
	DefaultNewsExtractMaxCalls  = 100
	DefaultNewsExtractMaxTokens = 500_000
	// DefaultNewsExtractMaxAttempts is how often a failing call is tried
	// per version and extractor before it is left for review.
	DefaultNewsExtractMaxAttempts = 3
	// DefaultNewsExtractRetryMinutes is the wait before a failed call is
	// tried again.
	DefaultNewsExtractRetryMinutes = 30
	// DefaultNewsExtractTimeoutSeconds bounds one model call.
	DefaultNewsExtractTimeoutSeconds = 120
	// DefaultNewsExtractLookbackDays: only versions behind incidents
	// reported this recently are extracted (a model change re-extracts no
	// older news).
	DefaultNewsExtractLookbackDays = 180
	// DefaultNewsEvalCorpus of "" is the built-in labeled corpus.
	DefaultNewsEvalCorpus = ""
)

// Forecast evaluation defaults (`forecast eval`): no season (required),
// cutoffs from the season's first day plus DefaultForecastFirstCutoffDays
// to the last day a full window fits, one weekly forecast a week, and the
// forecast package's own defaults for draws, seed and game shapes.
const (
	DefaultForecastSeason          = 0
	DefaultForecastFirstCutoff     = ""
	DefaultForecastFirstCutoffDays = 28
	DefaultForecastLastCutoff      = ""
	DefaultForecastStepDays        = 7
	DefaultForecastWindowDays      = 7
	DefaultForecastDraws           = 1000
	DefaultForecastSeed            = 1
	DefaultForecastActiveDays      = 14
	DefaultForecastTeamGameShape   = 60.0
	DefaultForecastPlayerGameShape = 25.0
	DefaultForecastOutput          = ""
)

// Expected-goals evaluation defaults (`xg eval`). Seasons are start years;
// the first training and holdout seasons are required.
const (
	DefaultXGFirstTrainingSeason = 0
	DefaultXGFirstHoldoutSeason  = 0
	DefaultXGLastHoldoutSeason   = 0
	DefaultXGGameType            = "regular_season"
	DefaultXGBootstrapSamples    = 500
	DefaultXGSeed                = 1
	DefaultXGRidge               = 0.0001
	DefaultXGCalibrationBins     = 10
	DefaultXGSparseThreshold     = 30
	DefaultXGOutput              = ""
)

// Matchup odds defaults (`forecast matchup`): no league or team (required),
// the current season and clock, the imported matchup covering today, 2000
// draws, seed 1, standard output.
const (
	DefaultOddsSeason    = 0
	DefaultOddsLeague    = 0
	DefaultOddsTeam      = 0
	DefaultOddsNow       = ""
	DefaultOddsOpponent  = 0
	DefaultOddsWeekStart = ""
	DefaultOddsWeekEnd   = ""
	DefaultOddsDraws     = 2000
	DefaultOddsSeed      = 1
	DefaultOddsOutput    = ""
)

// Roto odds defaults (`forecast roto`, `forecast roto-backtest`): no league
// (required), the current season and clock, the league's games limit, 1000
// draws, seed 1, standard output, no cutoff (required by the backtest).
const (
	DefaultRotoSeason   = 0
	DefaultRotoLeague   = 0
	DefaultRotoMaxGames = -1
	DefaultRotoDraws    = 1000
	DefaultRotoSeed     = 1
	DefaultRotoOutput   = ""
	DefaultRotoNow      = ""
	DefaultRotoCutoffs  = ""
)

// Build version constants
const (
	BuildNumberNotAvailable = "n/a"
)

// Yahoo OAuth2 scopes
var YahooOAuthScopes = []string{"openid", "fspt-r"}

var ErrNotImplementedYet = errors.New("not implemented yet")
