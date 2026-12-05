package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/core"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// syncFlagGroups lists every flag group the sync command exposes. Defined
// once and shared by InitFlags and BindFlags (in syncInit) so the two can
// never drift out of sync.
var syncFlagGroups = []*config.FlagGroup{
	&config.SeasonRangeFlags,
	&config.SeasonConcurrencyFlags,
	&config.SyncBehaviorFlags,
	&config.SpinnerFlags,
	&config.APIBasicAuthFlags,
}

var seasonBoundFlagNames = []string{
	config.FlagSeasonYear,
	config.FlagFromSeasonYear,
	config.FlagToSeasonYear,
}

func cmdSync() *cobra.Command {
	var cmd = &cobra.Command{
		Use:   "sync [steps...]",
		Short: "Sync data into the database",
		Long: `Trigger sync workflows via GraphQL API and monitor until completion.

With no arguments, all steps run. Specify step names to run only those steps.
Each step starts once the steps it needs (in brackets) succeeded, so
independent steps run at once; a step that is not selected passes on its own
prerequisites. A failed step skips only the steps that need it, and sync
exits non-zero.

Steps:
  init                       Initialize franchises, seasons, league structure
  yahoo-players              Fetch Yahoo! players
  fetch-seasons              Download NHL schedules, boxscores, Yahoo! fantasy
  extract-boxscore-players   Extract boxscore players to Redis [fetch-seasons]
  fetch-player-landings      Fetch player landing pages from NHL API [extract-boxscore-players]
  fetch-player-logs          Download player game logs [extract-boxscore-players]
  process-players            Process players (download + import)
                             [fetch-player-landings, yahoo-players, init]
  import-seasons             Import seasons into the database [process-players, fetch-seasons, init]
  import-player-logs         Import player game logs into the database [import-seasons, fetch-player-logs]
  fetch-edge-stats           Download Edge tracking data from NHL API [init]
  import-edge-stats          Import Edge tracking data into the database [process-players, fetch-edge-stats]
  refresh-news               Fetch player news and status sources, group reports into incidents
                             (--news-force ignores refresh schedules, --news-only picks sources)
  refresh-draft-rankings     Recompute draft ranking snapshots [import-player-logs, refresh-news]
  fetch-assets               Cache image assets (player photos, team logos, etc.) to disk
                             [process-players, import-seasons]

Groups (expand to multiple steps):
  seasons                    fetch-seasons + import-seasons
  players                    yahoo-players + all player steps + import-player-logs
  edge                       fetch-edge-stats + import-edge-stats
  draft                      refresh-news + refresh-draft-rankings`,
		ValidArgsFunction: func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
			// AllSyncSteps returns a copy, so appending cannot reach its list.
			completions := config.AllSyncSteps()
			for group := range config.SyncStepGroups {
				completions = append(completions, group)
			}
			return completions, cobra.ShellCompDirectiveNoFileComp
		},
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			logLevelChanged := cmd.Flags().Changed(config.FlagLogLevel)
			logFileChanged := cmd.Flags().Changed(config.FlagLogFile)
			return syncInit(cmd, logLevelChanged, logFileChanged)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := runSync(cmd, args); err != nil {
				_, _ = fmt.Fprintln(os.Stderr, err.Error())
				return err
			}
			return nil
		},
	}
	flags := cmd.PersistentFlags()
	config.InitFlags(flags, syncFlagGroups...)
	cmd.AddCommand(cmdSyncDraft())
	return cmd
}

func syncInit(cmd *cobra.Command, logLevelChanged, logFileChanged bool) error {
	flags := cmd.Flags()
	if err := config.BindLoggingFlags(flags); err != nil {
		return err
	}
	if err := config.APIServerAddrFlags.Bind(cmd.Root().PersistentFlags()); err != nil {
		return err
	}
	if err := config.BindFlags(flags, syncFlagGroups...); err != nil {
		return err
	}
	if err := BindFlags(cmd.PersistentFlags()); err != nil {
		return err
	}
	if err := BindFlags(cmd.Flags()); err != nil {
		return err
	}

	// Apply import-specific defaults before setting up logger
	if !logLevelChanged {
		viper.Set(config.FlagLogLevel, config.DefaultImportLogLevel)
	}
	if !logFileChanged {
		viper.Set(config.FlagLogFile, config.DefaultImportLogFile)
	}

	config.SetupLogger()
	config.SetLogLevel()
	config.LogIntro()
	return nil
}

func runSync(cmd *cobra.Command, args []string) error {
	start := time.Now()
	fmt.Printf("PuckDB Sync - %s\n", config.BuildNumber)
	if err := validateExplicitSeasonBounds(cmd); err != nil {
		return err
	}
	if err := applyCurrentSeason(cmd, currentSeasonStart); err != nil {
		return err
	}
	client, err := getGraphQLClient()
	if err != nil {
		return err
	}

	steps, err := config.ParseSyncSteps(args)
	if err != nil {
		return err
	}

	state := &syncState{client: client}
	out := cmd.OutOrStdout()

	if err := executeSync(cmd.Context(), out, state, func(ctx context.Context) []syncStep {
		return syncSteps(ctx, client)
	}, steps, defaultMonitorConfig()); err != nil {
		return err
	}

	fmt.Printf("✓ Sync completed in %s\n", core.FormatDuration(time.Since(start)))
	return nil
}

// executeSync runs the enabled steps of the graph steps builds (runSyncGraph)
// until they end or rootCtx is cancelled.
//
// Polling uses a context detached from rootCtx so that on the first
// SIGINT/SIGTERM — delivered as cancellation of the root signal context,
// see main.go and SignalContext — the workflow-cancel RPCs issued by
// state.cancel() complete before polling is released and executeSync
// returns. A second signal force-quits: SignalContext restores the default
// signal disposition after the first. Unlike worker, sync has no local
// signal handler — this behavior depends on main wiring SignalContext
// through ExecuteContext; executed without that wired root, a signal falls
// back to Go's default disposition and kills the process without canceling
// remote workflows.
func executeSync(rootCtx context.Context, out io.Writer, state *syncState,
	steps func(context.Context) []syncStep, enabled map[string]bool, monitor monitorConfig) error {
	ctx, cancel := context.WithCancel(context.WithoutCancel(rootCtx))
	defer cancel()

	go watchSyncCancel(ctx, rootCtx, state.cancel, cancel)

	return runSyncGraph(ctx, out, state, steps(ctx), enabled, monitor)
}

func validateExplicitSeasonBounds(cmd *cobra.Command) error {
	var fromSeason, toSeason int
	for _, name := range seasonBoundFlagNames {
		if !cmd.Flags().Changed(name) {
			continue
		}
		value, err := cmd.Flags().GetInt(name)
		if err != nil {
			return fmt.Errorf("read --%s: %w", name, err)
		}
		if value <= 0 {
			return fmt.Errorf("--%s must be greater than zero", name)
		}
		switch name {
		case config.FlagFromSeasonYear:
			fromSeason = value
		case config.FlagToSeasonYear:
			toSeason = value
		}
	}
	if fromSeason > 0 && toSeason > 0 && fromSeason > toSeason {
		return fmt.Errorf("invalid season range: --%s %d is after --%s %d",
			config.FlagFromSeasonYear, fromSeason, config.FlagToSeasonYear, toSeason)
	}
	return nil
}

// currentSeasonStart is the start year of the current NHL season (July
// rollover), what --current-season selects.
func currentSeasonStart() int { return nhl.Current().StartYear() }

// applyCurrentSeason selects the season current() returns as --season does,
// when --current-season is set. Combined with an explicit season bound it
// is an error, since one of the two would be ignored.
func applyCurrentSeason(cmd *cobra.Command, current func() int) error {
	if !viper.GetBool(config.FlagCurrentSeason) {
		return nil
	}
	for _, name := range seasonBoundFlagNames {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("--%s cannot be combined with --%s", config.FlagCurrentSeason, name)
		}
	}
	season := current()
	viper.Set(config.FlagSeasonYear, season)
	fmt.Fprintf(cmd.OutOrStdout(), "Current season: %s\n", nhl.SeasonInfo{ID: nhl.NewSeason(season)}.Label())
	return nil
}

// watchSyncCancel bridges root-context cancellation (first SIGINT/SIGTERM)
// to sync shutdown: it runs cancelWorkflows to completion, then release to
// unblock polling. If pollCtx ends first (normal completion), it returns
// without doing either, so the goroutine never leaks.
func watchSyncCancel(pollCtx, rootCtx context.Context, cancelWorkflows func(), release context.CancelFunc) {
	select {
	case <-pollCtx.Done():
		return
	case <-rootCtx.Done():
		cancelWorkflows()
		release()
	}
}

// workflowRunner encapsulates common workflow execution logic.
type workflowRunner struct {
	workflowType workflowType
	trigger      func() (bool, error)
	getStatus    statusFetcher
}

// newThemedSpinner creates a spinner with the user's configured color theme
// and starts it; on a writer that is not a terminal it writes plain
// progress lines instead (see SetPlain).
func newThemedSpinner(out io.Writer) *spinner {
	sp := newSpinner(out, "Starting...")
	if !isTerminal(out) {
		sp.SetPlain(config.DefaultPlainProgressInterval)
	}
	switch theme := viper.GetString(config.FlagTheme); theme {
	case "":
		// no theme
	case ThemeRandom:
		sp.SetRandomTheme()
	case ThemeRandomEach:
		sp.SetRandomLineThemes()
	default:
		sp.SetColorTheme(theme)
	}
	sp.Start()
	return sp
}

// run starts r's workflow (waiting first for a run already going) and
// monitors it to its end, each on a view slot returns.
func (r workflowRunner) run(ctx context.Context, slot func() progressView, state *syncState, c monitorConfig) error {
	defer state.clearActive(r.workflowType)

	wait := func(ctx context.Context) error { return r.waitForRun(ctx, slot(), c) }
	if err := r.start(ctx, state, wait); err != nil {
		if errors.Is(err, errSyncNotStarted) {
			return err
		}
		if ctx.Err() != nil || errors.Is(err, errSyncInterrupted) {
			return errSyncInterrupted
		}
		return fmt.Errorf("trigger workflow: %w", err)
	}

	if err := c.monitorWorkflow(ctx, slot(), r.getStatus, r.workflowType); err != nil {
		if ctx.Err() != nil {
			return errSyncInterrupted
		}
		return err
	}
	return nil
}

// syncState tracks the current workflow(s) for signal handling
type syncState struct {
	client     *GraphQLClient
	current    []workflowType
	canceling  bool // set by cancel: no workflow becomes active after it
	triggering int  // start mutations in flight (beginTrigger to endTrigger)
	mu         sync.Mutex
	triggered  *sync.Cond // signalled when triggering drops; lazily made under mu
}

// beginTrigger marks wt active, so that an interrupt cancels it, and its
// start mutation in flight, unless the interrupt already came: then it
// returns false and wt must not start. Every true return is followed by
// endTrigger once the mutation returned.
func (s *syncState) beginTrigger(wt workflowType) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.canceling {
		return false
	}
	s.current = append(s.current, wt)
	s.triggering++
	return true
}

// endTrigger ends the start mutation beginTrigger let through; wt stays
// active unless keepActive is false (the start was refused because another
// run is going, which an interrupt must leave alone). cancel waits for it,
// so a run whose start was in flight at the interrupt is cancelled too.
func (s *syncState) endTrigger(wt workflowType, keepActive bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.triggering--
	if !keepActive {
		s.removeActive(wt)
	}
	if s.triggered != nil {
		s.triggered.Broadcast()
	}
}

func (s *syncState) clearActive(wt workflowType) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeActive(wt)
}

// removeActive drops one wt from current; s.mu must be held.
func (s *syncState) removeActive(wt workflowType) {
	if i := slices.Index(s.current, wt); i >= 0 {
		s.current = slices.Delete(s.current, i, i+1)
	}
}

// interrupted reports whether cancel was called.
func (s *syncState) interrupted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canceling
}

// cancel cancels every active workflow and lets no other start. It first
// waits for the start mutations in flight: a cancel sent before the server
// created the run would find nothing and leave it running.
func (s *syncState) cancel() {
	s.mu.Lock()
	s.canceling = true
	if s.triggered == nil {
		s.triggered = sync.NewCond(&s.mu)
	}
	for s.triggering > 0 {
		s.triggered.Wait()
	}
	active := make([]workflowType, len(s.current))
	copy(active, s.current)
	s.mu.Unlock()

	if len(active) == 0 {
		return
	}

	cancelCtx, cancel := context.WithTimeout(context.Background(), config.DefaultCancelTimeout)
	defer cancel()

	type cancelInfo struct {
		name string
		fn   func(context.Context) (bool, error)
	}
	cancelers := map[workflowType]cancelInfo{
		workflowYahooPlayers:           {"fetchYahooPlayers", s.client.CancelFetchYahooPlayers},
		workflowInitialize:             {"initialize", s.client.CancelInitialize},
		workflowFetchSeasons:           {"fetchSeasons", s.client.CancelFetchSeasons},
		workflowExtractBoxscorePlayers: {"extractBoxscorePlayers", s.client.CancelExtractBoxscorePlayers},
		workflowFetchPlayerLandings:    {"fetchPlayerLandings", s.client.CancelFetchPlayerLandings},
		workflowFetchPlayerLogs:        {"fetchPlayerLogs", s.client.CancelFetchPlayerLogs},
		workflowProcessPlayers:         {"processPlayers", s.client.CancelProcessPlayers},
		workflowImportSeasons:          {"importSeasons", s.client.CancelImportSeasons},
		workflowImportPlayerLogs:       {"importPlayerLogs", s.client.CancelImportPlayerLogs},
		workflowFetchEdgeStats:         {"fetchEdgeStats", s.client.CancelFetchEdgeStats},
		workflowImportEdgeStats:        {"importEdgeStats", s.client.CancelImportEdgeStats},
		workflowFetchAssets:            {"fetchAssets", s.client.CancelFetchAssets},
		workflowRefreshNews:            {"refreshNews", s.client.CancelRefreshNews},
		workflowRefreshDraftRankings:   {"refreshDraftRankings", s.client.CancelRefreshDraftRankings},
	}

	for _, wt := range active {
		info, ok := cancelers[wt]
		if !ok {
			continue
		}
		fmt.Printf("\nCanceling %s workflow...\n", info.name)
		if _, err := info.fn(cancelCtx); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "Failed to cancel %s workflow: %v\n", info.name, err)
		}
	}
}
