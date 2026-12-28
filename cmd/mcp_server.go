package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/sperano/puckdb/internal/chemistry"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/curiosity"
	"github.com/sperano/puckdb/internal/database"
	"github.com/sperano/puckdb/internal/mcpserver"
	"github.com/sperano/puckdb/internal/news"
	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/similarity"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagealert"
	"github.com/sperano/puckdb/internal/xgpublish"

	mcpserversdk "github.com/mark3labs/mcp-go/server"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// mcpServerShutdownTimeout bounds graceful shutdown of the MCP HTTP server
// after the command context is canceled.
const mcpServerShutdownTimeout = 10 * time.Second

// mcpServerReadHeaderTimeout bounds how long newMCPHTTPServer's listener
// waits for a slow client to finish sending request headers.
const mcpServerReadHeaderTimeout = 10 * time.Second

// mcpServerIdleTimeout closes a keep-alive connection that sits idle between
// requests, instead of holding it open indefinitely. WriteTimeout is
// deliberately not set: it would cut off a streamed MCP response.
const mcpServerIdleTimeout = 2 * time.Minute

// mcpServerFlagGroups lists every flag group the mcp-server command
// exposes. Defined once and shared by InitFlags and BindFlags so the two
// can never drift.
var mcpServerFlagGroups = []*config.FlagGroup{
	&config.PostgresFlags,
	&config.SchemaWaitFlags,
	&config.MCPServerFlags,
	&config.DraftAPIFlags,
	&config.NewsSourcesFlags,
	&config.DataPathFlags,
}

// mcpTransport is the resolved transport selection for the MCP server.
type mcpTransport struct {
	Stdio bool
	Port  int
}

// Addr returns the HTTP listen address; meaningless when Stdio is set.
func (t mcpTransport) Addr() string {
	return fmt.Sprintf(":%d", t.Port)
}

// Validate rejects an HTTP transport without a usable port. viper coerces an
// unparsable PUCKDB_MCP_PORT to 0, which net.Listen would silently turn into
// an ephemeral port — the same failure shape the flag binding fix removed.
func (t mcpTransport) Validate() error {
	if !t.Stdio && t.Port <= 0 {
		return fmt.Errorf("invalid --%s %d: must be a positive port", config.FlagMCPPort, t.Port)
	}
	return nil
}

func cmdMCPServer() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp-server",
		Short: "Start the PuckDB MCP server",
		Long: "Serve curated read-only data tools via the Model Context Protocol (MCP).\n\n" +
			"--mcp-toolsets picks what one instance serves: nhl (public NHL data, the default), " +
			"yahoo (Yahoo fantasy league data), news (player news source coverage and events quoting third-party articles) " +
			"or a comma-separated combination such as nhl,yahoo. Run one instance per audience, " +
			"e.g. nhl on 8790 for every client and yahoo on another port for trusted ones. " +
			"--mcp-yahoo-leagues limits the yahoo toolset to the listed league keys.\n\n" +
			"The HTTP endpoint (not stdio, which has no network listener) requires authentication: " +
			"--mcp-api-keys-file names a YAML file mapping client names to bearer keys, and every " +
			"request must carry a matching \"Authorization: Bearer <key>\" header. " +
			"--mcp-allow-unauthenticated serves the endpoint with none instead. Exactly one of the " +
			"two should be set; with neither, every request is refused.",
		PreRunE: bindFlagsPreRunE(mcpServerFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			transport := resolveMCPTransport()
			if err := transport.Validate(); err != nil {
				return err
			}
			opts, err := resolveMCPOptions()
			if err != nil {
				return err
			}
			auth, err := resolveMCPAuthForTransport(transport)
			if err != nil {
				return err
			}
			return runMCPServer(cmd, transport, opts, auth)
		},
	}
	flags := cmd.Flags()
	config.InitFlags(flags, mcpServerFlagGroups...)
	config.InitLoggingFlags(flags, config.LogLevelInfo, config.DefaultLogFile)
	return cmd
}

// resolveMCPTransport reads the transport selection through viper so the
// flag default, PUCKDB_MCP_* environment variables and explicit CLI flags
// all follow the same precedence as every other command. It must run after
// the command's flags have been bound (PreRunE).
func resolveMCPTransport() mcpTransport {
	return mcpTransport{
		Stdio: viper.GetBool(config.FlagMCPStdio),
		Port:  viper.GetInt(config.FlagMCPPort),
	}
}

// resolveMCPOptions reads the toolset and Yahoo league selection through
// viper, like resolveMCPTransport. A league list without the yahoo toolset
// is only logged: a shared PUCKDB_MCP_YAHOO_LEAGUES must not stop an nhl
// instance from starting.
func resolveMCPOptions() (mcpserver.Options, error) {
	toolsets, err := mcpserver.ParseToolsets(viper.GetString(config.FlagMCPToolsets))
	if err != nil {
		return mcpserver.Options{}, fmt.Errorf("invalid --%s: %w", config.FlagMCPToolsets, err)
	}
	leagues, err := mcpserver.ParseLeagueKeys(viper.GetString(config.FlagMCPYahooLeagues))
	if err != nil {
		return mcpserver.Options{}, fmt.Errorf("invalid --%s: %w", config.FlagMCPYahooLeagues, err)
	}
	opts := mcpserver.Options{Toolsets: toolsets, YahooLeagues: leagues}
	if len(leagues) > 0 && !opts.HasToolset(mcpserver.ToolsetYahoo) {
		log.Warn().Strs("leagues", leagues).
			Msgf("--%s ignored: the %s toolset is not served", config.FlagMCPYahooLeagues, mcpserver.ToolsetYahoo)
	}
	return opts, nil
}

// mcpEndpointPath is the MCP server's HTTP path, matching mcp-go's own
// default. Set explicitly here because newMCPHTTPServer builds its own mux
// to insert the auth middleware, bypassing the SDK's default one.
const mcpEndpointPath = "/mcp"

// mcpAuth is the resolved authentication configuration for one mcp-server
// HTTP run: either Keys (possibly with no entries, which then refuses every
// request) or an explicit opt-out. Meaningless for the stdio transport.
type mcpAuth struct {
	Keys                 mcpserver.APIKeys
	AllowUnauthenticated bool
}

// resolveMCPAuthForTransport resolves the authentication selection for the
// HTTP transport only: the stdio transport has no network listener, so its
// --mcp-api-keys-file/--mcp-allow-unauthenticated validation (including the
// missing-flag warning) does not apply and must not run.
func resolveMCPAuthForTransport(transport mcpTransport) (mcpAuth, error) {
	if transport.Stdio {
		return mcpAuth{}, nil
	}
	return resolveMCPAuth()
}

// resolveMCPAuth reads the authentication selection through viper, like
// resolveMCPTransport. Exactly one of --mcp-api-keys-file and
// --mcp-allow-unauthenticated may be set; with neither, the HTTP endpoint
// still starts but refuses every request (APIKeys with no entries), so an
// operator notices misconfiguration without the whole command failing.
func resolveMCPAuth() (mcpAuth, error) {
	path := viper.GetString(config.FlagMCPAPIKeysFile)
	allow := viper.GetBool(config.FlagMCPAllowUnauthenticated)
	if path != "" && allow {
		return mcpAuth{}, fmt.Errorf("--%s and --%s are mutually exclusive", config.FlagMCPAPIKeysFile, config.FlagMCPAllowUnauthenticated)
	}
	if allow {
		return mcpAuth{AllowUnauthenticated: true}, nil
	}
	if path == "" {
		log.Warn().Msgf("no --%s configured: the MCP HTTP endpoint will refuse every request until one is set or --%s is passed",
			config.FlagMCPAPIKeysFile, config.FlagMCPAllowUnauthenticated)
		return mcpAuth{}, nil
	}
	keys, err := mcpserver.LoadAPIKeys(path)
	if err != nil {
		return mcpAuth{}, fmt.Errorf("invalid --%s: %w", config.FlagMCPAPIKeysFile, err)
	}
	return mcpAuth{Keys: keys}, nil
}

// newMCPHTTPServer builds the Streamable HTTP server for srv, wrapping its
// handler with mcpserver.RequireAPIKey unless auth explicitly opts out.
// Presetting the SDK's http.Server (mcpserversdk.WithStreamableHTTPServer)
// instead of calling Start's default mux construction lets serveMCPHTTP keep
// using the SDK's own Start/Shutdown lifecycle unchanged.
func newMCPHTTPServer(srv *mcpserversdk.MCPServer, auth mcpAuth) *mcpserversdk.StreamableHTTPServer {
	var httpSrv *mcpserversdk.StreamableHTTPServer
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpSrv.ServeHTTP(w, r)
	})
	if !auth.AllowUnauthenticated {
		handler = mcpserver.RequireAPIKey(auth.Keys, handler)
	}
	mux := http.NewServeMux()
	mux.Handle(mcpEndpointPath, handler)
	httpSrv = mcpserversdk.NewStreamableHTTPServer(srv,
		mcpserversdk.WithEndpointPath(mcpEndpointPath),
		mcpserversdk.WithStreamableHTTPServer(&http.Server{
			Handler:           mux,
			ReadHeaderTimeout: mcpServerReadHeaderTimeout,
			IdleTimeout:       mcpServerIdleTimeout,
		}),
	)
	return httpSrv
}

// mcpLeagueLister is what mcpserver.CheckLeagueKeys reads the imported
// leagues from; *sqlcdb.Queries satisfies it.
type mcpLeagueLister interface {
	GetAllYahooLeagues(ctx context.Context) ([]sqlcdb.YahooLeague, error)
}

// checkMCPLeagueKeys runs mcpserver.CheckLeagueKeys and names
// --mcp-yahoo-leagues only when a configured key is missing: a failed lookup
// (the database is down) is not the flag's fault.
func checkMCPLeagueKeys(ctx context.Context, leagues mcpLeagueLister, opts mcpserver.Options) error {
	err := mcpserver.CheckLeagueKeys(ctx, leagues, opts)
	if errors.Is(err, mcpserver.ErrLeagueKeysNotImported) {
		return fmt.Errorf("invalid --%s: %w", config.FlagMCPYahooLeagues, err)
	}
	return err
}

// startMCPQueries waits for the schema, then checks the configured leagues
// against it: a server started before the worker's migration waits instead
// of failing its first read.
func startMCPQueries(ctx context.Context, pool *pgxpool.Pool, opts mcpserver.Options) (*sqlcdb.Queries, error) {
	if err := waitForSchema(ctx, viper.GetViper(), pool); err != nil {
		return nil, err
	}
	queries := database.NewQueries(pool)
	if err := checkMCPLeagueKeys(ctx, queries, opts); err != nil {
		return nil, err
	}
	return queries, nil
}

func runMCPServer(cmd *cobra.Command, transport mcpTransport, opts mcpserver.Options, auth mcpAuth) error {
	ctx := cmd.Context()

	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()

	queries, err := startMCPQueries(ctx, pool, opts)
	if err != nil {
		return err
	}
	opts.Draft = newDraftService(pool)
	opts.WeeklyPlans = newWeeklyPlanner(queries, opts.Draft, pool, dataPathFrom(viper.GetViper()))
	forecasts := newForecastSource(queries, pool, dataPathFrom(viper.GetViper()))
	opts.Trades = newTradeComparer(forecasts)
	opts.MatchupScenarios = newMatchupScenarios(queries, forecasts)
	opts.PlayerFeatures = playerfeature.NewPGStore(pool)
	opts.UsageAlerts = usagealert.NewPGStore(pool)
	opts.Similarity = &similarity.Service{Source: similarity.NewPGSource(pool)}
	opts.Chemistry = &chemistry.Service{Source: chemistry.NewPGSource(pool)}
	opts.XG = xgpublish.NewPGStore(pool)
	opts.Curiosity = curiosity.NewPGStore(pool)
	if opts.HasToolset(mcpserver.ToolsetNews) {
		sources, err := news.LoadSources(viper.GetString(config.FlagNewsSourcesFile))
		if err != nil {
			return fmt.Errorf("load news sources: %w", err)
		}
		opts.NewsSources, err = news.EnabledSources(sources, nil)
		if err != nil {
			return fmt.Errorf("select enabled news sources: %w", err)
		}
	}
	srv, err := mcpserver.NewServer(queries, opts)
	if err != nil {
		return err
	}
	logEvent := func(e *zerolog.Event) *zerolog.Event {
		return e.Str("server", mcpserver.ServerName(opts.Toolsets)).Strs("yahoo_leagues", opts.YahooLeagues)
	}

	if transport.Stdio {
		logEvent(log.Info()).Msg("Starting PuckDB MCP server (stdio)")
		return mcpserversdk.ServeStdio(srv)
	}

	httpSrv := newMCPHTTPServer(srv, auth)
	logEvent(log.Info()).Int("port", transport.Port).
		Bool("allow_unauthenticated", auth.AllowUnauthenticated).Int("api_keys", auth.Keys.Len()).
		Msg("Starting PuckDB MCP server (HTTP)")
	return serveMCPHTTP(ctx, httpSrv, transport.Addr())
}

// serveMCPHTTP runs httpSrv until ctx is canceled, then shuts it down
// gracefully, bounded by mcpServerShutdownTimeout. Mirrors runHTTPServer:
// mcp-go's Start has no signal or context handling of its own (unlike
// ServeStdio, which installs its own SIGINT/SIGTERM handler), so without
// this the command would ignore the root signal context's cancellation.
func serveMCPHTTP(ctx context.Context, httpSrv *mcpserversdk.StreamableHTTPServer, addr string) error {
	errCh := make(chan error, 1)
	go func() {
		err := httpSrv.Start(addr)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), mcpServerShutdownTimeout)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		return <-errCh
	}
}
