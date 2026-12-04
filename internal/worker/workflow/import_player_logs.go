package workflow

import (
	"fmt"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/graph/model"
	worknhl "github.com/sperano/puckdb/internal/worker/nhl"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/workflow"
)

// Progress groups of ImportPlayerLogsWorkflow.
// The scan group counts seasons, the import group's bars count players (one
// bar per season, sized by its manifest).
const (
	GroupImportPlayerLogsScan   = 0
	GroupImportPlayerLogsImport = 1
)

// NewImportPlayerLogsProgressReport creates the initial progress structure
// for import player logs: the scan bar is sized once the seasons are known,
// the import bars once their manifests are.
func NewImportPlayerLogsProgressReport() *shared.ProgressReport {
	return &shared.ProgressReport{
		Groups: []shared.ProgressGroup{
			{Header: "Listing skaters from cached boxscores...", Bars: []shared.ProgressBar{{Label: "Seasons"}}},
			{Header: "Importing player logs...", Bars: []shared.ProgressBar{}},
		},
	}
}

// ImportPlayerLogsWorkflow imports player game logs from cached files into the database.
// It lists each season's skaters from the cached boxscores, then spawns one
// ImportSeasonPlayerLogsV2Workflow per season with that list: the season's
// bar and the child's own bar are both sized from it.
func ImportPlayerLogsWorkflow(ctx workflow.Context, input *model.SeasonsInput) error {
	_, err := runSeasonFanOut(ctx, input, SeasonFanOut{
		Report:  NewImportPlayerLogsProgressReport(),
		Prepare: planImportPlayerLogs,
	})
	return err
}

// planImportPlayerLogs runs the skater scan group and returns the import
// group's plan over the completed manifests: manifests[i] belongs to the
// selected season i, which sizes its bar and is its child's player list.
func planImportPlayerLogs(ctx workflow.Context, state SeasonFanOutState) (SeasonFanOutPlan, error) {
	manifests, err := collectSeasonSkaters(ctx, state.Tracker, state.Seasons, state.Concurrency)
	if err != nil {
		return SeasonFanOutPlan{}, err
	}
	return SeasonFanOutPlan{
		Group: SeasonGroupConfig{
			GroupIdx:      GroupImportPlayerLogsImport,
			Counter:       manifestCounter(state.Seasons, manifests),
			SourceKeyFunc: WorkflowIDImportSeasonPlayerLogs,
			GroupLabel:    "Imported player logs for",
			CountLabel:    "cache reads",
		},
		Start: func(ctx workflow.Context, season nhl.SeasonInfo, i int, _ bool) workflow.Future {
			return workflow.ExecuteChildWorkflow(
				shared.WithChildOptions(ctx, WorkflowIDImportSeasonPlayerLogs(season.ID.StartYear())),
				ImportSeasonPlayerLogsV2Workflow,
				seasonPlayerLogsInput(season, manifests[i]))
		},
	}, nil
}

// seasonPlayerLogsInput is the child input of a season and its manifest.
func seasonPlayerLogsInput(season nhl.SeasonInfo, m worknhl.SeasonSkaterManifest) ImportSeasonPlayerLogsInput {
	return ImportSeasonPlayerLogsInput{Season: season, PlayerIDs: m.PlayerIDs, PlayoffPlayerIDs: m.Playoffs.PlayerIDs}
}

// collectSeasonSkaters runs CollectSeasonSkaters for every season, at most
// concurrency at a time, advancing the scan bar per season; manifests[i] is
// seasons[i]'s. The scan group's completion message reports the schedules
// and boxscores the scan could not use.
func collectSeasonSkaters(ctx workflow.Context, tracker *shared.ReportTracker, seasons []nhl.SeasonInfo,
	concurrency int) ([]worknhl.SeasonSkaterManifest, error) {
	bar := shared.BarRef{Group: GroupImportPlayerLogsScan}
	tracker.ResizeBar(ctx, bar, len(seasons))
	tracker.StartGroup(ctx, GroupImportPlayerLogsScan)

	var ia *worknhl.ImportActivities
	manifests := make([]worknhl.SeasonSkaterManifest, len(seasons))
	err := tracker.RunWorkerPool(ctx, shared.PoolOptions{
		Total: len(seasons), Concurrency: concurrency,
		Progress: shared.SingleBar{Bar: bar},
		Start: func(activityCtx workflow.Context, i int) workflow.Future {
			return workflow.ExecuteActivity(activityCtx, ia.CollectSeasonSkaters, worknhl.CollectSeasonSkatersInput{
				Season:  seasons[i],
				EndDate: shared.EffectiveEndDate(ctx, seasons[i].StandingsEnd.Time),
			})
		},
		Handle: func(resultCtx workflow.Context, i int, f workflow.Future) error {
			if err := f.Get(resultCtx, &manifests[i]); err != nil {
				return fmt.Errorf("list skaters of %s: %w", seasons[i].Label(), err)
			}
			warnIncompleteManifest(resultCtx, seasons[i], manifests[i])
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	tracker.CompleteGroup(ctx, GroupImportPlayerLogsScan,
		scanSummary(manifests, tracker.GetElapsed(ctx, GroupImportPlayerLogsScan)))
	return manifests, nil
}

// warnIncompleteManifest logs a season whose scan skipped cached files.
func warnIncompleteManifest(ctx workflow.Context, season nhl.SeasonInfo, m worknhl.SeasonSkaterManifest) {
	if !m.Incomplete() {
		return
	}
	workflow.GetLogger(ctx).Warn("Skater list built from an incomplete cache",
		"season", season.Label(),
		"skaters", len(m.PlayerIDs),
		"unreadable_schedules", m.UnreadableSchedules,
		"missing_boxscores", m.MissingBoxscores,
		"unreadable_boxscores", m.UnreadableBoxscores,
		"playoff_skaters", len(m.Playoffs.PlayerIDs),
		"playoff_schedules_unreadable", m.Playoffs.UnreadableSchedules,
		"missing_playoff_boxscores", m.Playoffs.MissingBoxscores,
		"unreadable_playoff_boxscores", m.Playoffs.UnreadableBoxscores)
}

// scanSummary is the scan group's completion message: the skaters listed
// and, when any, the cached files the scan could not use. Boxscores count
// regular-season and playoff games together.
func scanSummary(manifests []worknhl.SeasonSkaterManifest, elapsed string) string {
	var skaters, playoffSkaters, schedules, missing, unreadable, playoffSchedules int
	for _, m := range manifests {
		skaters += len(m.PlayerIDs)
		playoffSkaters += len(m.Playoffs.PlayerIDs)
		schedules += m.UnreadableSchedules
		missing += m.MissingBoxscores + m.Playoffs.MissingBoxscores
		unreadable += m.UnreadableBoxscores + m.Playoffs.UnreadableBoxscores
		if m.Playoffs.UnreadableSchedules {
			playoffSchedules++
		}
	}
	msg := fmt.Sprintf("Listed %s", countNoun(skaters, "season skater", "season skaters"))
	if playoffSkaters > 0 {
		msg += fmt.Sprintf(" and %s", countNoun(playoffSkaters, "playoff skater", "playoff skaters"))
	}
	msg += fmt.Sprintf(" from %s in %s.", seasonCount(len(manifests)), elapsed)
	if schedules > 0 {
		msg += fmt.Sprintf(" %d unreadable schedules.", schedules)
	}
	if playoffSchedules > 0 {
		msg += fmt.Sprintf(" Club schedules unreadable for %s, no playoff skaters listed.", seasonCount(playoffSchedules))
	}
	if missing > 0 {
		msg += fmt.Sprintf(" %d boxscores not cached.", missing)
	}
	if unreadable > 0 {
		msg += fmt.Sprintf(" %d unreadable boxscores.", unreadable)
	}
	return msg
}

// manifestCounter sizes each season's import bar from its manifest, the
// logs its child imports.
func manifestCounter(seasons []nhl.SeasonInfo, manifests []worknhl.SeasonSkaterManifest) shared.SeasonCounterFunc {
	counts := make(map[nhl.Season]int, len(seasons))
	for i, s := range seasons {
		counts[s.ID] = seasonPlayerLogsInput(s, manifests[i]).LogCount()
	}
	return func(_ workflow.Context, season nhl.SeasonInfo) (int, error) {
		return counts[season.ID], nil
	}
}
