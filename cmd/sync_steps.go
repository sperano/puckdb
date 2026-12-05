package cmd

import (
	"context"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/spf13/viper"
)

// buildSeasonsInput maps the sync command's season flags to the GraphQL
// SeasonsInput shared by every season-scoped workflow it starts.
func buildSeasonsInput() *model.SeasonsInput {
	input := &model.SeasonsInput{}

	start, end := config.GetSeasonRange()
	if start != 0 {
		input.StartSeason = &start
	}
	if end != 0 {
		input.EndSeason = &end
	}

	if concurrency := viper.GetInt(config.FlagSeasonConcurrency); concurrency > 0 {
		input.SeasonConcurrency = &concurrency
	}

	if viper.GetBool(config.FlagRefreshCurrentPlayerLogs) {
		refreshPlayerLogs := true
		input.RefreshCurrentPlayerLogs = &refreshPlayerLogs
	}
	if viper.GetBool(config.FlagRefreshCurrentEdge) {
		refreshEdge := true
		input.RefreshCurrentEdge = &refreshEdge
	}
	if viper.GetBool(config.FlagReimportDays) {
		reimportDays := true
		input.ReimportDays = &reimportDays
	}

	return input
}

// syncStep is one step of the sync dependency graph: its workflow and the
// steps it needs (deps, by name; each an earlier step of syncSteps).
type syncStep struct {
	name      string
	wt        workflowType
	label     string
	deps      []string
	trigger   func() (bool, error)
	getStatus statusFetcher
}

func (s syncStep) runner() workflowRunner {
	return workflowRunner{workflowType: s.wt, trigger: s.trigger, getStatus: s.getStatus}
}

// syncSteps returns every sync step in config.AllSyncSteps order, each
// with the steps it needs; runSyncGraph starts a step once they succeeded.
// The edges, from what each workflow reads:
//   - extract-boxscore-players reads the boxscores fetch-seasons cached;
//     fetch-player-landings and fetch-player-logs read the boxscore player
//     sets it leaves in Redis.
//   - process-players stores the players every NHL import references
//     (foreign keys), matches them to the Yahoo pool yahoo-players fetched,
//     and stores season totals referencing init's season_teams.
//   - import-seasons inserts rows referencing those players; import-player-logs
//     updates the rows import-seasons inserted, so the two never overlap.
//   - fetch-edge-stats lists clubs from init's season_teams; import-edge-stats
//     inserts rows referencing players.
//   - refresh-news reads only what earlier syncs left; the draft ranking
//     refresh uses the imported game logs and the news extracted.
//   - fetch-assets reads image URLs from players and from the Yahoo tables
//     import-seasons fills.
func syncSteps(ctx context.Context, client *GraphQLClient) []syncStep {
	return []syncStep{
		{config.StepInit, workflowInitialize, "initialization", nil,
			func() (bool, error) { return client.Initialize(ctx) },
			client.GetInitializeStatus},
		{config.StepYahooPlayers, workflowYahooPlayers, "Yahoo players fetch", nil,
			func() (bool, error) { return client.FetchYahooPlayers(ctx) },
			client.GetFetchYahooPlayersStatus},
		{config.StepFetchSeasons, workflowFetchSeasons, "seasons fetch", nil,
			func() (bool, error) { return client.FetchSeasons(ctx, buildSeasonsInput()) },
			client.GetFetchSeasonsStatus},
		{config.StepExtractBoxscorePlayers, workflowExtractBoxscorePlayers, "boxscore players extraction",
			[]string{config.StepFetchSeasons},
			func() (bool, error) { return client.ExtractBoxscorePlayers(ctx, buildSeasonsInput()) },
			client.GetExtractBoxscorePlayersStatus},
		{config.StepFetchPlayerLandings, workflowFetchPlayerLandings, "player landings fetch",
			[]string{config.StepExtractBoxscorePlayers},
			func() (bool, error) { return client.FetchPlayerLandings(ctx, nil) },
			client.GetFetchPlayerLandingsStatus},
		{config.StepFetchPlayerLogs, workflowFetchPlayerLogs, "player logs fetch",
			[]string{config.StepExtractBoxscorePlayers},
			func() (bool, error) { return client.FetchPlayerLogs(ctx, buildSeasonsInput()) },
			client.GetFetchPlayerLogsStatus},
		{config.StepProcessPlayers, workflowProcessPlayers, "players processing",
			[]string{config.StepFetchPlayerLandings, config.StepYahooPlayers, config.StepInit},
			func() (bool, error) { return client.ProcessPlayers(ctx, nil) },
			client.GetProcessPlayersStatus},
		{config.StepImportSeasons, workflowImportSeasons, "seasons import",
			[]string{config.StepProcessPlayers, config.StepFetchSeasons, config.StepInit},
			func() (bool, error) { return client.ImportSeasons(ctx, buildSeasonsInput()) },
			client.GetImportSeasonsStatus},
		{config.StepImportPlayerLogs, workflowImportPlayerLogs, "player logs import",
			[]string{config.StepImportSeasons, config.StepFetchPlayerLogs},
			func() (bool, error) { return client.ImportPlayerLogs(ctx, buildSeasonsInput()) },
			client.GetImportPlayerLogsStatus},
		{config.StepFetchEdgeStats, workflowFetchEdgeStats, "edge stats fetch",
			[]string{config.StepInit},
			func() (bool, error) { return client.FetchEdgeStats(ctx, buildSeasonsInput()) },
			client.GetFetchEdgeStatsStatus},
		{config.StepImportEdgeStats, workflowImportEdgeStats, "edge stats import",
			[]string{config.StepProcessPlayers, config.StepFetchEdgeStats},
			func() (bool, error) { return client.ImportEdgeStats(ctx, buildSeasonsInput()) },
			client.GetImportEdgeStatsStatus},
		{config.StepRefreshNews, workflowRefreshNews, "news refresh", nil,
			func() (bool, error) { return client.RefreshNews(ctx, buildRefreshNewsInput()) },
			client.GetRefreshNewsStatus},
		{config.StepRefreshDraftRankings, workflowRefreshDraftRankings, "draft rankings refresh",
			[]string{config.StepImportPlayerLogs, config.StepRefreshNews},
			func() (bool, error) {
				input, err := buildRefreshDraftRankingsInput()
				if err != nil {
					return false, err
				}
				return client.RefreshDraftRankings(ctx, input)
			},
			client.GetRefreshDraftRankingsStatus},
		{config.StepFetchAssets, workflowFetchAssets, "assets fetch",
			[]string{config.StepProcessPlayers, config.StepImportSeasons},
			func() (bool, error) { return client.FetchAssets(ctx, nil) },
			client.GetFetchAssetsStatus},
	}
}
