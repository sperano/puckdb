package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/metrics"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/temporal"
	"github.com/sperano/puckdb/internal/worker/admin"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/worker"
)

// Worker queue type values accepted by the --worker-queue flag (config.FlagWorkerQueue).
// These select which Temporal task queue (temporal.QueueTasks / temporal.QueueAdmin /
// shared.TaskQueueSim) the worker polls, and are distinct from those queue name constants.
const (
	workerQueueTypeTasks = "tasks"
	workerQueueTypeAdmin = "admin"
	// workerQueueTypeSim polls only the claude-code simulation turns; only
	// a worker with the claude CLI (and CLAUDE_CODE_OAUTH_TOKEN) runs it.
	workerQueueTypeSim = "sim"
)

// workerFlagGroups lists every flag group the worker command exposes.
// Defined once and shared by InitFlags (registration) and BindFlags
// (viper binding in PreRunE) so the two can never drift out of sync.
var workerFlagGroups = []*config.FlagGroup{
	&config.YahooOAuth2Flags,
	&config.YahooSeasonsFlags,
	&config.DataPathFlags,
	&config.RedisFlags,
	&config.PostgresFlags,
	&config.TemporalFlags,
	&config.TemporalRetryFlags,
	&config.WorkerPortFlags,
	&config.DownloadConcurrencyFlags,
	&config.YahooPlayerFlags,
	&config.GobCacheFlags,
	&config.YahooRateLimitFlags,
	&config.WorkerConcurrencyFlags,
	&config.PlayerLandingFlags,
	&config.ProcessPlayersFlags,
	&config.PlayerLogsFlags,
	&config.AssetFlags,
	&config.MauriceFlags,
	&config.NewsSourcesFlags,
	&config.NewsWorkerFlags,
	&config.NewsExtractModelFlags,
	&config.NewsExtractWorkerFlags,
	&config.DraftWorkerFlags,
}

func cmdWorker() *cobra.Command {
	var cmd = &cobra.Command{
		Use:     "worker",
		Short:   "Start Temporal worker",
		Long:    `Start the Temporal worker to process import workflows`,
		PreRunE: bindFlagsPreRunE(workerFlagGroups...),
		RunE:    runWorker,
	}
	flags := cmd.Flags()
	config.InitFlags(flags, workerFlagGroups...)
	return cmd
}

func runWorker(cmd *cobra.Command, _ []string) error {
	config.LogFlagValues()

	queueType := viper.GetString(config.FlagWorkerQueue)
	queueName, err := workerQueueName(queueType)
	if err != nil {
		return err
	}
	opts, err := workerOptions()
	if err != nil {
		return err
	}
	errCh := make(chan error, workerErrChCap(queueType))

	// Wire SIGINT/SIGTERM into a context so the non-Temporal resources
	// (metrics HTTP server, database pool construction) observe
	// shutdown. main() now delivers SIGINT/SIGTERM as cancellation of
	// cmd.Context() via ExecuteContext (see SignalContext); the local
	// NotifyContext here is kept so this command stays signal-correct
	// when executed without the wired root (tests, embedding), and it
	// composes harmlessly with the root's signal context otherwise.
	// The Temporal workers still drain via their own
	// worker.InterruptCh() below, which fires on the same signals, so
	// both shutdown paths agree.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startWorkerMetricsServer(ctx, queueType, errCh)

	pool, closePool, err := openWorkerPool(ctx)
	if err != nil {
		return err
	}
	defer closePool()

	// Create shared Redis client for activities
	redisClient := newRedisClient()
	defer closeOrWarn(redisClient, "redis client")

	tclient, closeTemporal, err := newWorkerTemporalClient()
	if err != nil {
		return err
	}
	defer closeTemporal()

	w := worker.New(tclient, queueName, opts)

	switch queueType {
	case workerQueueTypeAdmin:
		registerAdminQueue(w, pool, redisClient)
	case workerQueueTypeSim:
		registerSimQueueActivities(w, pool, sqlcdb.New(pool))
	default:
		if err := startTasksQueue(ctx, tclient, w, opts, pool, redisClient, errCh); err != nil {
			return err
		}
	}

	go func() {
		errCh <- w.Run(worker.InterruptCh())
	}()
	return <-errCh
}

// workerQueueName maps a --worker-queue value to the Temporal task queue the
// worker polls.
func workerQueueName(queueType string) (string, error) {
	switch queueType {
	case workerQueueTypeTasks:
		return temporal.QueueTasks, nil
	case workerQueueTypeAdmin:
		return temporal.QueueAdmin, nil
	case workerQueueTypeSim:
		return shared.TaskQueueSim, nil
	default:
		return "", fmt.Errorf("invalid queue type %q: must be %q, %q or %q",
			queueType, workerQueueTypeTasks, workerQueueTypeAdmin, workerQueueTypeSim)
	}
}

// workerErrChCap sizes the channel that receives the first fatal error from
// any goroutine (metrics server, main Temporal worker, asset worker if in
// tasks mode). Whichever dies first terminates the command, so a port-bind
// failure in the metrics server doesn't leave a worker running behind a dead
// /metrics and /health. Capacity must match goroutine count up front;
// reassignment after spawning the metrics goroutine would orphan its error
// channel.
func workerErrChCap(queueType string) int {
	const (
		errChCapAdmin = 2 // metrics + main worker (admin or sim queue)
		errChCapTasks = 3 // metrics + main worker + asset worker
	)
	if queueType == workerQueueTypeTasks {
		return errChCapTasks
	}
	return errChCapAdmin
}

// startWorkerMetricsServer starts the metrics HTTP server. Its health check
// verifies the data mount only for queues that use it. ctx carries
// SIGINT/SIGTERM so the server drains in-flight requests on shutdown instead
// of being hard-killed.
func startWorkerMetricsServer(ctx context.Context, queueType string, errCh chan<- error) {
	metricsAddr := fmt.Sprintf(":%d", viper.GetInt(config.FlagWorkerPort))
	dataPath := viper.GetString(config.FlagDataPath)
	go func() {
		if err := metrics.StartWorkerServer(ctx, metricsAddr, dataPath, workerNeedsDataPath(queueType)); err != nil {
			errCh <- fmt.Errorf("metrics server: %w", err)
		}
	}()
}

// workerNeedsDataPath reports whether queueType runs activities backed by the
// mounted data filesystem. The sim worker only uses PostgreSQL and Temporal.
func workerNeedsDataPath(queueType string) bool {
	return queueType != workerQueueTypeSim
}

// openWorkerPool opens the database pool shared by activities and registers
// its metrics collector; the returned func unregisters the collector and
// closes the pool. ctx is used only for pool construction (pgx does not
// retain it for the pool lifetime), so signal cancellation never aborts
// in-flight activity queries, which carry their own Temporal activity
// contexts.
func openWorkerPool(ctx context.Context) (*pgxpool.Pool, func(), error) {
	pool, err := openPGXPool(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("open database pool: %w", err)
	}
	poolCollector := metrics.NewPGXPoolCollector(pool)
	if err := metrics.WorkerRegistry.Register(poolCollector); err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("register database pool metrics: %w", err)
	}
	return pool, func() {
		metrics.WorkerRegistry.Unregister(poolCollector)
		pool.Close()
	}, nil
}

// newWorkerTemporalClient connects to Temporal reporting the SDK's own
// metrics (schedule-to-start latency, task slot gauges, poll counts) on the
// same registry/endpoint as the puckdb_* worker metrics, so queueing on this
// worker's task queues is visible in Prometheus. The returned func closes the
// client, then the metrics reporter.
func newWorkerTemporalClient() (client.Client, func(), error) {
	metricsHandler, closeMetrics := temporal.NewMetricsHandler(metrics.WorkerRegistry)
	tclient, err := newTemporalClient(metricsHandler)
	if err != nil {
		closeOrWarn(closeMetrics, "temporal metrics handler")
		return nil, nil, err
	}
	return tclient, func() {
		tclient.Close()
		closeOrWarn(closeMetrics, "temporal metrics handler")
	}, nil
}

// workerOptions returns the poller and execution limits and the activity
// interceptors shared by the main and asset workers, or an error when a
// workflow task limit is one the SDK refuses (checkWorkflowTaskConcurrency).
func workerOptions() (worker.Options, error) {
	opts := worker.Options{
		Interceptors:                           workerInterceptors(),
		MaxConcurrentWorkflowTaskPollers:       viper.GetInt(config.FlagWorkerMaxWorkflowPollers),
		MaxConcurrentActivityTaskPollers:       viper.GetInt(config.FlagWorkerMaxActivityPollers),
		MaxConcurrentWorkflowTaskExecutionSize: viper.GetInt(config.FlagWorkerMaxWorkflowExecution),
		MaxConcurrentActivityExecutionSize:     viper.GetInt(config.FlagWorkerMaxActivityExecution),
	}
	if err := checkWorkflowTaskConcurrency(config.FlagWorkerMaxWorkflowPollers, opts.MaxConcurrentWorkflowTaskPollers); err != nil {
		return worker.Options{}, err
	}
	if err := checkWorkflowTaskConcurrency(config.FlagWorkerMaxWorkflowExecution, opts.MaxConcurrentWorkflowTaskExecutionSize); err != nil {
		return worker.Options{}, err
	}
	return opts, nil
}

// unsupportedWorkflowTaskConcurrency is the one workflow task poller or
// execution slot count the Temporal Go SDK refuses: with a single slot the
// worker would only ever poll its sticky queue, so worker.New panics.
const unsupportedWorkflowTaskConcurrency = 1

// checkWorkflowTaskConcurrency turns the SDK's worker.New panic on a workflow
// task poller or execution count of 1 into a startup error naming the flag
// and its environment variable. Zero or less keeps the SDK default.
func checkWorkflowTaskConcurrency(flag string, value int) error {
	if value != unsupportedWorkflowTaskConcurrency {
		return nil
	}
	return fmt.Errorf("--%s (%s) is %d: Temporal requires at least 2 (0 keeps the SDK default)",
		flag, config.EnvVarName(flag), value)
}

// workerInterceptors returns the activity interceptors of every worker queue
// (main, admin and asset), installed through workerOptions.
func workerInterceptors() []interceptor.WorkerInterceptor {
	return []interceptor.WorkerInterceptor{
		// Keeps an activity's progress in the heartbeats it sends
		// while waiting for the Yahoo rate limit.
		&shared.HeartbeatDetailsInterceptor{},
		// Ends an activity at its first attempt when no retry can succeed.
		&shared.FailureClassifierInterceptor{},
	}
}

// registerAdminQueue registers the lightweight admin operations, the only
// work of the admin queue.
func registerAdminQueue(w worker.Worker, pool *pgxpool.Pool, redisClient *redis.Client) {
	w.RegisterWorkflow(admin.DropDatabaseWorkflow)
	w.RegisterWorkflow(admin.MigrateDatabaseWorkflow)
	w.RegisterWorkflow(admin.ResetDatabaseWorkflow)
	w.RegisterWorkflow(admin.FlushRedisWorkflow)
	adminActivities := &admin.Activities{
		Pool: pool, Redis: redisClient, Conn: postgresConnFrom(viper.GetViper()),
	}
	w.RegisterActivity(adminActivities.DropDatabaseActivity)
	w.RegisterActivity(adminActivities.MigrateDatabaseActivity)
	w.RegisterActivity(adminActivities.FlushRedisActivity)
}

// startTasksQueue registers the main workloads on w and starts the asset
// worker, built with opts, whose error reaches errCh.
func startTasksQueue(ctx context.Context, tclient client.Client, w worker.Worker, opts worker.Options, pool *pgxpool.Pool, redisClient *redis.Client, errCh chan<- error) error {
	registerTasksWorkflows(w)
	if err := ensureNewsSchedule(ctx, tclient.ScheduleClient(), viper.GetInt(config.FlagNewsScheduleMinutes)); err != nil {
		return err
	}
	if err := registerTasksActivities(w, pool, redisClient); err != nil {
		return err
	}

	// Asset worker: separate task queue so asset downloads cannot
	// starve the main puckdb-tasks queue (architectural delta 4).
	aw := worker.New(tclient, shared.TaskQueueAssets, opts)
	registerAssetWorkflows(aw)
	registerAssetQueueActivities(aw, sqlcdb.New(pool), redisClient)

	go func() {
		errCh <- aw.Run(worker.InterruptCh())
	}()
	return nil
}
