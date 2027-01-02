package cmd

import (
	"context"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/lru"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/documentaryui"
	"github.com/sperano/puckdb/internal/documentaryview"
	"github.com/sperano/puckdb/internal/draftboard"
	"github.com/sperano/puckdb/internal/draftboardui"
	"github.com/sperano/puckdb/internal/draftwatch"
	"github.com/sperano/puckdb/internal/graph"
	"github.com/sperano/puckdb/internal/graph/generated"
	"github.com/sperano/puckdb/internal/httpx"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/maurice"
	"github.com/sperano/puckdb/internal/mauricereport"
	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/sperano/puckdb/internal/membertz"
	"github.com/sperano/puckdb/internal/metrics"
	"github.com/sperano/puckdb/internal/replay"
	"github.com/sperano/puckdb/internal/replayfantasy"
	"github.com/sperano/puckdb/internal/replayui"
	"github.com/sperano/puckdb/internal/simreport"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/winprob"
	"github.com/sperano/puckdb/internal/xgpublish"
	"github.com/sperano/puckdb/internal/yahoolink"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

const (
	MaxUploadSize = 1 << 32 // 8GB
	MaxMemory     = 1 << 28 // 256MB
	buildPath     = "/build"
	graphQLPath   = "/graphql"
	// pingPath is the kubelet probes' path, the one path a member instance
	// answers without a login identity.
	pingPath    = "/ping"
	metricsPath = "/metrics"
	// draftBoardPath is where the API mounts the embedded live draft board.
	draftBoardPath = "/draft"
	// replayPath is where the API mounts the embedded rink replay page.
	replayPath = "/replay"
	// documentaryPath is where the API mounts season stories and their data.
	documentaryPath = "/documentary"
	// graphQLInternalError is the message a client gets for a resolver
	// panic, the same as gqlgen's default.
	graphQLInternalError = "internal system error"
)

// apiFlagGroups lists every flag group the api command exposes. Defined
// once and shared by InitFlags (registration) and BindFlags (viper binding
// in PreRunE) so the two can never drift out of sync.
var apiFlagGroups = []*config.FlagGroup{
	&config.RedisFlags,
	&config.YahooOAuth2Flags,
	&config.TemporalFlags,
	&config.APIPortFlags,
	&config.TLSFlags,
	&config.MauriceFlags,
	&config.PostgresFlags,
	&config.SchemaWaitFlags,
	&config.AdminAuthFlags,
	&config.MauriceReportingFlags,
	&config.MauriceMembersAdminFlags,
	&config.MauriceAccessFlags,
	&config.SMTPFlags,
	&config.AppSessionFlags,
	&config.YahooSeasonsFlags,
	&config.DraftAPIFlags,
	&config.DataPathFlags,
	&config.GobCacheFlags,
	&config.YahooRateLimitFlags,
	&config.DraftWatchFlags,
}

func cmdAPI() *cobra.Command {
	var cmd = &cobra.Command{
		Use:     "api",
		Short:   "Start HTTP/GraphQL server",
		Long:    `Start the HTTP server with GraphQL endpoint and Yahoo OAuth handlers`,
		PreRunE: bindFlagsPreRunE(apiFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			config.LogFlagValues()

			// Open PostgreSQL pool for data queries
			pool, err := openPGXPool(cmd.Context())
			if err != nil {
				return fmt.Errorf("open database pool: %w", err)
			}
			defer pool.Close()
			// Before the schema wait and any other client: reporting it
			// cannot authorize, a missing instance name or a bad login
			// provider fails fast (startAppSessions checks the last two
			// before waiting).
			auth := apiAuth{
				yahoo:        yahooAuthFrom(viper.GetViper()),
				admin:        adminAuthFrom(viper.GetViper()),
				reporting:    mauriceReportingFrom(viper.GetViper()),
				membersAdmin: mauriceMembersAdminFrom(viper.GetViper()),
			}
			if err := auth.validate(); err != nil {
				return err
			}
			invites, err := inviteConfigFrom(viper.GetViper())
			if err != nil {
				return err
			}
			accessRecipes, err := accessRecipesFrom(viper.GetViper())
			if err != nil {
				return err
			}
			sessions, err := startAppSessions(cmd.Context(), pool)
			if err != nil {
				return err
			}

			// the oauth2 token for yahoo authentication is cached in redis
			redisClient := newRedisClient()
			defer closeOrWarn(redisClient, "redis client")

			// create temporal client for GraphQL resolver. The API process
			// starts no Temporal workers, so there is nothing worth reporting
			// through a metrics handler here.
			temporalClient, err := newTemporalClient(nil)
			if err != nil {
				return err
			}
			defer temporalClient.Close()

			queries := sqlcdb.New(pool)

			// The rankings API and the live board share one ranking service:
			// the same dynamic issues and one snapshot cache.
			draftService := newDraftService(pool)
			draftBoard, err := newDraftBoardService(pool, redisClient, draftService)
			if err != nil {
				return err
			}
			defer closeDraftBoard(draftBoard)
			// The Yahoo league allowlist of both Maurice's prompt and the team
			// picker: a malformed list fails startup rather than widening
			// either to every league.
			yahooLeagues, err := mauriceYahooLeaguesFrom(viper.GetViper())
			if err != nil {
				return err
			}
			// The default zone of Maurice's dates: an invalid name fails
			// startup rather than dating every turn in UTC.
			defaultZone, err := mauriceTimeZoneFrom(viper.GetViper())
			if err != nil {
				return err
			}
			timezones := membertz.NewPGStore(pool)
			replayStore := replay.NewPGStore(pool)
			xgStore := xgpublish.NewPGStore(pool)
			resolver := &graph.Resolver{
				TemporalClient: temporalClient,
				RedisClient:    redisClient,
				MauriceTeams:   yahoolink.NewPicker(pool, yahooLeagues, yahoolink.CurrentSeason),
				// Scoped to the caller's own member row.
				MauriceTimezones: timezones,
				TeamOffers:       yahoolink.NewPGStore(pool),
				Queries:          queries,
				DB:               pool,
				Draft:            draftService,
				DraftBoard:       draftBoard,
				PublicURL:        auth.yahoo.PublicURL,
				YahooSeasons:     config.GetYahooSeasonsConfig,
				// Gated per field by @mauriceReporting.
				MauriceReporting: mauricereport.NewPGStore(pool),
				// Gated per field by @mauriceMembersAdmin.
				MauriceMembers: memberadmin.NewService(pool, invites, accessRecipes),
				Replay:         replayStore,
				GameStory:      winprob.Service{Timelines: replayStore, Models: winprob.NewPGStore(pool), XG: xgStore},
				// The night view shares the team picker's league allowlist.
				ReplayFantasy: replayfantasy.NewService(yahoolink.NewPGStore(pool), replayfantasy.NewPGStore(pool), yahooLeagues),
				Documentary:   documentaryview.NewService(yahoolink.NewPGStore(pool), documentaryview.NewPGStore(pool), yahooLeagues),
				SimReports:    simreport.NewPGStore(pool),
				XG:            xgStore,
			}

			// Initialize Maurice AI chat
			mauriceService, cleanup, err := initMaurice(cmd.Context(), pool, yahooLeagues, timezones, defaultZone)
			if err != nil {
				log.Warn().Err(err).Msg("Maurice initialization failed, AI chat will be unavailable")
			} else {
				resolver.MauriceService = mauriceService
				defer cleanup()
			}

			listen := fmt.Sprintf(":%d", viper.GetInt(config.FlagAPIPort))
			log.Info().Msgf("Go to %s/ to authenticate with Yahoo or to access the GraphQL console", viper.GetString(config.FlagPublicURL))
			r := setupAPIRouter(redisClient, resolver, sessions, auth)
			srv := &http.Server{Addr: listen, Handler: r, ErrorLog: config.ServerErrorLog()}
			return runHTTPServer(cmd.Context(), srv,
				viper.GetBool(config.FlagAPITLSEnabled),
				viper.GetString(config.FlagTLSCertificate),
				viper.GetString(config.FlagTLSKey),
			)
		},
	}
	flags := cmd.Flags()
	config.InitFlags(flags, apiFlagGroups...)
	return cmd
}

const draftBoardStalePollIntervals = 3

func newDraftBoardService(pool *pgxpool.Pool, redisClient *redis.Client, rankings draftboard.RankingReader) (*draftboard.Service, error) {
	gobCache, err := newGobCache(redisClient)
	if err != nil {
		return nil, fmt.Errorf("create live draft cache: %w", err)
	}
	yahooLimiter, err := newYahooDraftRateLimiter(redisClient)
	if err != nil {
		return nil, fmt.Errorf("create Yahoo rate limiter: %w", err)
	}
	repository := draftwatch.NewPGStore(pool)
	runner := draftwatch.Runner{
		Pool: pool, Store: repository,
		Source: draftwatch.NewYahooSource(newDefaultStorage(), gobCache, newYahooDownloader(redisClient, yahooLimiter)),
	}
	interval := time.Duration(viper.GetInt(config.FlagDraftPollInterval)) * time.Second
	watchOptions := draftwatch.WatchOptions{
		Interval:     interval,
		MaxBackoff:   time.Duration(viper.GetInt(config.FlagDraftMaxBackoff)) * time.Second,
		FinalTimeout: time.Duration(viper.GetInt(config.FlagDraftFinalTimeout)) * time.Second,
	}
	return draftboard.NewPGService(pool, rankings, runner,
		func() draftboard.WatchRunner { return runner }, watchOptions,
		draftboard.Options{StaleAfter: interval * draftBoardStalePollIntervals}), nil
}

func closeDraftBoard(service *draftboard.Service) {
	ctx, cancel := context.WithTimeout(context.Background(), apiShutdownTimeout)
	defer cancel()
	if err := service.Close(ctx); err != nil {
		log.Warn().Err(err).Msg("stop live draft watchers")
	}
}

// apiShutdownTimeout bounds graceful shutdown of the API server. Long enough
// for in-flight GraphQL queries and Maurice streaming responses to drain.
const apiShutdownTimeout = 30 * time.Second

// runHTTPServer starts srv (TLS or plain) in a goroutine and triggers a
// graceful shutdown when ctx is canceled. Returns nil on clean shutdown,
// otherwise the underlying ListenAndServe error.
func runHTTPServer(ctx context.Context, srv *http.Server, tlsEnabled bool, cert, key string) error {
	errCh := make(chan error, 1)
	go func() {
		var err error
		if tlsEnabled {
			err = srv.ListenAndServeTLS(cert, key)
		} else {
			err = srv.ListenAndServe()
		}
		if err == http.ErrServerClosed {
			err = nil
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), apiShutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return <-errCh
	}
}

// appSessions authenticates API requests with the instance's login provider.
type appSessions struct {
	// filter removes the other provider's headers from every request and
	// rejects a request carrying both (appuser.IgnoreForeignHeaders).
	filter func(http.Handler) http.Handler
	// resolve resolves the PuckDB user and session of GraphQL requests on
	// demand (appuser.Middleware).
	resolve func(http.Handler) http.Handler
	// require, set on a member instance only, refuses every request but
	// the probes' without a valid identity, before any handler
	// (appuser.RequireIdentity).
	require func(http.Handler) http.Handler
	// member is an instance serving people other than the owner: the
	// cloudflare login provider. It serves Maurice to its users and nothing
	// of the owner's (graph.MemberRootFields, no playground, introspection,
	// metrics or Yahoo login).
	member bool
}

// sessionsFor authenticates requests with provider, resolving users through
// store. The cloudflare provider makes a member instance: its gateway route
// is public, so the API is the gate for every request.
func sessionsFor(provider appuser.Provider, store appuser.Store, hasher *appuser.Hasher) appSessions {
	sessions := appSessions{
		filter:  appuser.IgnoreForeignHeaders(provider),
		resolve: appuser.Middleware(provider, store, hasher),
	}
	if provider.Name() == appuser.ProviderCloudflare {
		sessions.require = appuser.RequireIdentity(provider, pingPath)
		sessions.member = true
	}
	return sessions
}

// membersOf gives the reader of a store's instance members.
type membersOf func(store *appuser.PGStore) appuser.MemberLoader

// startAppSessions checks the instance and login provider, waits for the
// schema, then builds the app sessions, whose first members read needs
// app_members: a pod started before the worker's migration waits instead of
// failing on the missing table, and a configuration error fails before the
// wait.
func startAppSessions(ctx context.Context, pool *pgxpool.Pool) (appSessions, error) {
	login, err := appLoginFrom(viper.GetViper())
	if err != nil {
		return appSessions{}, err
	}
	if err := waitForSchema(ctx, viper.GetViper(), pool); err != nil {
		return appSessions{}, err
	}
	return buildAppSessions(ctx, pool, storedMembers, login)
}

// storedMembers reads the members from app_members.
func storedMembers(store *appuser.PGStore) appuser.MemberLoader { return store.Members }

// newAppSessions builds the configured login provider, with the instance's
// members (members, or the deprecated members file) applied, and the user
// and session resolution among the users of the configured instance.
func newAppSessions(ctx context.Context, pool *pgxpool.Pool, members membersOf) (appSessions, error) {
	login, err := appLoginFrom(viper.GetViper())
	if err != nil {
		return appSessions{}, err
	}
	return buildAppSessions(ctx, pool, members, login)
}

// appLogin is the configured instance and its login provider, read without
// touching the database.
type appLogin struct {
	instance string
	provider appuser.Provider
}

// appLoginFrom reads the required instance name and builds the login
// provider.
func appLoginFrom(v *viper.Viper) (appLogin, error) {
	instance := strings.TrimSpace(v.GetString(config.FlagInstance))
	if instance == "" {
		return appLogin{}, fmt.Errorf("--%s (PUCKDB_INSTANCE) is required: users and their conversations belong to one instance", config.FlagInstance)
	}
	provider, err := appuser.NewProvider(appAuthFrom(v))
	if err != nil {
		return appLogin{}, fmt.Errorf("--%s: %w", config.FlagAuthProvider, err)
	}
	return appLogin{instance: instance, provider: provider}, nil
}

// buildAppSessions builds the app sessions of login, reading the members.
func buildAppSessions(ctx context.Context, pool *pgxpool.Pool, members membersOf, login appLogin) (appSessions, error) {
	instance, provider := login.instance, login.provider
	store, err := appuser.NewPGStore(pool, instance, appuser.SessionIdleTimeout)
	if err != nil {
		return appSessions{}, err
	}
	directory, err := mauriceMemberDirectory(ctx, viper.GetViper(), members(store))
	if err != nil {
		return appSessions{}, err
	}
	provider = appuser.WithMembers(gateMembers(provider, store), directory)
	key := []byte(viper.GetString(config.FlagSessionHashKey))
	if len(key) == 0 {
		log.Warn().Str("flag", config.FlagSessionHashKey).
			Msg("no session hash key configured; using a random key, so PuckDB sessions restart with the process")
		if key, err = appuser.RandomHashKey(); err != nil {
			return appSessions{}, err
		}
	}
	hasher, err := appuser.NewHasher(key)
	if err != nil {
		return appSessions{}, err
	}
	log.Info().Str("instance", instance).Str("provider", provider.Name()).Int("members", directory.Current(ctx).Len()).Msg("login provider")
	return sessionsFor(provider, store, hasher), nil
}

// gateMembers makes a member instance (the cloudflare login provider) refuse
// every request of an identity that is no active member of the instance in
// app_members, read on each request, behind Cloudflare Access's own email
// list. The gate reads app_members even while the deprecated members file
// is given, since Access's list (`puckdb user access-list`) comes from it
// too. Other providers are returned unchanged.
func gateMembers(provider appuser.Provider, store *appuser.PGStore) appuser.Provider {
	if provider.Name() != appuser.ProviderCloudflare {
		return provider
	}
	return appuser.RequireActiveMember(provider, store)
}

// apiAuth is how the API server authenticates to Yahoo and authorizes
// admin and reporting GraphQL operations.
type apiAuth struct {
	yahoo     httpx.YahooAuth
	admin     graph.AdminAuth
	reporting graph.ReportingAuth
	// membersAdmin gates the members admin fields.
	membersAdmin graph.MembersAdminAuth
}

// validate refuses reporting or the members admin enabled where nothing
// could authorize them (see graph.ReportingAuth.Validate).
func (a apiAuth) validate() error {
	if err := a.reporting.Validate(); err != nil {
		return fmt.Errorf("--%s: %w", config.FlagMauriceReportingEnabled, err)
	}
	if err := a.membersAdmin.Validate(); err != nil {
		return fmt.Errorf("--%s: %w", config.FlagMauriceMembersAdminEnabled, err)
	}
	return nil
}

func setupAPIRouter(redisClient *redis.Client, resolver *graph.Resolver, sessions appSessions, auth apiAuth) *chi.Mux {
	r := chi.NewRouter()
	r.Use(metrics.HTTPMetricsMiddleware)
	r.Use(httpx.ChiLogger)
	// After the logger: Recoverer reports the panic on the request's log
	// entry and answers 500 instead of dropping the connection.
	r.Use(middleware.Recoverer)
	// Before HeaderContext: nothing downstream sees the other provider's
	// headers.
	r.Use(sessions.filter)
	if sessions.require != nil {
		// Every route below, and the not-found answer, needs an identity.
		r.Use(sessions.require)
	}
	r.Use(httpx.HeaderContext)

	r.Get(pingPath, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("pong"))
	})
	r.Get(buildPath, buildHandler)
	if !sessions.member {
		r.Handle(metricsPath, metrics.HandlerFor(metrics.APIRegistry))
	}
	r.Get("/", homeHandler)
	r.Mount(draftBoardPath, draftboardui.Handler(draftBoardPath))
	r.Mount(replayPath, replayui.Handler(replayPath))
	if resolver.Documentary != nil {
		r.With(sessions.resolve).Get(documentaryPath+"/api/leagues", documentaryui.LeaguesHandler(resolver.Documentary))
		r.With(sessions.resolve).Get(documentaryPath+"/api/story", documentaryui.StoryHandler(resolver.Documentary))
	}
	r.Mount(documentaryPath, documentaryui.Handler(documentaryPath))
	// GraphQL
	r.Route(graphQLPath, func(r chi.Router) {
		if !sessions.member {
			r.Get("/", playgroundHandler().ServeHTTP)
		}
		r.With(sessions.resolve).Post("/query", graphqlHandler(resolver, auth, sessions.member).ServeHTTP)
	})
	// Yahoo Oauth2: the grant every instance shares (in Redis), which only
	// the owner's instance may replace.
	if !sessions.member {
		r.Route("/yahoo", func(r chi.Router) {
			r.Get("/login", httpx.YahooLoginHandler(redisClient, auth.yahoo))
			r.Get("/authenticated", httpx.YahooAuthenticatedHandler(redisClient, auth.yahoo))
			r.Get("/landed", httpx.YahooLandedHandler)
		})
	}
	return r
}

func buildHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = fmt.Fprint(w, config.BuildNumber)
}

// graphqlHandler serves the schema; a member instance serves only
// graph.MemberRootFields, without introspection.
func graphqlHandler(resolver *graph.Resolver, auth apiAuth, member bool) http.Handler {
	server := handler.New(generated.NewExecutableSchema(generated.Config{
		Resolvers:  resolver,
		Directives: graph.NewDirectiveRoot(auth.admin, auth.reporting, auth.membersAdmin),
	}))
	server.AddTransport(transport.Options{})
	server.AddTransport(transport.GET{})
	server.AddTransport(transport.POST{})
	server.AddTransport(transport.MultipartForm{
		MaxUploadSize: MaxUploadSize,
		MaxMemory:     MaxMemory,
	})
	server.SetQueryCache(lru.New[*ast.QueryDocument](config.DefaultGraphQLQueryCacheSize))
	if member {
		server.Use(graph.NewRootFieldAllowlist(graph.MemberRootFields))
	} else {
		server.Use(extension.Introspection{})
	}
	server.Use(extension.AutomaticPersistedQuery{
		Cache: lru.New[string](config.DefaultGraphQLAPQCacheSize),
	})
	server.AroundResponses(aroundResponsesLogger)
	server.SetRecoverFunc(newGraphQLRecover(&log.Logger))
	return server
}

func playgroundHandler() http.Handler {
	return playground.Handler("GraphQL", graphQLPath+"/query")
}

const homeHTML = `<!DOCTYPE html>
<html>
<head>
    <title>PuckDB</title>
    <style>
        body { font-family: system-ui, sans-serif; max-width: 600px; margin: 50px auto; padding: 20px; }
    </style>
</head>
<body>
    <h1>PuckDB</h1>
    <ul>
        <li><a href="/yahoo/login">Yahoo Login</a></li>
        <li><a href="/draft/">Maurice live draft board</a></li>
        <li><a href="/replay/">Game replay</a></li>
		<li><a href="/documentary/">Fantasy season documentary</a></li>
        <li><a href="/graphql">GraphQL Console</a></li>
    </ul>
</body>
</html>`

func homeHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(homeHTML))
}

// initMaurice sets up the Maurice AI chat service.
// The pool is shared with the main API.
func initMaurice(_ context.Context, pool *pgxpool.Pool, yahooLeagues []int32, zones maurice.ZoneLookup,
	defaultZone *time.Location,
) (maurice.Service, func(), error) {
	effort, finalAnswerEffort, err := mauriceEfforts(viper.GetViper())
	if err != nil {
		return nil, nil, err
	}
	cfgPath := viper.GetString(config.FlagMauriceConfig)
	if cfgPath == "" {
		cfgPath = maurice.DefaultConfigPath()
	}
	mcpClient, err := maurice.BuildMCPClient(cfgPath)
	if err != nil {
		return nil, nil, fmt.Errorf("setup MCP: %w", err)
	}

	providerConfigs := llm.NewProviderConfigs(llm.ProviderConfigsInput{
		OllamaBaseURL:   viper.GetString(config.FlagOllamaBaseURL),
		AnthropicAPIKey: viper.GetString(config.FlagAnthropicAPIKey),
		OpenAIAPIKey:    viper.GetString(config.FlagOpenAIAPIKey),
	})

	entry, err := maurice.FindModel(mauriceModels, viper.GetString(config.FlagMauriceModel))
	if err != nil {
		mcpClient.Close()
		return nil, nil, fmt.Errorf("select model: %w", err)
	}

	cfg := providerConfigs[entry.Provider]
	llmClient := llm.NewClientForProvider(entry.Provider, cfg, entry.ID, llm.WithTimeout(maurice.CompletionTimeout))

	svc := maurice.NewService(llmClient, mcpClient, maurice.NewPgDB(pool), maurice.ServiceConfig{
		Provider:          entry.Provider.String(),
		Model:             entry.ID,
		MaxHistory:        viper.GetInt(config.FlagMauriceMaxHistory),
		MaxTokens:         viper.GetInt(config.FlagMauriceMaxTokens),
		MaxToolRounds:     viper.GetInt(config.FlagMauriceMaxToolRounds),
		Effort:            entry.RequestEffort(effort),
		FinalAnswerEffort: entry.RequestEffort(finalAnswerEffort),
		Teams:             newMauriceTeamLister(pool, yahooLeagues),
		Zones:             zones,
		DefaultLocation:   defaultZone,
	})

	cleanup := func() {
		if err := svc.Close(); err != nil {
			log.Warn().Err(err).Msg("maurice service close")
		}
		mcpClient.Close()
	}

	log.Info().
		Str("provider", entry.Provider.String()).
		Str("model", entry.ID).
		Str("effort", entry.RequestEffort(effort)).
		Str("final_answer_effort", entry.RequestEffort(finalAnswerEffort)).
		Msg("Maurice AI chat initialized")

	return svc, cleanup, nil
}

func aroundResponsesLogger(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
	req := graphql.GetOperationContext(ctx)
	log.Debug().Str("operation", req.OperationName).Msg("starting graphql operation")
	log.Trace().Msg(req.RawQuery)
	res := next(ctx)
	diff := time.Since(req.Stats.OperationStart)
	if len(res.Errors) > 0 {
		for _, e := range res.Errors {
			log.Error().Str("path", e.Path.String()).Str("duration", diff.String()).Msg(e.Message)
		}
	} else {
		log.Debug().Str("operation", req.OperationName).Str("duration", diff.String()).Msg("graphql operation successful")
	}
	return res
}

// newGraphQLRecover returns the resolver panic handler: gqlgen's default
// prints the panic and stack to stderr, this one logs them to logger with
// the operation and field path, and answers with the same generic error.
func newGraphQLRecover(logger *zerolog.Logger) graphql.RecoverFunc {
	return func(ctx context.Context, recovered any) error {
		event := logger.Error().
			Str("panic", fmt.Sprintf("%+v", recovered)).
			Str("stack", string(debug.Stack()))
		if graphql.HasOperationContext(ctx) {
			event = event.Str("operation", graphql.GetOperationContext(ctx).OperationName)
		}
		if field := graphql.GetFieldContext(ctx); field != nil {
			event = event.Str("path", field.Path().String())
		}
		event.Msg("Recovered panic in GraphQL resolver")
		return gqlerror.Errorf(graphQLInternalError)
	}
}
