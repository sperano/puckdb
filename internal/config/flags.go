// Package config defines PuckDB's CLI flags (as named FlagGroups with
// Init/Bind functions, bound into viper) and their defaults, parses
// seasons.yaml, and holds the small context and constant helpers cmd and
// the library packages share. Library packages take their settings as
// values built from these flags (see e.g. database.Config, cache.Options);
// they do not read viper directly (TestLibraryPackagesDoNotReadViper).
package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/rs/zerolog/log"
	flag "github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/subosito/gotenv"
)

// FlagDef defines a single CLI flag.
type FlagDef struct {
	Name      string
	Short     string // optional single-char shorthand
	Default   any    // string, int, float64, or bool
	Usage     string
	Sensitive bool // if true, value is redacted in logs
}

// FlagGroup is a collection of related flags.
type FlagGroup struct {
	Flags []FlagDef
	// Deprecated maps a flag of the group to the message printed when it is
	// used; the flag keeps working but is hidden from the help. Every key
	// must name a flag in Flags and every message must be non-empty: Init
	// panics otherwise, so a mistyped alias fails at startup instead of
	// silently staying undeprecated.
	Deprecated map[string]string
}

// Init registers all flags in the group with the given FlagSet. It panics
// when Deprecated breaks its invariant.
func (g *FlagGroup) Init(flags *flag.FlagSet) {
	g.checkDeprecated()
	for _, f := range g.Flags {
		switch v := f.Default.(type) {
		case string:
			if f.Short != "" {
				flags.StringP(f.Name, f.Short, v, f.Usage)
			} else {
				flags.String(f.Name, v, f.Usage)
			}
		case int:
			if f.Short != "" {
				flags.IntP(f.Name, f.Short, v, f.Usage)
			} else {
				flags.Int(f.Name, v, f.Usage)
			}
		case float64:
			if f.Short != "" {
				flags.Float64P(f.Name, f.Short, v, f.Usage)
			} else {
				flags.Float64(f.Name, v, f.Usage)
			}
		case bool:
			if f.Short != "" {
				flags.BoolP(f.Name, f.Short, v, f.Usage)
			} else {
				flags.Bool(f.Name, v, f.Usage)
			}
		}
		if message, ok := g.Deprecated[f.Name]; ok {
			if err := flags.MarkDeprecated(f.Name, message); err != nil {
				panic(fmt.Sprintf("deprecate flag %s: %v", f.Name, err))
			}
		}
	}
}

// checkDeprecated panics when a Deprecated key names no flag of the group.
// pflag's MarkDeprecated rejects an empty message itself.
func (g *FlagGroup) checkDeprecated() {
	for name := range g.Deprecated {
		if !slices.ContainsFunc(g.Flags, func(f FlagDef) bool { return f.Name == name }) {
			panic(fmt.Sprintf("deprecate flag %s: not a flag of the group", name))
		}
	}
}

// Bind binds all flags in the group to viper.
func (g *FlagGroup) Bind(flags *flag.FlagSet) error {
	for _, f := range g.Flags {
		if err := viper.BindPFlag(f.Name, flags.Lookup(f.Name)); err != nil {
			return err
		}
	}
	return nil
}

// sensitiveFlags returns a set of flag names that should be redacted.
func (g *FlagGroup) sensitiveFlags() map[string]bool {
	result := make(map[string]bool)
	for _, f := range g.Flags {
		if f.Sensitive {
			result[f.Name] = true
		}
	}
	return result
}

// BindFlags binds multiple flag groups to viper, returning first error.
func BindFlags(flags *flag.FlagSet, groups ...*FlagGroup) error {
	for _, g := range groups {
		if err := g.Bind(flags); err != nil {
			return err
		}
	}
	return nil
}

// InitFlags registers multiple flag groups with the FlagSet.
func InitFlags(flags *flag.FlagSet, groups ...*FlagGroup) {
	for _, g := range groups {
		g.Init(flags)
	}
}

// Flag name constants - used by viper.Get* calls throughout the codebase

// Server flags
const (
	FlagAPIPort          = "api-port"
	FlagAPITLSEnabled    = "api-tls-enabled"
	FlagAPIServerAddr    = "api-server-addr"
	FlagWorkerPort       = "worker-port"
	FlagWorkerTLSEnabled = "worker-tls-enabled"
	FlagMetricsPort      = "metrics-port"
	FlagTLSCertificate   = "tls-certificate"
	FlagTLSKey           = "tls-key"
)

// Data and logging flags
const (
	FlagDataPath = "data-path"
	FlagLogLevel = "log-level"
	FlagLogFile  = "log-file"
)

// PostgreSQL flags
const (
	FlagPostgresHost         = "postgres-host"
	FlagPostgresUser         = "postgres-user"
	FlagPostgresPassword     = "postgres-password"
	FlagPostgresDatabase     = "postgres-database"
	FlagPostgresPort         = "postgres-port"
	FlagPostgresSSLMode      = "postgres-ssl-mode"
	FlagPostgresTimeZone     = "postgres-time-zone"
	FlagPostgresMaxOpenConns = "postgres-max-open-conns"
	FlagSchemaWaitSeconds    = "schema-wait-seconds"
	FlagPostgresMaxIdleConns = "postgres-max-idle-conns"
)

// Redis flags
const (
	FlagRedisURL      = "redis-url"
	FlagRedisPassword = "redis-password"
	FlagRedisDB       = "redis-db"
)

// Temporal flags
const (
	FlagTemporalHostPort             = "temporal-hostport"
	FlagTemporalNamespace            = "temporal-namespace"
	FlagTemporalRetryInitialInterval = "temporal-retry-initial-interval"
	FlagTemporalRetryMaxInterval     = "temporal-retry-max-interval"
	FlagTemporalRetryMaxAttempts     = "temporal-retry-max-attempts"
	FlagWorkflowExecutionTimeout     = "workflow-execution-timeout"
	FlagActivityStartToCloseTimeout  = "activity-start-to-close-timeout"
	FlagFetchDayActivityTimeout      = "fetch-day-activity-timeout"
	FlagActivityHeartbeatTimeout     = "activity-heartbeat-timeout"
)

// Worker concurrency flags
const (
	FlagWorkerQueue                = "worker-queue"
	FlagWorkerMaxWorkflowPollers   = "worker-max-workflow-pollers"
	FlagWorkerMaxActivityPollers   = "worker-max-activity-pollers"
	FlagWorkerMaxWorkflowExecution = "worker-max-workflow-execution"
	FlagWorkerMaxActivityExecution = "worker-max-activity-execution"
)

// Yahoo OAuth2 flags
const (
	FlagYahooOAuth2ClientID     = "yahoo-oauth2-client-id"
	FlagYahooOAuth2ClientSecret = "yahoo-oauth2-client-secret"
	FlagYahooSeasons            = "yahoo-seasons"
	FlagPublicURL               = "public-url"
)

// Yahoo access check flags
const (
	// FlagYahooCheckSeason is the season (start year) whose Yahoo API access
	// `yahoo check-access` probes first, alongside the season before it; 0
	// picks the latest season in the Yahoo seasons config.
	FlagYahooCheckSeason = "yahoo-check-season"
)

// Notification email flags (SMTP submission)
const (
	FlagSMTPHost     = "smtp-host"
	FlagSMTPPort     = "smtp-port"
	FlagSMTPUsername = "smtp-username"
	FlagSMTPPassword = "smtp-password"
	FlagSMTPFrom     = "smtp-from"
	// FlagNotifyEmailTo is a comma-separated list of recipients. Empty
	// disables the email; the report is still printed.
	FlagNotifyEmailTo = "notify-email-to"
)

// Yahoo player download flags
const (
	FlagYahooPlayerPoolMaxAge          = "yahoo-player-pool-max-age"
	FlagYahooPlayerPoolMaxAgeInSeason  = "yahoo-player-pool-max-age-in-season"
	FlagYahooGamePlayerListMaxAge      = "yahoo-game-player-list-max-age"
	FlagYahooGamePlayerListConcurrency = "yahoo-game-player-list-concurrency"
	FlagYahooPoolLeagueConcurrency     = "yahoo-pool-league-concurrency"
)

// Yahoo request rate limiting flags (one token bucket per deployment or per
// process, by FlagYahooRateLimitScope)
const (
	FlagYahooRateLimit      = "yahoo-rate-limit"
	FlagYahooRateBurst      = "yahoo-rate-burst"
	FlagYahooRateLimitScope = "yahoo-rate-limit-scope"
	FlagYahooRateMaxWait    = "yahoo-rate-max-wait"
)

// NHL player landing download flags
const (
	FlagPlayerLandingConcurrency    = "player-landing-concurrency"
	FlagMaxPlayerLandingConcurrency = "max-player-landing-concurrency"
	FlagPlayerLandingBatchSize      = "player-landing-batch-size"
	FlagPlayerLandingPlayersPerExec = "player-landing-players-per-exec"
	FlagPlayerLandingMaxAge         = "player-landing-max-age"
)

// Asset download flags
const (
	// FlagAssetClassConcurrency controls how many asset batches run concurrently
	// within a single asset class child workflow (analogous to FlagPlayerLandingConcurrency).
	FlagAssetClassConcurrency = "asset-class-concurrency"

	// FlagMaxAssetClassConcurrency controls how many asset class child workflows
	// the parent FetchAssetsWorkflow runs concurrently (Phase 4, analogous to
	// FlagMaxPlayerLandingConcurrency).
	FlagMaxAssetClassConcurrency = "max-asset-class-concurrency"

	// FlagAssetBatchSize controls how many assets are processed per
	// FetchAssetBatch activity invocation.
	FlagAssetBatchSize = "asset-batch-size"
)

// Process players workflow flags
const (
	FlagProcessPlayersConcurrency = "process-players-concurrency"
	FlagProcessPlayersBatchSize   = "process-players-batch-size"
)

// Player logs workflow flags
const (
	FlagPlayerLogsBatchSize        = "player-logs-batch-size"
	FlagPlayerLogsBatchConcurrency = "player-logs-batch-concurrency"
	FlagPlayerGameLogMaxAge        = "player-game-log-max-age"
)

// Download workflow flags
const (
	FlagGameDownloadConcurrency = "game-download-concurrency"
	// FlagYahooTeamDownloadConcurrency caps the Yahoo team downloads (roster,
	// team summary) one FetchDay activity runs at once. The Yahoo rate limit
	// (FlagYahooRateLimit) still bounds the request rate.
	FlagYahooTeamDownloadConcurrency = "yahoo-team-download-concurrency"
	FlagMaxSeasonConcurrency         = "max-season-concurrency"
	// FlagDefaultSeasonConcurrency is the worker's season concurrency for a
	// request that names none (SeasonsInput.seasonConcurrency 0 or unset),
	// capped by FlagMaxSeasonConcurrency like an explicit value.
	FlagDefaultSeasonConcurrency = "default-season-concurrency"
	FlagDayConcurrency           = "day-concurrency"
	FlagSkipPreseason            = "skip-preseason"
	FlagRefreshCurrentPlayerLogs = "refresh-current-player-logs"
	FlagRefreshCurrentEdge       = "refresh-current-edge"
	FlagReimportDays             = "reimport-days"
	FlagCurrentSeason            = "current-season"
	FlagSeasonConcurrency        = "season-concurrency"
	FlagSeasonYear               = "season"
	FlagFromSeasonYear           = "from-season"
	FlagToSeasonYear             = "to-season"
)

// Cache flags
const (
	FlagGobCacheTTL            = "gob-cache-ttl"
	FlagGobCacheConfig         = "gob-cache-config"
	FlagBoxscorePlayerCacheTTL = "boxscore-player-cache-ttl"
)

// Metrics collection flags
const (
	FlagCacheIntervalSeconds = "cache-interval-seconds"
	FlagRedisIntervalSeconds = "redis-interval-seconds"
	FlagDBIntervalSeconds    = "db-interval-seconds"
)

// MCP server flags
const (
	FlagMCPPort                 = "mcp-port"
	FlagMCPStdio                = "mcp-stdio"
	FlagMCPToolsets             = "mcp-toolsets"
	FlagMCPYahooLeagues         = "mcp-yahoo-leagues"
	FlagMCPAPIKeysFile          = "mcp-api-keys-file"
	FlagMCPAllowUnauthenticated = "mcp-allow-unauthenticated"
)

// CLI display flags
const (
	FlagTheme = "theme"
)

// Maurice AI chat flags
const (
	FlagMauriceModel             = "maurice-model"
	FlagMauriceConfig            = "maurice-config"
	FlagMauriceMaxTokens         = "maurice-max-tokens"
	FlagMauriceMaxHistory        = "maurice-max-history"
	FlagMauriceMaxToolRounds     = "maurice-max-tool-rounds"
	FlagMauriceEffort            = "maurice-effort"
	FlagMauriceFinalAnswerEffort = "maurice-final-answer-effort"
	FlagMauriceYahooLeagues      = "maurice-yahoo-leagues"
	FlagMauriceTimeZone          = "maurice-time-zone"
	FlagOllamaBaseURL            = "ollama-base-url"
	FlagAnthropicAPIKey          = "anthropic-api-key"
	FlagOpenAIAPIKey             = "openai-api-key"
)

// Provisioner flags
const (
	FlagProvisionerHost     = "provisioner-host"
	FlagProvisionerUser     = "provisioner-user"
	FlagProvisionerPassword = "provisioner-password"
)

// Admin authorization flags
const (
	// FlagAdminGroup is the Authentik group (from the X-authentik-groups
	// header) whose members are granted access to the @admin mutations, the
	// @mauriceReporting queries and the @mauriceMembersAdmin fields.
	FlagAdminGroup = "admin-group"

	// FlagAdminToken is a shared secret accepted via the X-Admin-Token
	// header as an alternative to group-based admin authorization. Empty
	// disables the token path entirely.
	FlagAdminToken = "admin-token"

	// FlagMauriceReportingEnabled turns on the cross-instance Maurice
	// reporting GraphQL fields (@mauriceReporting). Only an Authentik
	// instance with an admin group can enable them, and only a member of
	// that group (never the admin token) can call them.
	FlagMauriceReportingEnabled = "maurice-reporting-enabled"

	// FlagMauriceMembersAdminEnabled turns on the Maurice members admin
	// GraphQL fields (@mauriceMembersAdmin: every instance's members,
	// invitations and logins), under the same conditions as reporting.
	FlagMauriceMembersAdminEnabled = "maurice-members-admin-enabled"

	// FlagInviteURLs maps instances to the address their invitations link
	// to (instance=url, comma-separated), for the api's sendMauriceInvites.
	FlagInviteURLs = "invite-urls"

	// FlagMauriceAccessRecipes maps the instances whose Cloudflare Access
	// email list is applied by hand to the recipe that applies it
	// (instance=recipe, comma-separated): the members admin reports their
	// members' access and the step to run, and invitations wait for it.
	FlagMauriceAccessRecipes = "maurice-access-recipes"
)

// Application session flags
const (
	// FlagSessionHashKey is the secret key of the HMAC under which PuckDB
	// session cookies are stored. Empty uses a random per-process key, so
	// sessions do not survive a restart.
	FlagSessionHashKey = "session-hash-key"

	// FlagInstance names the API instance (the main API, or a Maurice
	// instance) sharing the database with the others. Users, and through
	// them their sessions and conversations, belong to one instance.
	// Required by the api command.
	FlagInstance = "instance"

	// FlagAllUsers makes `user reset-team-offer` reset every user of the
	// instance instead of one.
	FlagAllUsers = "all-users"

	// FlagAuthProvider is the instance's one login provider: authentik
	// (forward-auth headers) or cloudflare (a verified Cloudflare Access
	// JWT). Each ignores the other's headers.
	FlagAuthProvider = "auth-provider"

	// FlagCloudflareAccessTeamDomain is the Cloudflare Zero Trust team
	// domain (<team>.cloudflareaccess.com): the token issuer, and where its
	// signing keys are served. Required by the cloudflare provider.
	FlagCloudflareAccessTeamDomain = "cloudflare-access-team-domain"

	// FlagCloudflareAccessAUD is the AUD tag of the instance's Cloudflare
	// Access application, the audience its tokens must carry. Required by
	// the cloudflare provider.
	FlagCloudflareAccessAUD = "cloudflare-access-aud"

	// FlagMauriceMembers is the path of an instance's members file
	// (appuser.Members): who each login email is (first name), the Yahoo
	// email whose teams are theirs and whether to invite them. Read by
	// `user import-members` into app_members; on `api` it is deprecated
	// (it overrides app_members while given). Empty: no file.
	FlagMauriceMembers = "maurice-members"

	// FlagInviteURL is the instance address `user send-invites` links to.
	FlagInviteURL = "invite-url"
	// FlagInviteDryRun makes `user send-invites` list the invites without
	// sending any.
	FlagInviteDryRun = "invite-dry-run"
	// FlagInviteResend lists the members (login emails, comma-separated)
	// `user send-invites` sends their invitation again.
	FlagInviteResend = "invite-resend"
	// FlagInviteLanguage is the language `user send-invites` sends the
	// invitation in: fr, en or both.
	FlagInviteLanguage = "language"
	// FlagAccessEmailsFile is the JSON array of emails `user record-access`
	// records as applied to Cloudflare Access; empty reads stdin.
	FlagAccessEmailsFile = "access-emails-file"
	// FlagMemberActive is the value `user set-active` sets: whether the
	// member is active.
	FlagMemberActive = "member-active"
)

// API client basic-auth flags. CLI commands that call the GraphQL API
// through the authentik-gated public host authenticate with an authentik
// app password over HTTP Basic (the proxy outpost intercepts the
// Authorization header). Not needed for in-cluster or port-forwarded access.
const (
	// FlagAPIUser is the HTTP Basic auth username (authentik username).
	FlagAPIUser = "api-user"

	// FlagAPIPassword is the HTTP Basic auth password (an authentik app
	// password). Empty disables basic auth entirely.
	FlagAPIPassword = "api-password"
)

// Flag groups - related flags grouped together

// PostgresFlags defines all PostgreSQL connection flags.
var PostgresFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagPostgresHost, "", DefaultPostgresHost, "Postgres host", false},
		{FlagPostgresUser, "", DefaultPostgresUser, "Postgres user", false},
		{FlagPostgresPassword, "", "", "Postgres password", true},
		{FlagPostgresDatabase, "", DefaultPostgresDatabase, "Postgres database", false},
		{FlagPostgresPort, "", DefaultPostgresPort, "Postgres port", false},
		{FlagPostgresSSLMode, "", DefaultPostgresSSLMode, "Postgres SSL mode", false},
		{FlagPostgresTimeZone, "", DefaultPostgresTimeZone, "Postgres time zone", false},
		{FlagPostgresMaxIdleConns, "", DefaultPostgresMaxIdleConns, "Maximum idle database connections", false},
		{FlagPostgresMaxOpenConns, "", DefaultPostgresMaxOpenConns, "Maximum open database connections", false},
	},
}

// SchemaWaitFlags bound how long api and mcp-server wait at startup for the
// database schema to reach this binary's migrations.
var SchemaWaitFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagSchemaWaitSeconds, "", DefaultSchemaWaitSeconds, "Seconds to wait at startup for the database's recorded migration version to reach this binary's newest migration (the worker runs the migrations); 0 checks once", false},
	},
}

// RedisFlags defines all Redis connection flags.
var RedisFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagRedisURL, "", DefaultRedisURL, "Redis url", false},
		{FlagRedisPassword, "", "", "Redis password", true},
		{FlagRedisDB, "", DefaultRedisDB, "Redis db", false},
	},
}

// TemporalFlags defines Temporal connection flags.
var TemporalFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagTemporalHostPort, "", DefaultTemporalHostPort, "Temporal host/port", false},
		{FlagTemporalNamespace, "", DefaultTemporalNamespace, "Temporal namespace", false},
	},
}

// TemporalRetryFlags defines Temporal retry policy and timeout flags.
var TemporalRetryFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagTemporalRetryInitialInterval, "", DefaultTemporalRetryInitialInterval, "Initial interval in seconds between activity retries", false},
		{FlagTemporalRetryMaxInterval, "", DefaultTemporalRetryMaxInterval, "Maximum interval in seconds between activity retries (for rate limit recovery)", false},
		{FlagTemporalRetryMaxAttempts, "", DefaultTemporalRetryMaxAttempts, "Maximum number of activity retry attempts (0 for unlimited)", false},
		{FlagWorkflowExecutionTimeout, "", DefaultWorkflowExecutionTimeout, "Workflow execution timeout in minutes", false},
		{FlagActivityStartToCloseTimeout, "", DefaultActivityStartToCloseTimeout, "Activity start-to-close timeout in minutes", false},
		{FlagFetchDayActivityTimeout, "", DefaultFetchDayActivityTimeout, "Timeout in minutes of activities that make rate-limited Yahoo downloads (FetchDay, the Yahoo NHL games list, game player list plans and pages, the Yahoo season fetch)", false},
		{FlagActivityHeartbeatTimeout, "", DefaultActivityHeartbeatTimeout, "Activity heartbeat timeout in seconds", false},
	},
}

// YahooOAuth2Flags defines Yahoo OAuth2 configuration flags.
var YahooOAuth2Flags = FlagGroup{
	Flags: []FlagDef{
		{FlagYahooOAuth2ClientID, "", "", "Yahoo! OAuth2 Client ID", false},
		{FlagYahooOAuth2ClientSecret, "", "", "Yahoo! OAuth2 Client Secret", true},
		{FlagPublicURL, "", "", "Public URL for OAuth callbacks (e.g., https://localhost:8787 or http://api.example.com)", false},
	},
}

// YahooSeasonsFlags defines the Yahoo seasons configuration file flag.
var YahooSeasonsFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagYahooSeasons, "S", DefaultYahooSeasonsFile, "Yahoo seasons config file", false},
	},
}

// YahooAccessCheckFlags defines the `yahoo check-access` flags.
var YahooAccessCheckFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagYahooCheckSeason, "", DefaultYahooCheckSeason, "Season (start year) to check first, with the season before it as a control; 0 = latest season in the Yahoo seasons config", false},
	},
}

// SMTPFlags defines the SMTP submission flags of the commands sending email
// (`yahoo check-access`, `user send-invites`, and `api` for
// sendMauriceInvites).
var SMTPFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagSMTPHost, "", "", "SMTP submission host", false},
		{FlagSMTPPort, "", DefaultSMTPPort, "SMTP submission port (STARTTLS is used when the server offers it)", false},
		{FlagSMTPUsername, "", "", "SMTP username (empty sends without authentication)", false},
		{FlagSMTPPassword, "", "", "SMTP password", true},
		{FlagSMTPFrom, "", "", "Sender address of the emails", false},
	},
}

// NotifyEmailFlags defines the recipients of notification emails, sent
// through SMTPFlags.
var NotifyEmailFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagNotifyEmailTo, "", "", "Comma-separated recipients of notification emails (empty disables the email)", false},
	},
}

// YahooPlayerFlags defines Yahoo player download flags.
var YahooPlayerFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagYahooPlayerPoolMaxAge, "", DefaultYahooPlayerPoolMaxAge, "Hours before a league's Yahoo player pool is downloaded again before its regular season starts", false},
		{FlagYahooPlayerPoolMaxAgeInSeason, "", DefaultYahooPlayerPoolMaxAgeInSeason, "Hours before a league's Yahoo player pool is downloaded again during its regular season", false},
		{FlagYahooGamePlayerListMaxAge, "", DefaultYahooGamePlayerListMaxAge, "Hours before the player list of a Yahoo NHL game that is not over is downloaded again (a finished season's list is final)", false},
		{FlagYahooGamePlayerListConcurrency, "", DefaultYahooGamePlayerListConcurrency, "Number of seasons whose Yahoo game player lists FetchYahooPlayersWorkflow downloads at once (each walks its pages one at a time)", false},
		{FlagYahooPoolLeagueConcurrency, "", DefaultYahooPoolLeagueConcurrency, "Number of leagues of one season whose Yahoo player pools are downloaded concurrently", false},
	},
}

// YahooRateLimitFlags defines the Yahoo request rate limit and its scope.
var YahooRateLimitFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagYahooRateLimit, "", DefaultYahooRateLimit, "Yahoo requests per second, for the whole deployment (--yahoo-rate-limit-scope=deployment) or for each process (process)", false},
		{FlagYahooRateBurst, "", DefaultYahooRateBurst, "Yahoo requests that may start back to back after an idle period, in the same scope as --yahoo-rate-limit", false},
		{FlagYahooRateLimitScope, "", DefaultYahooRateLimitScope, "Scope of the Yahoo rate limit: deployment (one token bucket in Redis shared by every process; a process falls back to its own bucket while Redis is unavailable) or process (one bucket per process)", false},
		{FlagYahooRateMaxWait, "", DefaultYahooRateMaxWait, "Seconds a Yahoo request may queue for its rate limit slot; a request whose slot is further away fails at once (retryable), so its activity retries later", false},
	},
}

// PlayerLandingFlags defines NHL player landing download flags.
var PlayerLandingFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagPlayerLandingConcurrency, "", DefaultPlayerLandingConcurrency, "Number of concurrent activities for downloading NHL player landings", false},
		{FlagMaxPlayerLandingConcurrency, "", DefaultMaxPlayerLandingConcurrency, "Maximum concurrent activities for player landing downloads", false},
		{FlagPlayerLandingBatchSize, "", DefaultPlayerLandingBatchSize, "Number of players to download per activity", false},
		{FlagPlayerLandingPlayersPerExec, "", DefaultPlayerLandingPlayersPerExec, "Players to process per workflow execution before ContinueAsNew", false},
		{FlagPlayerLandingMaxAge, "", DefaultPlayerLandingMaxAge, "Hours before an active player's cached NHL landing page (the source of player_season_totals) is downloaded again; an inactive player's page is final; 0 never downloads a cached page again", false},
	},
}

// AssetFlags defines asset download workflow flags.
var AssetFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagAssetClassConcurrency, "", DefaultAssetClassConcurrency, "Number of concurrent asset batch activities within each class child workflow", false},
		{FlagMaxAssetClassConcurrency, "", DefaultMaxAssetClassConcurrency, "Maximum concurrent asset class child workflows in the parent fetch-assets workflow", false},
		{FlagAssetBatchSize, "", DefaultAssetBatchSize, "Number of assets processed per FetchAssetBatch activity", false},
	},
}

// ProcessPlayersFlags defines process players workflow flags.
var ProcessPlayersFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagProcessPlayersConcurrency, "", DefaultProcessPlayersConcurrency, "Number of concurrent batch activities for processing players", false},
		{FlagProcessPlayersBatchSize, "", DefaultProcessPlayersBatchSize, "Number of players per batch activity", false},
	},
}

// PlayerLogsFlags defines player logs workflow flags.
var PlayerLogsFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagPlayerLogsBatchSize, "", DefaultPlayerLogsBatchSize, "Number of players per batch when downloading game logs", false},
		{FlagPlayerLogsBatchConcurrency, "", DefaultPlayerLogsBatchConcurrency, "Number of concurrent batches for player logs download", false},
		{FlagPlayerGameLogMaxAge, "", DefaultPlayerGameLogMaxAge, "Hours before a cached NHL player game log (the only source of power-play points, game-winning and overtime goals) is downloaded again, unless it was written once its season was over (from July 1 of the season's end year); 0 never downloads a cached log again (except with --refresh-current-player-logs)", false},
	},
}

// WorkerConcurrencyFlags defines Temporal worker concurrency flags.
var WorkerConcurrencyFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagWorkerQueue, "", DefaultWorkerQueue, "Task queue to poll: tasks, admin, sim (claude-code simulation turns only)", false},
		{FlagWorkerMaxWorkflowPollers, "", DefaultWorkerMaxWorkflowPollers, "Max concurrent workflow task pollers", false},
		{FlagWorkerMaxActivityPollers, "", DefaultWorkerMaxActivityPollers, "Max concurrent activity task pollers", false},
		{FlagWorkerMaxWorkflowExecution, "", DefaultWorkerMaxWorkflowExecution, "Max concurrent workflow task executions", false},
		{FlagWorkerMaxActivityExecution, "", DefaultWorkerMaxActivityExecution, "Max concurrent activity executions", false},
	},
}

// MauriceFlags defines Maurice AI chat flags.
var MauriceFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagMauriceModel, "", DefaultMauriceModel, "Maurice LLM model ID (must be a registered Maurice model)", false},
		{FlagMauriceConfig, "", DefaultMauriceConfig, "Path to Maurice config file (MCP servers, etc.)", false},
		{FlagMauriceMaxTokens, "", DefaultMauriceMaxTokens, "Maurice max tokens per completion", false},
		{FlagMauriceMaxHistory, "", DefaultMauriceMaxHistory, "Maurice max conversation history messages", false},
		{FlagMauriceMaxToolRounds, "", DefaultMauriceMaxToolRounds, "Maurice max tool call rounds per message", false},
		{FlagMauriceEffort, "", DefaultMauriceEffort, "Maurice thinking effort of the tool loop's requests on models with adaptive thinking: low, medium, high, xhigh or max (empty: the model default)", false},
		{FlagMauriceFinalAnswerEffort, "", DefaultMauriceFinalAnswerEffort, "Maurice thinking effort of the no-tools requests that write an answer the tool loop did not give and of the conversation title summary (same values as --maurice-effort)", false},
		{FlagMauriceYahooLeagues, "", DefaultMauriceYahooLeagues, "Comma-separated numeric Yahoo league IDs whose teams Maurice names in the system prompt and offers in its team picker, e.g. 29249 (default: every league)", false},
		{FlagMauriceTimeZone, "", DefaultMauriceTimeZone, "IANA time zone in which Maurice gives the date and time to a member who has stored none (api; an invalid name fails startup)", false},
		{FlagOllamaBaseURL, "", DefaultOllamaBaseURL, "Ollama base URL", false},
		{FlagAnthropicAPIKey, "", "", "Anthropic API key", true},
		{FlagOpenAIAPIKey, "", "", "OpenAI API key", true},
	},
}

// ProvisionerFlags defines database provisioner flags.
var ProvisionerFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagProvisionerHost, "", "", "PostgreSQL host for provisioner connection", false},
		{FlagProvisionerUser, "", "", "PostgreSQL user with CREATE DATABASE privileges", false},
		{FlagProvisionerPassword, "", "", "PostgreSQL provisioner password", true},
	},
}

// AppSessionFlags defines the flags of PuckDB application sessions (api).
var AppSessionFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagSessionHashKey, "", "", "Secret key for hashing PuckDB session cookies (empty: random per process, sessions do not survive a restart)", true},
		{FlagInstance, "", "", "Name of this API instance; users and their conversations belong to one instance (required)", false},
		{FlagAuthProvider, "", DefaultAuthProvider, "Login provider of this instance: authentik (forward-auth headers) or cloudflare (verified Cloudflare Access JWT)", false},
		{FlagCloudflareAccessTeamDomain, "", "", "Cloudflare Zero Trust team domain (<team>.cloudflareaccess.com), required by the cloudflare login provider", false},
		{FlagCloudflareAccessAUD, "", "", "AUD tag of this instance's Cloudflare Access application, required by the cloudflare login provider", false},
		{FlagMauriceMembers, "", DefaultMauriceMembers, "Path of a YAML members file used instead of the instance's members in the database (app_members); a malformed file fails startup (default: none, read the database)", false},
	},
	Deprecated: map[string]string{
		FlagMauriceMembers: "members are read from the database: import the file once with `puckdb user import-members`, then drop the flag",
	},
}

// UserTeamLinkFlags defines the flags of the `user` admin commands: link-team,
// unlink-team and list-teams, which manage internal/yahoolink links directly
// against PostgreSQL, and reset-team-offer, which goes through the API.
var UserTeamLinkFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagInstance, "", "", "Name of the API instance whose users to manage (required)", false},
	},
}

// UserSendInvitesFlags defines the flags `user send-invites` adds to
// UserTeamLinkFlags and SMTPFlags.
var UserSendInvitesFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagInviteURL, "", DefaultInviteURL, "Address of the instance the invitation links to (required)", false},
		{FlagInviteDryRun, "", DefaultInviteDryRun, "List who is invited already and who would be, sending nothing", false},
		{FlagInviteResend, "", DefaultInviteResend, "Comma-separated login emails of members marked invite to send their invitation again, even if one was sent (default: none)", false},
		{FlagInviteLanguage, "", DefaultInviteLanguage, "Language of the invitation: fr, en, or both (the French then the English template)", false},
	},
}

// UserImportMembersFlags defines the flags `user import-members` adds to
// UserTeamLinkFlags.
var UserImportMembersFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagMauriceMembers, "", DefaultMauriceMembers, "Path of the members file to import into the instance's members (required)", false},
	},
}

// UserResetTeamOfferFlags defines the flags `user reset-team-offer` adds to
// UserTeamLinkFlags.
var UserResetTeamOfferFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagAllUsers, "", DefaultAllUsers, "Reset every user of the instance instead of the named one", false},
	},
}

// MauriceAccessFlags defines the instances whose Cloudflare Access is
// gated by a recipe (api, user send-invites).
var MauriceAccessFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagMauriceAccessRecipes, "", DefaultMauriceAccessRecipes, "Comma-separated instance=recipe pairs: the instances whose Cloudflare Access email list is applied by hand and the recipe applying it, e.g. maurice-crapettes=just cloudflared; their members admin reports each member's access and the step to run, and no invitation is sent to a member Access does not admit yet (default: none)", false},
	},
}

// UserAccessFlags defines the flags `user record-access` adds to
// UserTeamLinkFlags.
var UserAccessFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagAccessEmailsFile, "", DefaultAccessEmailsFile, "Path of the JSON array of emails Cloudflare Access was applied with (default: read from stdin)", false},
	},
}

// UserSetActiveFlags defines the flags `user set-active` adds to
// UserTeamLinkFlags.
var UserSetActiveFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagMemberActive, "", DefaultMemberActive, "Whether the member is active (only active members are admitted by Cloudflare Access and invited); --member-active=false makes them inactive", false},
	},
}

// AdminAuthFlags defines admin authorization flags for the @admin GraphQL directive.
var AdminAuthFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagAdminGroup, "", DefaultAdminGroup, "Authentik group granting access to admin GraphQL mutations and, with --maurice-reporting-enabled, the Maurice reporting queries (and, with --maurice-members-admin-enabled, the members admin fields)", false},
		{FlagAdminToken, "", "", "Shared secret token granting access to admin GraphQL mutations (empty disables the token path)", true},
	},
}

// AdminTokenClientFlags defines the admin token of CLI commands calling the
// API server's @admin GraphQL mutations; unlike AdminAuthFlags it has no
// --admin-group, which only the server reads.
var AdminTokenClientFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagAdminToken, "", "", "Shared secret token sent as X-Admin-Token to the API server's admin GraphQL mutations (empty sends none)", true},
	},
}

// MauriceReportingFlags defines the flags of the Maurice reporting fields
// (api).
var MauriceReportingFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagMauriceReportingEnabled, "", DefaultMauriceReportingEnabled, "Serve the read-only cross-instance Maurice reporting GraphQL fields to the --admin-group Authentik group (Authentik instances only; the admin token never authorizes them)", false},
	},
}

// MauriceMembersAdminFlags defines the flags of the Maurice members admin
// fields (api); their invitations are sent through SMTPFlags.
var MauriceMembersAdminFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagMauriceMembersAdminEnabled, "", DefaultMauriceMembersAdminEnabled, "Serve the Maurice members admin GraphQL fields (every instance's members, invitations and logins) to the --admin-group Authentik group (Authentik instances only; the admin token never authorizes them)", false},
		{FlagInviteURLs, "", DefaultInviteURLs, "Comma-separated instance=url pairs: the address each instance's invitations link to, for sendMauriceInvites, e.g. maurice-crapettes=https://maurice.puckdb.ai (default: none, sending refused)", false},
	},
}

// APIBasicAuthFlags defines HTTP Basic auth flags for CLI commands calling
// the GraphQL API through the authentik-gated public host.
var APIBasicAuthFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagAPIUser, "", "", "HTTP Basic auth username for the GraphQL API (authentik app-password auth)", false},
		{FlagAPIPassword, "", "", "HTTP Basic auth password for the GraphQL API (empty disables basic auth)", true},
	},
}

// SeasonRangeFlags defines season selection flags.
var SeasonRangeFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagSeasonYear, "", 0, "Season year (e.g., 2024). Sets both from and to season.", false},
		{FlagFromSeasonYear, "", 0, "Start season year for range (e.g., 2020)", false},
		{FlagToSeasonYear, "", 0, "End season year for range (e.g., 2024)", false},
	},
}

// SyncBehaviorFlags defines non-step behavioral flags for sync.
var SyncBehaviorFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagRefreshCurrentPlayerLogs, "", false, "Re-download player game logs for the latest season, or for every season in an explicit --start-season/--end-season range (overwrites cached files)", false},
		{FlagRefreshCurrentEdge, "", false, "Re-download Edge stats for the latest season, or for every season in an explicit --start-season/--end-season range (overwrites cached files)", false},
		{FlagCurrentSeason, "", DefaultCurrentSeason, "Sync only the current NHL season (from July, the season starting that year), picked when the command starts; cannot be combined with --season, --from-season or --to-season (for a CronJob)", false},
		{FlagReimportDays, "", DefaultReimportDays, "import-seasons: re-import every NHL day, even days whose cached files and importer version are unchanged since their last import (after a schema or data repair)", false},
		{FlagNewsForce, "", DefaultNewsForce, "refresh-news: fetch every news source now, ignoring refresh schedules (e.g. right before a draft)", false},
		{FlagNewsOnly, "", DefaultNewsOnly, "refresh-news: comma-separated news source IDs to refresh (default: every enabled source)", false},
		{FlagDraftLeagues, "", DefaultDraftLeagues, "refresh-draft-rankings: comma-separated Yahoo league IDs (default: the season's leagues in seasons.yaml)", false},
		{FlagDraftBenchPolicy, "", DefaultDraftBenchPolicy, "refresh-draft-rankings: bench seats in draft demand, included or excluded", false},
		{FlagDraftWorkloadCaps, "", DefaultDraftWorkloadCaps, "refresh-draft-rankings: interpret max_games_played/max_goalie_starts as per-player caps (see https://wiki.spe.quebec/en/puckdb/draft/ranking-model)", false},
		{FlagDraftUncertaintyPenalty, "", DefaultDraftUncertaintyPenalty, "refresh-draft-rankings: nonnegative uncertainty penalty on adjusted value (e.g. 0.5)", false},
	},
}

// MetricsIntervalFlags defines metrics collection interval flags.
var MetricsIntervalFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagCacheIntervalSeconds, "", DefaultCacheIntervalSeconds, "Interval in seconds for cache metrics collection", false},
		{FlagRedisIntervalSeconds, "", DefaultRedisIntervalSeconds, "Interval in seconds for Redis metrics collection", false},
		{FlagDBIntervalSeconds, "", DefaultDBIntervalSeconds, "Interval in seconds for database metrics collection", false},
	},
}

// MCPServerFlags defines the MCP server flags: the HTTP listen port, the
// switch to serve over stdio instead, the toolsets to expose, the Yahoo
// leagues the yahoo toolset serves, and the bearer-key authentication of the
// HTTP endpoint (stdio is unaffected: it has no network listener).
var MCPServerFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagMCPPort, "", DefaultMCPPort, "MCP server HTTP port", false},
		{FlagMCPStdio, "", false, "Serve over stdio instead of HTTP", false},
		{FlagMCPToolsets, "", DefaultMCPToolsets, "Comma-separated toolsets to serve: nhl (public NHL data), yahoo (Yahoo fantasy league data), news (player news source coverage and events quoting third-party articles), e.g. nhl,news", false},
		{FlagMCPYahooLeagues, "", DefaultMCPYahooLeagues, "Comma-separated Yahoo league keys the yahoo toolset serves, e.g. 465.l.1001 (default: every league)", false},
		{FlagMCPAPIKeysFile, "", DefaultMCPAPIKeysFile, "Path of a YAML file mapping client names to bearer API keys every HTTP request must present; mutually exclusive with --mcp-allow-unauthenticated, a malformed file fails startup (default: none, so every request is refused)", false},
		{FlagMCPAllowUnauthenticated, "", DefaultMCPAllowUnauthenticated, "Serve the MCP HTTP endpoint with no authentication, refusing no request; mutually exclusive with --mcp-api-keys-file", false},
	},
}

// SpinnerFlags defines spinner display option flags.
var SpinnerFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagTheme, "", "", "Color theme for progress bars (blue, red, green, teal, purple, random, random-each)", false},
	},
}

// TLSFlags defines TLS certificate flags.
var TLSFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagTLSCertificate, "", "", "TLS Certificate", false},
		{FlagTLSKey, "", "", "TLS Key", true},
	},
}

// Single-flag groups for individual flags

// APIServerAddrFlags defines API server address flag.
var APIServerAddrFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagAPIServerAddr, "A", DefaultAPIServerAddr, fmt.Sprintf("API server address (e.g., %s)", DefaultAPIServerAddr), false},
	},
}

// APIPortFlags defines API server port flags.
var APIPortFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagAPIPort, "p", DefaultAPIPort, "API server port", false},
		{FlagAPITLSEnabled, "", false, "Enable TLS Mode", false},
	},
}

// WorkerPortFlags defines worker server port flags.
var WorkerPortFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagWorkerPort, "", DefaultWorkerPort, "Worker metrics port", false},
		{FlagWorkerTLSEnabled, "", false, "Enable TLS Mode", false},
	},
}

// DataPathFlags defines data path flag.
var DataPathFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDataPath, "", "", "Path to local files data", false},
	},
}

// DownloadConcurrencyFlags defines download concurrency flags.
var DownloadConcurrencyFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagMaxSeasonConcurrency, "", DefaultMaxSeasonConcurrency, "Maximum number of seasons to download concurrently", false},
		{FlagDefaultSeasonConcurrency, "", DefaultSeasonConcurrency, "Number of seasons to process concurrently when a request names none (capped by --max-season-concurrency)", false},
		{FlagDayConcurrency, "", DefaultDayConcurrency, "Number of days to download concurrently within each season", false},
		{FlagGameDownloadConcurrency, "", DefaultGameDownloadConcurrency, "Maximum concurrent game file downloads per daily schedule", false},
		{FlagYahooTeamDownloadConcurrency, "", DefaultYahooTeamDownloadConcurrency, "Maximum concurrent Yahoo roster/team summary downloads per day (the Yahoo rate limit still caps the request rate)", false},
		{FlagSkipPreseason, "", false, "Skip downloading and importing preseason games", false},
	},
}

// GobCacheFlags defines gob cache TTL flags.
var GobCacheFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagGobCacheTTL, "", DefaultGobCacheTTL, "TTL in minutes for gob-encoded object cache in Redis (fallback when no config file)", false},
		{FlagGobCacheConfig, "", DefaultGobCacheConfig, "Path to gob cache config YAML (per-type TTL and skip_redis settings)", false},
		{FlagBoxscorePlayerCacheTTL, "", DefaultBoxscorePlayerCacheTTL, "TTL in minutes for boxscore player cache in Redis", false},
	},
}

// SeasonConcurrencyFlags defines season concurrency flag.
var SeasonConcurrencyFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagSeasonConcurrency, "", 0, "Number of seasons to process concurrently (0 uses server default)", false},
	},
}

// Special functions for flags that need custom initialization

// InitLoggingFlags initializes logging flags with custom defaults.
func InitLoggingFlags(flags *flag.FlagSet, defaultLevel, defaultFile string) {
	flags.StringP(FlagLogLevel, "L", defaultLevel, fmt.Sprintf("Log Level: %s", getLogLevelsStr()))
	flags.String(FlagLogFile, defaultFile, fmt.Sprintf("Log file path (empty for stdout, 'default' for %s)", GetDefaultLogPath()))
}

// BindLoggingFlags binds logging flags to viper.
func BindLoggingFlags(flags *flag.FlagSet) error {
	if err := viper.BindPFlag(FlagLogLevel, flags.Lookup(FlagLogLevel)); err != nil {
		return err
	}
	return viper.BindPFlag(FlagLogFile, flags.Lookup(FlagLogFile))
}

// GetSeasonRange returns start and end season years from flags.
// If --season is set, it returns that value for both.
// Otherwise returns --from-season and --to-season (0 means not set).
func GetSeasonRange() (start, end int) {
	season := viper.GetInt(FlagSeasonYear)
	if season != 0 {
		return season, season
	}
	return viper.GetInt(FlagFromSeasonYear), viper.GetInt(FlagToSeasonYear)
}

// EnvFileName is the dotenv file loaded from the current directory.
const EnvFileName = ".env"

// EnvVarPrefix is the prefix viper expects on real environment variables,
// matching SetEnvPrefix below.
const EnvVarPrefix = "PUCKDB_"

// EnvVarName returns the environment variable viper reads for flag when it
// is not typed on the command line (the -/_ replacer of SetupViper).
func EnvVarName(flag string) string {
	return EnvVarPrefix + strings.ToUpper(strings.ReplaceAll(flag, "-", "_"))
}

// SetupViper configures viper for environment variable and .env file support.
//
// The .env file must be loaded into the process environment rather than as a
// viper config file: viper applies the env prefix and the -/_ key replacer
// only to real environment variables, so a config-file key like ADMIN_TOKEN
// can never satisfy a lookup of the admin-token flag.
func SetupViper() {
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.SetEnvPrefix("puckdb")
	viper.AutomaticEnv()
	loadEnvFile()
}

// loadEnvFile loads EnvFileName into the process environment. Keys are
// upper-cased and prefixed with EnvVarPrefix unless already prefixed.
// Variables already present in the environment are not overwritten, so real
// environment variables take precedence over .env values (and CLI flags
// override both via viper).
func loadEnvFile() {
	f, err := os.Open(EnvFileName)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warn().Msgf("error reading env file: %s", err.Error())
		}
		return
	}
	defer f.Close()
	env, err := gotenv.StrictParse(f)
	if err != nil {
		log.Warn().Msgf("error parsing env file: %s", err.Error())
		return
	}
	for key, value := range env {
		name := strings.ToUpper(key)
		if !strings.HasPrefix(name, EnvVarPrefix) {
			name = EnvVarPrefix + name
		}
		if _, exists := os.LookupEnv(name); exists {
			continue
		}
		if err := os.Setenv(name, value); err != nil {
			log.Warn().Msgf("error setting %s from env file: %s", name, err.Error())
		}
	}
}

// Draft helper report flags
const (
	FlagDraftSeason     = "draft-season"
	FlagDraftLeagues    = "draft-leagues"
	FlagDraftOutput     = "draft-output"
	FlagDraftStaleAfter = "draft-stale-after"
	// FlagDraftLegacyLeague is the deprecated alias of FlagDraftLeague on the
	// draft session commands.
	FlagDraftLegacyLeague = "league"
	FlagDraftWatch        = "watch"
	FlagDraftPollInterval = "draft-poll-interval"
	FlagDraftMaxBackoff   = "draft-max-backoff"
	FlagDraftFinalTimeout = "draft-final-timeout"
	FlagDraftRound        = "round"
	FlagDraftPick         = "pick"
	FlagDraftTeamKey      = "team-key"
	FlagDraftPlayerKey    = "player-key"
	FlagDraftCost         = "cost"
	FlagDraftResolution   = "resolution"
)

// DraftFlags defines the flags of the `draft` report commands.
var DraftFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftSeason, "", DefaultDraftSeason, "Season start year of the leagues (e.g. 2026); required", false},
		{FlagDraftLeagues, "", DefaultDraftLeagues, "Comma-separated Yahoo league IDs; required", false},
		{FlagDraftOutput, "", DefaultDraftOutput, "Write the report to this file instead of standard output", false},
		{FlagDraftStaleAfter, "", DefaultDraftStaleAfter, "Hours after which league settings or a player pool are reported stale", false},
	},
}

// DraftSessionFlags identifies a full-key live draft session. A numeric
// league ID without a season resolves to the season whose rules were imported
// last (draftwatch.ResolveIdentity), unlike DraftRankingsFlags.
var DraftSessionFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftLeague, "", DefaultDraftLeague, "Full Yahoo league key (e.g. 465.l.1001) or numeric league ID; required", false},
		{FlagDraftLegacyLeague, "", DefaultDraftLegacyLeague, "Deprecated alias of --" + FlagDraftLeague, false},
		{FlagDraftSeason, "", DefaultDraftSeason, "Season start year of a numeric league ID (default: the season whose rules for that ID were imported last); with a full key it must be the key's season", false},
	},
	Deprecated: map[string]string{FlagDraftLegacyLeague: "use --" + FlagDraftLeague},
}

// DraftWatchFlags controls live polling. Duration values are seconds so they
// can be supplied through viper/env files.
var DraftWatchFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftWatch, "", false, "Keep polling until canceled or Yahoo reports the draft complete", false},
		{FlagDraftPollInterval, "", DefaultDraftPollIntervalSeconds, "Seconds between successful draft polls", false},
		{FlagDraftMaxBackoff, "", DefaultDraftMaxBackoffSeconds, "Maximum seconds between failed or rate-limited polls", false},
		{FlagDraftFinalTimeout, "", DefaultDraftFinalTimeoutSeconds, "Seconds allowed for the final reconciliation after cancellation", false},
	},
}

// DraftManualSlotFlags identifies a slot edited by a manual operation.
var DraftManualSlotFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftRound, "", DefaultDraftRound, "Draft round for a manual operation", false},
		{FlagDraftPick, "", DefaultDraftPick, "Overall pick number for a manual operation", false},
	},
}

// DraftManualPickFlags describes a locally recorded selection.
var DraftManualPickFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftTeamKey, "", DefaultDraftTeamKey, "Yahoo team key for a manual pick", false},
		{FlagDraftPlayerKey, "", DefaultDraftPlayerKey, "Yahoo player key for a manual pick", false},
		{FlagDraftCost, "", DefaultDraftCost, "Auction cost for a manual pick", false},
	},
}

// DraftResolutionFlags selects the explicit side of a manual/Yahoo conflict.
var DraftResolutionFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftResolution, "", DefaultDraftResolution, "Conflict resolution: keep-manual or accept-upstream", false},
	},
}

// Draft ranking flags
const (
	FlagDraftLeague        = "draft-league"
	FlagDraftPositions     = "draft-positions"
	FlagDraftPlayers       = "draft-players"
	FlagDraftFormat        = "draft-format"
	FlagDraftScenario      = "draft-scenario"
	FlagDraftSearch        = "draft-search"
	FlagDraftSort          = "draft-sort"
	FlagDraftDirection     = "draft-direction"
	FlagDraftOffset        = "draft-offset"
	FlagDraftLimit         = "draft-limit"
	FlagDraftSnapshot      = "draft-snapshot"
	FlagDraftKeepSnapshots = "draft-keep-snapshots"
	// Refresh settings of the refresh-draft-rankings sync step.
	FlagDraftBenchPolicy        = "draft-bench-policy"
	FlagDraftWorkloadCaps       = "draft-workload-caps"
	FlagDraftUncertaintyPenalty = "draft-uncertainty-penalty"
)

// DraftRankingsFlags defines the flags of `draft rankings`. A numeric league
// ID without a season resolves in the current season (draftrank.ParseLeague),
// unlike DraftSessionFlags.
var DraftRankingsFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftLeague, "", DefaultDraftLeague, "Full Yahoo league key (e.g. 465.l.1001) or numeric league ID; required", false},
		{FlagDraftSeason, "", DefaultDraftSeason, "Season start year of a numeric league ID (default: the current season); not used with a full key", false},
		{FlagDraftPositions, "", DefaultDraftPositions, "Comma-separated positions (C,LW,RW,D,G); a player matching any is listed once", false},
		{FlagDraftPlayers, "", DefaultDraftPlayers, "Comma-separated Yahoo player keys to compare", false},
		{FlagDraftFormat, "", DefaultDraftFormat, "Output format: table, csv or json", false},
		{FlagDraftScenario, "", DefaultDraftScenario, "Scenario: baseline, conservative, base or optimistic (default: base when news scenarios exist)", false},
		{FlagDraftSearch, "", DefaultDraftSearch, "Words that must all appear in the player's name, team or key", false},
		{FlagDraftSort, "", DefaultDraftSort, "Sort: overall_rank, position_rank, name, team, score, value, adjusted_value, uncertainty, tier, baseline_rank, rank_change", false},
		{FlagDraftDirection, "", DefaultDraftDirection, "Sort direction: asc or desc (default: the field's natural direction)", false},
		{FlagDraftOffset, "", DefaultDraftOffset, "Rows to skip", false},
		{FlagDraftLimit, "", DefaultDraftLimit, "Rows to return (0: every matching player)", false},
		{FlagDraftSnapshot, "", DefaultDraftSnapshot, "Snapshot ID to read instead of the league's latest", false},
		{FlagDraftOutput, "", DefaultDraftOutput, "Write the rankings to this file instead of standard output", false},
		{FlagDraftStaleAfter, "", DefaultDraftStaleAfter, "Hours after which a snapshot or player pool is reported stale", false},
	},
}

// DraftAPIFlags defines the draft ranking read settings of the API and the
// MCP server.
var DraftAPIFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftStaleAfter, "", DefaultDraftStaleAfter, "Hours after which a ranking snapshot or player pool is reported stale", false},
	},
}

// DraftWorkerFlags defines the worker's draft ranking settings.
var DraftWorkerFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagDraftKeepSnapshots, "", DefaultDraftKeepSnapshots, "Ranking snapshots kept per league (older ones are deleted after a successful refresh)", false},
	},
}

// Player news flags
const (
	FlagNewsSourcesFile         = "news-sources-file"
	FlagNewsProcessBatchSize    = "news-process-batch-size"
	FlagNewsIncidentWindowHours = "news-incident-window-hours"
	FlagNewsRetentionDays       = "news-retention-days"
	FlagNewsKeepVersions        = "news-keep-versions"
	FlagNewsFetchMaxAttempts    = "news-fetch-max-attempts"
	FlagNewsFetchRetryInitial   = "news-fetch-retry-initial"
	FlagNewsFetchRetryMax       = "news-fetch-retry-max"
	FlagNewsScheduleMinutes     = "news-schedule-minutes"
	FlagNewsForce               = "news-force"
	FlagNewsOnly                = "news-only"
	FlagNewsSeason              = "news-season"
	FlagNewsSinceDays           = "news-since-days"
	FlagNewsLimit               = "news-limit"
	FlagNewsPlayerNHLID         = "news-player-nhl-id"
	FlagNewsPlayerYahooID       = "news-player-yahoo-id"
	FlagNewsOutput              = "news-output"
)

// Player news event extraction flags
const (
	FlagNewsExtractEnabled         = "news-extract-enabled"
	FlagNewsExtractProvider        = "news-extract-provider"
	FlagNewsExtractModel           = "news-extract-model"
	FlagNewsExtractReasoningEffort = "news-extract-reasoning-effort"
	FlagNewsExtractMaxOutputTokens = "news-extract-max-output-tokens"
	FlagNewsExtractMaxInputChars   = "news-extract-max-input-chars"
	FlagNewsExtractBatchSize       = "news-extract-batch-size"
	FlagNewsExtractConcurrency     = "news-extract-concurrency"
	FlagNewsExtractMaxCalls        = "news-extract-max-calls"
	FlagNewsExtractMaxTokens       = "news-extract-max-tokens"
	FlagNewsExtractMaxAttempts     = "news-extract-max-attempts"
	FlagNewsExtractRetryMinutes    = "news-extract-retry-minutes"
	FlagNewsExtractTimeoutSeconds  = "news-extract-timeout-seconds"
	FlagNewsExtractLookbackDays    = "news-extract-lookback-days"
	FlagNewsEvalCorpus             = "news-eval-corpus"
)

// NewsSourcesFlags selects the news source set (worker, report and mcp-server).
var NewsSourcesFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagNewsSourcesFile, "", DefaultNewsSourcesFile, "YAML file of player news sources (default: the built-in set, see https://wiki.spe.quebec/en/puckdb/draft/player-news)", false},
	},
}

// NewsWorkerFlags defines the worker's player news ingestion settings.
var NewsWorkerFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagNewsProcessBatchSize, "", DefaultNewsProcessBatchSize, "Article versions processed per news activity", false},
		{FlagNewsIncidentWindowHours, "", DefaultNewsIncidentWindowHours, "Hours within which same-category reports for a player join one incident", false},
		{FlagNewsRetentionDays, "", DefaultNewsRetentionDays, "Days news articles and incidents are kept after they were last seen or reported", false},
		{FlagNewsKeepVersions, "", DefaultNewsKeepVersions, "Versions kept per news article (versions behind an incident are always kept)", false},
		{FlagNewsFetchMaxAttempts, "", DefaultNewsFetchMaxAttempts, "Attempts per news source fetch before it is recorded as failed", false},
		{FlagNewsFetchRetryInitial, "", DefaultNewsFetchRetryInitial, "Seconds before the first news fetch retry (doubles each attempt)", false},
		{FlagNewsFetchRetryMax, "", DefaultNewsFetchRetryMax, "Maximum seconds between news fetch retries", false},
		{FlagNewsScheduleMinutes, "", DefaultNewsScheduleMinutes, "Start the news refresh every N minutes via a Temporal schedule (0 removes the schedule)", false},
	},
}

// NewsExtractModelFlags selects the model that extracts news events and
// bounds each call (worker and `news eval`).
var NewsExtractModelFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagNewsExtractProvider, "", DefaultNewsExtractProvider, "LLM provider of news event extraction: anthropic, openai or ollama", false},
		{FlagNewsExtractModel, "", DefaultNewsExtractModel, "LLM model of news event extraction", false},
		{FlagNewsExtractReasoningEffort, "", DefaultNewsExtractReasoningEffort, "Reasoning effort of news event extraction for openai and ollama: none, minimal, low, medium or high (none turns off a thinking model's reasoning; empty keeps the provider default; ignored by anthropic)", false},
		{FlagNewsExtractMaxOutputTokens, "", DefaultNewsExtractMaxOutputTokens, "Maximum output tokens per news extraction call", false},
		{FlagNewsExtractMaxInputChars, "", DefaultNewsExtractMaxInputChars, "Maximum article characters sent per news extraction call", false},
		{FlagNewsExtractTimeoutSeconds, "", DefaultNewsExtractTimeoutSeconds, "Seconds before a news extraction call times out", false},
	},
}

// NewsExtractWorkerFlags turns on news event extraction in the refresh and
// bounds its cost.
var NewsExtractWorkerFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagNewsExtractEnabled, "", DefaultNewsExtractEnabled, "Extract validated news events with the LLM after each news refresh", false},
		{FlagNewsExtractBatchSize, "", DefaultNewsExtractBatchSize, "Article versions per news extraction activity", false},
		{FlagNewsExtractConcurrency, "", DefaultNewsExtractConcurrency, "Concurrent LLM calls per news extraction activity", false},
		{FlagNewsExtractMaxCalls, "", DefaultNewsExtractMaxCalls, "Maximum LLM calls per news refresh", false},
		{FlagNewsExtractMaxTokens, "", DefaultNewsExtractMaxTokens, "Maximum LLM tokens (prompt plus completion) per news refresh", false},
		{FlagNewsExtractMaxAttempts, "", DefaultNewsExtractMaxAttempts, "Attempts per article version before a failing extraction is left for review", false},
		{FlagNewsExtractRetryMinutes, "", DefaultNewsExtractRetryMinutes, "Minutes before a failed news extraction is retried", false},
		{FlagNewsExtractLookbackDays, "", DefaultNewsExtractLookbackDays, "Extract only versions behind incidents reported in the last N days", false},
	},
}

// NewsEvalFlags defines the flags of the `news eval` command.
var NewsEvalFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagNewsEvalCorpus, "", DefaultNewsEvalCorpus, "Labeled evaluation corpus YAML (default: the built-in corpus)", false},
		{FlagNewsIncidentWindowHours, "", DefaultNewsIncidentWindowHours, "Hours within which reports of one event are reconciled together", false},
		{FlagNewsOutput, "", DefaultNewsOutput, "Write the report to this file instead of standard output", false},
	},
}

// NewsEventsReportFlags defines the flags of the `news events` command.
var NewsEventsReportFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagNewsSinceDays, "", DefaultNewsSinceDays, "Show events and extraction problems of the last N days", false},
		{FlagNewsLimit, "", DefaultNewsLimit, "Maximum events and extraction problems listed", false},
		{FlagNewsPlayerNHLID, "", DefaultNewsPlayerNHLID, "Also list every event of this NHL player ID", false},
		{FlagNewsPlayerYahooID, "", DefaultNewsPlayerYahooID, "Also list every event of this Yahoo player ID", false},
		{FlagNewsExtractMaxAttempts, "", DefaultNewsExtractMaxAttempts, "Attempts after which a failing extraction is listed for review", false},
		{FlagNewsOutput, "", DefaultNewsOutput, "Write the report to this file instead of standard output", false},
	},
}

// NewsReportFlags defines the flags of the `news report` command.
var NewsReportFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagNewsSeason, "", DefaultNewsSeason, "Season start year whose Yahoo status coverage is shown (default: the current season)", false},
		{FlagNewsSinceDays, "", DefaultNewsSinceDays, "Show incidents reported in the last N days", false},
		{FlagNewsLimit, "", DefaultNewsLimit, "Maximum incidents and unattached subjects listed", false},
		{FlagNewsPlayerNHLID, "", DefaultNewsPlayerNHLID, "Also report on this NHL player ID", false},
		{FlagNewsPlayerYahooID, "", DefaultNewsPlayerYahooID, "Also report on this Yahoo player ID", false},
		{FlagNewsOutput, "", DefaultNewsOutput, "Write the report to this file instead of standard output", false},
	},
}

// allFlagGroups contains all flag groups for sensitive flag detection.
var allFlagGroups = []*FlagGroup{
	&PostgresFlags,
	&RedisFlags,
	&ProvisionerFlags,
	&YahooOAuth2Flags,
	&TLSFlags,
	&MauriceFlags,
	&AdminAuthFlags,
	&AdminTokenClientFlags,
	&AppSessionFlags,
	&APIBasicAuthFlags,
	&SMTPFlags,
}

// LogFlagValues logs all viper settings at debug level, redacting sensitive values.
func LogFlagValues() {
	settings := viper.AllSettings()
	if len(settings) == 0 {
		return
	}

	// Build set of sensitive flags from all groups
	sensitiveFlags := make(map[string]bool)
	for _, group := range allFlagGroups {
		for k, v := range group.sensitiveFlags() {
			sensitiveFlags[k] = v
		}
	}

	// Collect and sort keys for consistent output
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		// Convert underscore back to hyphen for flag name lookup
		flagName := strings.ReplaceAll(key, "_", "-")
		value := settings[key]
		if sensitiveFlags[flagName] {
			log.Debug().Str("flag", flagName).Str("value", "[REDACTED]").Msg("config")
		} else {
			log.Debug().Str("flag", flagName).Interface("value", value).Msg("config")
		}
	}
}

// Forecast evaluation flags (`forecast eval`).
const (
	FlagForecastSeason          = "forecast-season"
	FlagForecastFirstCutoff     = "forecast-first-cutoff"
	FlagForecastLastCutoff      = "forecast-last-cutoff"
	FlagForecastStepDays        = "forecast-step-days"
	FlagForecastWindowDays      = "forecast-window-days"
	FlagForecastDraws           = "forecast-draws"
	FlagForecastSeed            = "forecast-seed"
	FlagForecastActiveDays      = "forecast-active-days"
	FlagForecastTeamGameShape   = "forecast-team-game-shape"
	FlagForecastPlayerGameShape = "forecast-player-game-shape"
	FlagForecastOutput          = "forecast-output"
)

// Matchup odds flag names (`forecast matchup`).
const (
	FlagOddsSeason    = "odds-season"
	FlagOddsLeague    = "odds-league"
	FlagOddsTeam      = "odds-team"
	FlagOddsNow       = "odds-now"
	FlagOddsOpponent  = "odds-opponent"
	FlagOddsWeekStart = "odds-week-start"
	FlagOddsWeekEnd   = "odds-week-end"
	FlagOddsDraws     = "odds-draws"
	FlagOddsSeed      = "odds-seed"
	FlagOddsOutput    = "odds-output"
)

// MatchupOddsFlags defines the flags of `forecast matchup`.
var MatchupOddsFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagOddsSeason, "", DefaultOddsSeason, "Season start year of the league (default: the current season, July rollover)", false},
		{FlagOddsLeague, "", DefaultOddsLeague, "Numeric Yahoo league ID; required", false},
		{FlagOddsTeam, "", DefaultOddsTeam, "Yahoo team ID the odds are for; required", false},
		{FlagOddsNow, "", DefaultOddsNow, "Clock, RFC 3339 (default: now)", false},
		{FlagOddsOpponent, "", DefaultOddsOpponent, "Opponent team ID, with --odds-week-start and --odds-week-end, instead of the imported matchup covering today", false},
		{FlagOddsWeekStart, "", DefaultOddsWeekStart, "First day of the matchup week, YYYY-MM-DD (with --odds-opponent)", false},
		{FlagOddsWeekEnd, "", DefaultOddsWeekEnd, "Last day of the matchup week, YYYY-MM-DD (with --odds-opponent)", false},
		{FlagOddsDraws, "", DefaultOddsDraws, "Monte Carlo draws", false},
		{FlagOddsSeed, "", DefaultOddsSeed, "Seed of the draws (non-negative)", false},
		{FlagOddsOutput, "", DefaultOddsOutput, "Write the report to this file instead of standard output", false},
	},
}

// Roto odds flag names (`forecast roto`, `forecast roto-backtest`).
const (
	FlagRotoSeason   = "roto-season"
	FlagRotoLeague   = "roto-league"
	FlagRotoMaxGames = "roto-max-games"
	FlagRotoDraws    = "roto-draws"
	FlagRotoSeed     = "roto-seed"
	FlagRotoOutput   = "roto-output"
	FlagRotoNow      = "roto-now"
	FlagRotoCutoffs  = "roto-cutoffs"
)

// RotoOddsFlags defines the flags `forecast roto` and `forecast
// roto-backtest` share.
var RotoOddsFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagRotoSeason, "", DefaultRotoSeason, "Season start year of the league (default: the current season, July rollover)", false},
		{FlagRotoLeague, "", DefaultRotoLeague, "Numeric Yahoo league ID of a rotisserie league; required", false},
		{FlagRotoMaxGames, "", DefaultRotoMaxGames, "Maximum games played per starting slot, replacing the league's (0: no limit; -1: the league's max_games_played setting, none when unstated)", false},
		{FlagRotoDraws, "", DefaultRotoDraws, "Monte Carlo draws", false},
		{FlagRotoSeed, "", DefaultRotoSeed, "Seed of the draws (non-negative)", false},
		{FlagRotoOutput, "", DefaultRotoOutput, "Write the report to this file instead of standard output", false},
	},
}

// RotoClockFlags defines the clock flag of `forecast roto`.
var RotoClockFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagRotoNow, "", DefaultRotoNow, "Clock, RFC 3339 (default: now)", false},
	},
}

// RotoBacktestFlags defines the cutoff flag of `forecast roto-backtest`.
var RotoBacktestFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagRotoCutoffs, "", DefaultRotoCutoffs, "Comma-separated fantasy days (YYYY-MM-DD) to forecast at, each at 16:00 UTC (08:00 Pacific standard time, 09:00 daylight); required", false},
	},
}

// ForecastEvalFlags defines the flags of `forecast eval`.
var ForecastEvalFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagForecastSeason, "", DefaultForecastSeason, "Season start year to hold out (e.g. 2024 for 2024-25); required", false},
		{FlagForecastFirstCutoff, "", DefaultForecastFirstCutoff, fmt.Sprintf("First cutoff, YYYY-MM-DD (default: %d days after the season's first day)", DefaultForecastFirstCutoffDays), false},
		{FlagForecastLastCutoff, "", DefaultForecastLastCutoff, "Last cutoff, YYYY-MM-DD (default: the last day a full window fits in the season)", false},
		{FlagForecastStepDays, "", DefaultForecastStepDays, "Days between cutoffs", false},
		{FlagForecastWindowDays, "", DefaultForecastWindowDays, "Days each forecast covers from its cutoff", false},
		{FlagForecastDraws, "", DefaultForecastDraws, "Monte Carlo draws per forecast", false},
		{FlagForecastSeed, "", DefaultForecastSeed, "Seed of the draws (non-negative)", false},
		{FlagForecastActiveDays, "", DefaultForecastActiveDays, "Score players who played within this many days before the cutoff", false},
		{FlagForecastTeamGameShape, "", DefaultForecastTeamGameShape, "Gamma shape of a club's scoring environment in one game (0: off)", false},
		{FlagForecastPlayerGameShape, "", DefaultForecastPlayerGameShape, "Gamma shape of a player's involvement in one game (0: off)", false},
		{FlagForecastOutput, "", DefaultForecastOutput, "Write the report to this file instead of standard output", false},
	},
}

// Expected-goals evaluation flags (`xg eval`).
const (
	FlagXGFirstTrainingSeason = "xg-first-training-season"
	FlagXGFirstHoldoutSeason  = "xg-first-holdout-season"
	FlagXGLastHoldoutSeason   = "xg-last-holdout-season"
	FlagXGGameType            = "xg-game-type"
	FlagXGBootstrapSamples    = "xg-bootstrap-samples"
	FlagXGSeed                = "xg-seed"
	FlagXGRidge               = "xg-ridge"
	FlagXGCalibrationBins     = "xg-calibration-bins"
	FlagXGSparseThreshold     = "xg-sparse-threshold"
	FlagXGOutput              = "xg-output"
)

// XGEvalFlags defines the flags of `xg eval`.
var XGEvalFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagXGFirstTrainingSeason, "", DefaultXGFirstTrainingSeason, "First season start year included in training; required", false},
		{FlagXGFirstHoldoutSeason, "", DefaultXGFirstHoldoutSeason, "First season start year held out; required", false},
		{FlagXGLastHoldoutSeason, "", DefaultXGLastHoldoutSeason, "Last season start year held out (default: first holdout)", false},
		{FlagXGGameType, "", DefaultXGGameType, "Game type: regular_season or playoffs", false},
		{FlagXGBootstrapSamples, "", DefaultXGBootstrapSamples, "Game-cluster bootstrap samples", false},
		{FlagXGSeed, "", DefaultXGSeed, "Bootstrap seed (non-negative)", false},
		{FlagXGRidge, "", DefaultXGRidge, "Logistic-regression ridge penalty", false},
		{FlagXGCalibrationBins, "", DefaultXGCalibrationBins, "Equal-width calibration bins", false},
		{FlagXGSparseThreshold, "", DefaultXGSparseThreshold, "Rows below which a shot-type/strength cell is sparse", false},
		{FlagXGOutput, "", DefaultXGOutput, "Write the report to this file instead of standard output", false},
	},
}

const (
	// FlagCuriosityFromSeason is the first season (start year) `curiosity
	// refresh-streaks` rebuilds.
	FlagCuriosityFromSeason = "curiosity-from-season"
	// FlagCuriosityToSeason is the last season (start year) it rebuilds;
	// 0 is the current season.
	FlagCuriosityToSeason = "curiosity-to-season"
)

// CuriosityFlags defines the flags of `curiosity refresh-streaks`.
var CuriosityFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagCuriosityFromSeason, "", DefaultCuriosityFromSeason, "First season start year to rebuild", false},
		{FlagCuriosityToSeason, "", DefaultCuriosityToSeason, "Last season start year to rebuild (0: the current season)", false},
	},
}

const (
	FlagWinProbFirstTrainingSeason = "winprob-first-training-season"
	FlagWinProbFirstHoldoutSeason  = "winprob-first-holdout-season"
	FlagWinProbLastHoldoutSeason   = "winprob-last-holdout-season"
	FlagWinProbGameType            = "winprob-game-type"
	FlagWinProbRidge               = "winprob-ridge"
	FlagWinProbOutput              = "winprob-output"
)

// WinProbFlags defines the flags shared by `winprob eval` and publish.
var WinProbFlags = FlagGroup{
	Flags: []FlagDef{
		{FlagWinProbFirstTrainingSeason, "", DefaultWinProbFirstTrainingSeason, "First season start year included in fitting; required", false},
		{FlagWinProbFirstHoldoutSeason, "", DefaultWinProbFirstHoldoutSeason, "First season start year held out; required by eval", false},
		{FlagWinProbLastHoldoutSeason, "", DefaultWinProbLastHoldoutSeason, "Last season start year held out (default: first holdout)", false},
		{FlagWinProbGameType, "", DefaultWinProbGameType, "Game type: regular_season or playoffs", false},
		{FlagWinProbRidge, "", DefaultWinProbRidge, "Logistic-regression ridge penalty", false},
		{FlagWinProbOutput, "", DefaultWinProbOutput, "For winprob eval, write the report to this file instead of standard output", false},
	},
}
