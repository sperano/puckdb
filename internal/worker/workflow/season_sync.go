package workflow

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/workflow"
)

const (
	seasonYearUnset = 0

	groupYahooMetadata  = 0
	groupNHLSeasons     = 1
	groupUpcomingSeason = 2
)

type seasonSyncMode int

const (
	seasonSyncFetch seasonSyncMode = iota
	seasonSyncImport
)

type seasonSyncConfig struct {
	Yahoo       shared.YahooSeasonsSnapshot `json:"yahoo"`
	Concurrency int                         `json:"concurrency"`
}

// ValidateSeasonsInput validates inclusive season bounds used by CLI and GraphQL syncs.
func ValidateSeasonsInput(input *model.SeasonsInput) error {
	if input == nil {
		return nil
	}
	if input.StartSeason != nil && *input.StartSeason <= seasonYearUnset {
		return fmt.Errorf("start season must be positive: %d", *input.StartSeason)
	}
	if input.EndSeason != nil && *input.EndSeason <= seasonYearUnset {
		return fmt.Errorf("end season must be positive: %d", *input.EndSeason)
	}
	if input.StartSeason != nil && input.EndSeason != nil && *input.StartSeason > *input.EndSeason {
		return fmt.Errorf("invalid season range %d-%d: start season is after end season",
			*input.StartSeason, *input.EndSeason)
	}
	return nil
}

func runSeasonSyncWorkflow(ctx workflow.Context, input *model.SeasonsInput, mode seasonSyncMode) error {
	input = normalizeSeasonsInput(input)
	if err := ValidateSeasonsInput(input); err != nil {
		return err
	}

	cfg, err := snapshotSeasonSyncConfig(ctx, input)
	if err != nil {
		return err
	}
	report := newSeasonSyncProgressReport(mode)
	tracker, err := shared.InitTracker(ctx, report)
	if err != nil {
		return err
	}
	ctx = workflow.WithActivityOptions(ctx, shared.DefaultActivityOptions())
	return executeSeasonSync(ctx, tracker, input, cfg, mode)
}

func executeSeasonSync(ctx workflow.Context, tracker *shared.ReportTracker, input *model.SeasonsInput,
	cfg seasonSyncConfig, mode seasonSyncMode) error {
	groups := seasonSyncGroups{
		tracker: tracker, input: input, yahooSeasons: selectYahooSeasons(cfg.Yahoo, input),
		concurrency: cfg.Concurrency, rangeLabel: formatSeasonRange(input), mode: mode,
		importOpts: ImportNHLSeasonOptions{ReimportDays: input.ReimportDays != nil && *input.ReimportDays},
	}
	runGroups := groups.runSerially
	if mode == seasonSyncFetch {
		runGroups = groups.runConcurrently
	}
	nhlCount, err := runGroups(ctx)
	if err != nil {
		return err
	}
	upcomingSeason, err := processUpcomingSeason(ctx, tracker, input, groups.rangeLabel, mode)
	if err != nil {
		return err
	}
	setSeasonSyncOutcome(ctx, tracker, groups.yahooSeasons, nhlCount, upcomingSeason, groups.rangeLabel)
	return nil
}

func snapshotSeasonSyncConfig(ctx workflow.Context, input *model.SeasonsInput) (seasonSyncConfig, error) {
	logger := workflow.GetLogger(ctx)
	cfg, err := shared.SnapshotConfig(ctx, func() seasonSyncConfig {
		return seasonSyncConfig{
			Yahoo:       loadYahooSeasons(),
			Concurrency: shared.ResolveConfigInt(logger, shared.SeasonConcurrencyParam, input.SeasonConcurrency),
		}
	})
	if err != nil {
		return cfg, err
	}
	if err := cfg.Yahoo.LoadError(); err != nil {
		return cfg, fmt.Errorf("load Yahoo seasons config: %w", err)
	}
	return cfg, nil
}

func selectYahooSeasons(snapshot shared.YahooSeasonsSnapshot, input *model.SeasonsInput) []YahooSeasonWorkflowInput {
	years := make([]int, 0, len(snapshot.Seasons))
	for year, season := range snapshot.Seasons {
		if len(season.Leagues) > 0 && seasonInRange(year, input) {
			years = append(years, year)
		}
	}
	sort.Ints(years)
	selected := make([]YahooSeasonWorkflowInput, 0, len(years))
	for _, year := range years {
		selected = append(selected, YahooSeasonWorkflowInput{StartYear: year, Season: snapshot.Seasons[year]})
	}
	return selected
}

func seasonInRange(year int, input *model.SeasonsInput) bool {
	if input.StartSeason != nil && year < *input.StartSeason {
		return false
	}
	return input.EndSeason == nil || year <= *input.EndSeason
}

// normalizeSeasonsInput maps an omitted input (the GraphQL argument is
// optional) to an empty one, meaning every season with the configured
// concurrency. Every workflow taking a *model.SeasonsInput calls it
// first: a nil dereference in workflow code panics the workflow task, which
// Temporal retries forever.
func normalizeSeasonsInput(input *model.SeasonsInput) *model.SeasonsInput {
	if input == nil {
		return &model.SeasonsInput{}
	}
	return input
}

func newSeasonSyncProgressReport(mode seasonSyncMode) *shared.ProgressReport {
	verb := seasonSyncVerb(mode)
	return &shared.ProgressReport{Groups: []shared.ProgressGroup{
		{Header: verb + " Yahoo season metadata...", Bars: []shared.ProgressBar{}},
		{Header: verb + " started NHL seasons...", Bars: []shared.ProgressBar{}},
		{Header: verb + " upcoming NHL season rosters...", Bars: []shared.ProgressBar{{}}},
	}}
}

func seasonSyncVerb(mode seasonSyncMode) string {
	if mode == seasonSyncImport {
		return "Importing"
	}
	return "Fetching"
}

func seasonSyncPastVerb(mode seasonSyncMode) string {
	if mode == seasonSyncImport {
		return "Imported"
	}
	return "Fetched"
}

func processYahooSeasonGroup(ctx workflow.Context, tracker *shared.ReportTracker, seasons []YahooSeasonWorkflowInput,
	concurrency int, rangeLabel string, mode seasonSyncMode) error {
	cleanupStaleYahooReports(ctx, seasons, mode)
	bars := addYahooSeasonBars(tracker, seasons, mode)
	tracker.StartGroup(ctx, groupYahooMetadata)
	if len(seasons) == 0 {
		tracker.CompleteGroup(ctx, groupYahooMetadata,
			fmt.Sprintf("Skipped Yahoo metadata: no configured Yahoo seasons match %s.", rangeLabel))
		return nil
	}
	results := make([]YahooSeasonSyncResult, len(seasons))
	err := tracker.RunWorkerPool(ctx, shared.PoolOptions{
		Total: len(bars), Concurrency: concurrency,
		Progress:      shared.BarsPerItem{Group: groupYahooMetadata, Ranges: bars},
		OnlyOnSuccess: true,
		Start: func(ctx workflow.Context, i int) workflow.Future {
			return startYahooSeasonChild(ctx, seasons[i], mode)
		},
		// Resizes the season's bars to the child's final totals; CompleteBars
		// runs after it, so they complete at those totals.
		Handle: func(ctx workflow.Context, i int, future workflow.Future) error {
			if err := future.Get(ctx, &results[i]); err != nil {
				return err
			}
			applyYahooLeagueTotals(tracker, bars[i], results[i].LeagueTotals)
			return nil
		},
	})
	if err != nil {
		tracker.SetMessage(ctx, fmt.Sprintf("Yahoo metadata partially completed for %s: %v", rangeLabel, err))
		return err
	}
	tracker.CompleteGroup(ctx, groupYahooMetadata, yahooCompletionMessage(mode, seasons, results,
		tracker.GetElapsed(ctx, groupYahooMetadata), rangeLabel))
	return nil
}

func yahooCompletionMessage(mode seasonSyncMode, seasons []YahooSeasonWorkflowInput, results []YahooSeasonSyncResult,
	elapsed, rangeLabel string) string {
	var unavailable []string
	for i, result := range results {
		for _, resourceName := range result.UnavailableResources {
			unavailable = append(unavailable, fmt.Sprintf("%s %s", seasonLabel(seasons[i].StartYear), resourceName))
		}
	}
	message := fmt.Sprintf("%s Yahoo metadata for %s in %s (%s).",
		seasonSyncPastVerb(mode), yahooSeasonsSummary(seasons, ""), elapsed, rangeLabel)
	if len(unavailable) > 0 {
		message += " Temporarily unavailable: " + strings.Join(unavailable, ", ") + "."
	}
	return message
}

// startYahooSeasonChild starts the season's Yahoo child under the workflow ID
// its parent bars read progress from (yahooSeasonSourceKey).
func startYahooSeasonChild(ctx workflow.Context, input YahooSeasonWorkflowInput, mode seasonSyncMode) workflow.ChildWorkflowFuture {
	ctx = shared.WithChildOptions(ctx, yahooSeasonSourceKey(mode)(input.StartYear))
	if mode == seasonSyncImport {
		return workflow.ExecuteChildWorkflow(ctx, ImportYahooSeasonWorkflow, input)
	}
	return workflow.ExecuteChildWorkflow(ctx, FetchYahooSeasonWorkflow, input)
}

func processNHLSeasonGroup(ctx workflow.Context, tracker *shared.ReportTracker, seasons []nhl.SeasonInfo,
	concurrency int, rangeLabel string, mode seasonSyncMode, importOpts ImportNHLSeasonOptions) error {
	if len(seasons) == 0 {
		tracker.StartGroup(ctx, groupNHLSeasons)
		tracker.CompleteGroup(ctx, groupNHLSeasons,
			fmt.Sprintf("Skipped NHL data: no started NHL seasons match %s.", rangeLabel))
		return nil
	}
	cfg := SeasonGroupConfig{
		GroupIdx: groupNHLSeasons, Counter: daysWithPlayoffTeamsCounter(),
		SourceKeyFunc: nhlSeasonSourceKey(mode), GroupLabel: seasonSyncPastVerb(mode),
		CountLabel: nhlSeasonCountLabel(mode), CompleteOnlyOnSuccess: true,
	}
	_, err := processSeasonGroup(ctx, tracker, seasons, concurrency, cfg,
		func(ctx workflow.Context, i int) workflow.Future {
			return startNHLSeasonChild(ctx, seasons[i], mode, importOpts)
		})
	if err != nil {
		tracker.SetMessage(ctx, fmt.Sprintf("NHL data partially completed for %s: %v", rangeLabel, err))
	}
	return err
}

// startNHLSeasonChild starts the season's NHL child under the workflow ID its
// parent bar reads progress from (nhlSeasonSourceKey).
func startNHLSeasonChild(ctx workflow.Context, season nhl.SeasonInfo, mode seasonSyncMode,
	importOpts ImportNHLSeasonOptions) workflow.ChildWorkflowFuture {
	ctx = shared.WithChildOptions(ctx, nhlSeasonSourceKey(mode)(season.ID.StartYear()))
	if mode == seasonSyncImport {
		return workflow.ExecuteChildWorkflow(ctx, ImportNHLSeasonWorkflow, season, importOpts)
	}
	return workflow.ExecuteChildWorkflow(ctx, FetchNHLSeasonWorkflow, season)
}

// nhlSeasonCountLabel names what the NHL season children count: import the
// daily schedule, game and Yahoo file reads of each day and each playoff
// game's boxscore (not NHL standings, club schedules, season rosters or club
// stats), fetch the
// schedule behind each unit of progress (daily and club schedules, cached or
// downloaded).
func nhlSeasonCountLabel(mode seasonSyncMode) string {
	if mode == seasonSyncImport {
		return "cache reads"
	}
	return "schedule reads"
}

// nhlSeasonSourceKey maps a start year to the NHL season child's workflow ID,
// which is also the key its parent bar reads progress from.
func nhlSeasonSourceKey(mode seasonSyncMode) shared.ProgressSourceKeyFunc {
	if mode == seasonSyncImport {
		return WorkflowIDImportNHLSeason
	}
	return WorkflowIDFetchNHLSeason
}

func setSeasonSyncOutcome(ctx workflow.Context, tracker *shared.ReportTracker, yahooSeasons []YahooSeasonWorkflowInput,
	nhlCount, upcomingSeason int, rangeLabel string) {
	tracker.SetMessage(ctx, seasonSyncOutcomeMessage(yahooSeasons, nhlCount, upcomingSeason, rangeLabel))
}

// seasonSyncOutcomeMessage is the season sync's final message: what it did
// for the selected range, or that nothing matched it.
func seasonSyncOutcomeMessage(yahooSeasons []YahooSeasonWorkflowInput, nhlCount, upcomingSeason int,
	rangeLabel string) string {
	if len(yahooSeasons) == 0 && nhlCount == 0 && upcomingSeason == seasonYearUnset {
		return fmt.Sprintf(
			"No work matched %s: no configured Yahoo season matches the range and no started NHL season matches the range.",
			rangeLabel)
	}
	message := fmt.Sprintf("Completed %s: %s, %s", rangeLabel,
		yahooSeasonsSummary(yahooSeasons, "Yahoo"), countNoun(nhlCount, "started NHL season", "started NHL seasons"))
	if upcomingSeason != seasonYearUnset {
		message += fmt.Sprintf(", upcoming NHL season %s rosters", seasonLabel(upcomingSeason))
	}
	return message + "."
}
