package workflow

import (
	"fmt"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/core"
	worknhl "github.com/sperano/puckdb/internal/worker/nhl"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/workflow"
)

// playerGameLogBatchSize is the number of player IDs processed per ImportPlayerGameLogsBatch activity.
const playerGameLogBatchSize = 50

// GroupImportPlayerLogs is the single progress group for ImportSeasonPlayerLogsV2Workflow.
const GroupImportPlayerLogs = 0

// NewImportSeasonPlayerLogsReport creates the progress report for a single
// season's player log import, logCount being the game logs it imports
// (ImportSeasonPlayerLogsInput.LogCount).
func NewImportSeasonPlayerLogsReport(season nhl.SeasonInfo, logCount int) *shared.ProgressReport {
	return &shared.ProgressReport{
		Total: logCount,
		Groups: []shared.ProgressGroup{
			{Header: fmt.Sprintf("Importing player logs for %s...", season.Label()), Bars: []shared.ProgressBar{{Total: logCount}}},
		},
	}
}

// ImportSeasonPlayerLogsInput is one season of ImportPlayerLogsWorkflow: the
// season and its skater manifest, the regular-season skaters
// (worknhl.SeasonSkaterManifest.PlayerIDs) and the playoff skaters
// (Playoffs.PlayerIDs), whose LogCount the parent sized the season's bar
// from.
type ImportSeasonPlayerLogsInput struct {
	Season           nhl.SeasonInfo `json:"season"`
	PlayerIDs        []int64        `json:"playerIDs"`
	PlayoffPlayerIDs []int64        `json:"playoffPlayerIDs,omitempty"`
}

// LogCount is the number of game logs the season imports: one
// regular-season log per player, one playoff log per playoff player.
func (in ImportSeasonPlayerLogsInput) LogCount() int {
	return len(in.PlayerIDs) + len(in.PlayoffPlayerIDs)
}

// ImportSeasonPlayerLogsV2Workflow imports the regular-season game log of
// every player in input.PlayerIDs and the playoff game log of every player in
// input.PlayoffPlayerIDs, each counted once on the season's bar, so the bar
// reaches exactly the total the parent gave it. Once regular-season logs
// were imported, it refreshes the season's player feature snapshot
// (power-play points are a feature) and its curiosity streaks, whose
// builds the import's input revision bump made stale; a failed refresh
// does not fail the import.
func ImportSeasonPlayerLogsV2Workflow(ctx workflow.Context, input ImportSeasonPlayerLogsInput) (core.OriginCounts, error) {
	season := input.Season
	workflow.GetLogger(ctx).Info("ImportSeasonPlayerLogsV2Workflow started",
		"start_year", season.ID.StartYear(),
		"players", len(input.PlayerIDs),
		"playoff_players", len(input.PlayoffPlayerIDs))

	dayConcurrency, err := shared.SnapshotConfigInt(ctx, nil, shared.DayConcurrencyParam, nil)
	if err != nil {
		return nil, err
	}
	ctx = workflow.WithActivityOptions(ctx, shared.DefaultActivityOptions())
	origins, err := importSeasonPlayerLogBatches(ctx, input, dayConcurrency)
	if err != nil {
		return nil, err
	}
	if len(input.PlayerIDs) > 0 {
		refreshPlayerFeatures(ctx, season.ID.ID())
		refreshCuriosityStreaks(ctx, season.ID.ID())
	}
	return origins, nil
}

// seasonLogBatches splits a season's regular-season and playoff players into
// batches of playerGameLogBatchSize: pool item i is a regular-season batch
// below regular.Count(), a playoff batch from there.
type seasonLogBatches struct {
	regular, playoffs shared.Batches[int64]
}

func newSeasonLogBatches(input ImportSeasonPlayerLogsInput) seasonLogBatches {
	return seasonLogBatches{
		regular:  shared.NewBatches(input.PlayerIDs, playerGameLogBatchSize),
		playoffs: shared.NewBatches(input.PlayoffPlayerIDs, playerGameLogBatchSize),
	}
}

func (b seasonLogBatches) count() int { return b.regular.Count() + b.playoffs.Count() }

// input is pool item i's ImportPlayerGameLogsBatch input.
func (b seasonLogBatches) input(season nhl.Season, i int) worknhl.ImportPlayerGameLogsBatchInput {
	if i < b.regular.Count() {
		return worknhl.ImportPlayerGameLogsBatchInput{Season: season, PlayerIDs: b.regular.Batch(i)}
	}
	return worknhl.ImportPlayerGameLogsBatchInput{
		Season: season, PlayerIDs: b.playoffs.Batch(i - b.regular.Count()), Playoffs: true,
	}
}

// importSeasonPlayerLogBatches imports the season's game logs in batches of
// playerGameLogBatchSize under a one-bar tracker sized input.LogCount().
func importSeasonPlayerLogBatches(ctx workflow.Context, input ImportSeasonPlayerLogsInput, concurrency int) (core.OriginCounts, error) {
	logger := workflow.GetLogger(ctx)
	season := input.Season
	logCount := input.LogCount()
	if logCount == 0 {
		logger.Info("No players found for season", "start_year", season.ID.StartYear())
		return nil, nil
	}

	batches := newSeasonLogBatches(input)
	tracker, err := shared.InitTracker(ctx, NewImportSeasonPlayerLogsReport(season, logCount))
	if err != nil {
		return nil, err
	}
	tracker.StartGroup(ctx, GroupImportPlayerLogs)

	logger.Info("Importing player game logs",
		"start_year", season.ID.StartYear(),
		"player_count", len(input.PlayerIDs),
		"playoff_player_count", len(input.PlayoffPlayerIDs),
		"batches", batches.count(),
		"concurrency", concurrency)

	var ia *worknhl.ImportActivities
	totals := seasonPlayerLogTotals{origins: core.OriginCounts{}}
	err = tracker.RunWorkerPool(ctx, shared.PoolOptions{
		Total: batches.count(), Concurrency: concurrency,
		Progress: shared.SingleBar{
			Bar:       shared.BarRef{Group: GroupImportPlayerLogs},
			Increment: func(i int) int { return len(batches.input(season.ID, i).PlayerIDs) },
		},
		Start: func(activityCtx workflow.Context, i int) workflow.Future {
			return workflow.ExecuteActivity(activityCtx, ia.ImportPlayerGameLogsBatch, batches.input(season.ID, i))
		},
		Handle: func(resultCtx workflow.Context, i int, f workflow.Future) error {
			var batchResult worknhl.ImportPlayerGameLogsBatchResult
			if err := f.Get(resultCtx, &batchResult); err != nil {
				return err
			}
			totals.add(batchResult, batches.input(season.ID, i).Playoffs)
			return nil
		},
	})
	if err != nil {
		return nil, err
	}

	tracker.CompleteGroup(ctx, GroupImportPlayerLogs,
		totals.summary(input, tracker.GetElapsed(ctx, GroupImportPlayerLogs)))
	totals.log(ctx, input)
	return totals.origins, nil
}

// logTypeTotals sums one game type's ImportPlayerGameLogsBatch results.
type logTypeTotals struct {
	imported   int
	withoutLog int
	unreadable int
}

// seasonPlayerLogTotals sums one season's ImportPlayerGameLogsBatch results,
// regular-season and playoff logs apart.
type seasonPlayerLogTotals struct {
	origins  core.OriginCounts
	regular  logTypeTotals
	playoffs logTypeTotals
}

func (t *seasonPlayerLogTotals) add(r worknhl.ImportPlayerGameLogsBatchResult, playoffs bool) {
	t.origins.Add(r.Origins)
	typed := &t.regular
	if playoffs {
		typed = &t.playoffs
	}
	typed.imported += r.PlayersProcessed
	typed.withoutLog += r.PlayersWithoutLog
	typed.unreadable += r.PlayersUnreadable
}

// log logs the season's totals.
func (t *seasonPlayerLogTotals) log(ctx workflow.Context, input ImportSeasonPlayerLogsInput) {
	workflow.GetLogger(ctx).Info("Imported season player logs",
		"start_year", input.Season.ID.StartYear(),
		"players", len(input.PlayerIDs),
		"imported", t.regular.imported,
		"without_log", t.regular.withoutLog,
		"unreadable", t.regular.unreadable,
		"playoff_players", len(input.PlayoffPlayerIDs),
		"playoff_imported", t.playoffs.imported,
		"playoff_without_log", t.playoffs.withoutLog,
		"playoff_unreadable", t.playoffs.unreadable)
}

// summary is the season group's completion message: how many of the
// players had a log imported, and why the others did not. Playoff logs are
// reported only for a season with playoff players.
func (t *seasonPlayerLogTotals) summary(input ImportSeasonPlayerLogsInput, elapsed string) string {
	msg := fmt.Sprintf("Imported game logs for %d of %d players", t.regular.imported, len(input.PlayerIDs))
	if n := len(input.PlayoffPlayerIDs); n > 0 {
		msg += fmt.Sprintf(" and playoff game logs for %d of %d playoff players", t.playoffs.imported, n)
	}
	msg += fmt.Sprintf(" in %s.", elapsed)
	if t.regular.withoutLog > 0 {
		msg += fmt.Sprintf(" %d had no cached log.", t.regular.withoutLog)
	}
	if t.regular.unreadable > 0 {
		msg += fmt.Sprintf(" %d logs were unreadable.", t.regular.unreadable)
	}
	if t.playoffs.withoutLog > 0 {
		msg += fmt.Sprintf(" %d had no cached playoff log.", t.playoffs.withoutLog)
	}
	if t.playoffs.unreadable > 0 {
		msg += fmt.Sprintf(" %d playoff logs were unreadable.", t.playoffs.unreadable)
	}
	return msg
}

// WorkflowIDImportSeasonPlayerLogs returns the workflow ID for a single season's player log import.
func WorkflowIDImportSeasonPlayerLogs(startYear int) string {
	return fmt.Sprintf("import-season-player-logs-%d", startYear)
}
