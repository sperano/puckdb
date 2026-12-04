package workflow

import (
	"fmt"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/store"
	worknhl "github.com/sperano/puckdb/internal/worker/nhl"
	workplayer "github.com/sperano/puckdb/internal/worker/player"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/workflow"
)

// FetchSeasonPlayerLogsInput contains parameters for the child workflow.
type FetchSeasonPlayerLogsInput struct {
	Season         nhl.SeasonInfo
	RefreshCurrent bool // If true, overwrite cached files for this season (the latest season, or every season of an explicit range)
}

// GroupFetchSeasonPlayerLogs is the group index for per-season progress.
const GroupFetchSeasonPlayerLogs = 0

// fetchSeasonPlayerLogsConfig is the configuration FetchSeasonPlayerLogsWorkflow
// snapshots once at start: batch size and concurrency decide how many
// DownloadPlayerGameLogsBatch activities get scheduled, so neither may be
// re-read on replay.
type fetchSeasonPlayerLogsConfig struct {
	BatchSize   int `json:"batchSize"`
	Concurrency int `json:"concurrency"`
}

// loadFetchSeasonPlayerLogsConfig resolves the batch size and concurrency for
// FetchSeasonPlayerLogsWorkflow, matching the resolution used today (no input
// overrides for either value).
func loadFetchSeasonPlayerLogsConfig() fetchSeasonPlayerLogsConfig {
	return fetchSeasonPlayerLogsConfig{
		BatchSize:   shared.ResolveConfigInt(nil, shared.PlayerLogsBatchSizeParam, nil),
		Concurrency: shared.ResolveConfigInt(nil, shared.PlayerLogsConcurrencyParam, nil),
	}
}

// NewFetchSeasonPlayerLogsReport creates the progress report for a single season.
func NewFetchSeasonPlayerLogsReport(playerCount int) *shared.ProgressReport {
	return &shared.ProgressReport{
		Total: playerCount,
		Groups: []shared.ProgressGroup{
			{Header: "Fetching player game logs...", Bars: []shared.ProgressBar{{Label: "Players", Total: playerCount}}},
		},
	}
}

// FetchSeasonPlayerLogsWorkflow fetches player game logs for all players in a season.
// It uses cached extraction from Redis (populated by ExtractBoxscorePlayersWorkflow).
// Every player's regular-season log is fetched, and the playoff log of
// the players listed in the season's cached playoff boxscores
// (CollectPlayoffSkaters).
func FetchSeasonPlayerLogsWorkflow(ctx workflow.Context, input FetchSeasonPlayerLogsInput) error {
	logger := workflow.GetLogger(ctx)
	season := input.Season

	logger.Info("FetchSeasonPlayerLogsWorkflow started",
		"start_year", season.ID.StartYear(),
		"start_date", season.StandingsStart.Format(config.DateFormat),
		"end_date", season.StandingsEnd.Format(config.DateFormat),
		"refresh_current", input.RefreshCurrent)

	cfg, err := shared.SnapshotConfig(ctx, loadFetchSeasonPlayerLogsConfig)
	if err != nil {
		return err
	}

	ctx = workflow.WithActivityOptions(ctx, shared.DefaultActivityOptions())

	// Load players from Redis via PlayerActivities
	var playerAct *workplayer.Activities
	var players []store.BoxscorePlayer
	if err := workflow.ExecuteActivity(ctx, playerAct.LoadSeasonBoxscorePlayers, season.ID.StartYear()).Get(ctx, &players); err != nil {
		return err
	}

	playerCount := len(players)
	if playerCount == 0 {
		logger.Warn("No players found for season", "start_year", season.ID.StartYear())
		return nil
	}

	playoffs, err := collectPlayoffSkatersForFetch(ctx, season)
	if err != nil {
		return err
	}

	playerIDs := extractPlayerIDs(players)
	batchSize := cfg.BatchSize
	batches := shared.NewBatches(playerIDs, batchSize)
	concurrency := cfg.Concurrency

	// Set up ReportTracker
	tracker, err := shared.InitTracker(ctx, NewFetchSeasonPlayerLogsReport(playerCount))
	if err != nil {
		return err
	}
	tracker.StartGroup(ctx, GroupFetchSeasonPlayerLogs)

	logger.Info("Fetching player game logs",
		"start_year", season.ID.StartYear(),
		"player_count", playerCount,
		"batches", batches.Count(),
		"batch_size", batchSize,
		"concurrency", concurrency,
		"playoff_skaters", len(playoffs))

	startYear := season.ID.StartYear()
	refreshCurrent := input.RefreshCurrent

	err = tracker.RunWorkerPool(ctx, shared.PoolOptions{
		Total: batches.Count(), Concurrency: concurrency,
		Progress: batches.ItemProgress(shared.BarRef{Group: GroupFetchSeasonPlayerLogs}),
		Start: func(_ workflow.Context, batchIdx int) workflow.Future {
			batch := batches.Batch(batchIdx)
			activityInput := workplayer.DownloadPlayerGameLogsInput{
				PlayerIDs:        batch,
				PlayoffPlayerIDs: playoffMembers(batch, playoffs),
				StartSeason:      startYear,
				RefreshCurrent:   refreshCurrent,
				TotalPlayers:     playerCount,
			}
			return workflow.ExecuteActivity(ctx, playerAct.DownloadPlayerGameLogsBatch, activityInput)
		},
	})
	if err != nil {
		return err
	}

	tracker.CompleteGroup(ctx, GroupFetchSeasonPlayerLogs,
		fmt.Sprintf("Fetched player logs for %d players in %s.",
			playerCount, tracker.GetElapsed(ctx, GroupFetchSeasonPlayerLogs)))

	logger.Info("FetchSeasonPlayerLogsWorkflow completed",
		"start_year", season.ID.StartYear(),
		"players", playerCount)

	return nil
}

// collectPlayoffSkatersForFetch lists the season's playoff skaters, keyed
// by player ID, logging a scan that skipped cached files.
func collectPlayoffSkatersForFetch(ctx workflow.Context, season nhl.SeasonInfo) (map[int64]bool, error) {
	var ia *worknhl.ImportActivities
	var skaters worknhl.PlayoffSkaters
	input := worknhl.CollectPlayoffSkatersInput{StartYear: season.ID.StartYear()}
	if err := workflow.ExecuteActivity(ctx, ia.CollectPlayoffSkaters, input).Get(ctx, &skaters); err != nil {
		return nil, fmt.Errorf("list playoff skaters of %s: %w", season.Label(), err)
	}
	if skaters.Incomplete() {
		workflow.GetLogger(ctx).Warn("Playoff skater list built from an incomplete cache",
			"season", season.Label(),
			"playoff_skaters", len(skaters.PlayerIDs),
			"schedules_unreadable", skaters.UnreadableSchedules,
			"missing_boxscores", skaters.MissingBoxscores,
			"unreadable_boxscores", skaters.UnreadableBoxscores)
	}
	set := make(map[int64]bool, len(skaters.PlayerIDs))
	for _, id := range skaters.PlayerIDs {
		set[id] = true
	}
	return set, nil
}

// playoffMembers returns the players of batch in playoffs, in batch order.
func playoffMembers(batch []int64, playoffs map[int64]bool) []int64 {
	var members []int64
	for _, id := range batch {
		if playoffs[id] {
			members = append(members, id)
		}
	}
	return members
}

// extractPlayerIDs converts BoxscorePlayer slice to player ID slice.
func extractPlayerIDs(players []store.BoxscorePlayer) []int64 {
	ids := make([]int64, len(players))
	for i, p := range players {
		ids[i] = p.ID
	}
	return ids
}

// WorkflowIDFetchSeasonPlayerLogs returns the workflow ID for a single season's player logs fetch.
func WorkflowIDFetchSeasonPlayerLogs(startYear int) string {
	return fmt.Sprintf("fetch-season-player-logs-%d", startYear)
}
