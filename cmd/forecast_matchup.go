package cmd

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// forecastMatchupFlagGroups lists every flag group of `forecast matchup`.
var forecastMatchupFlagGroups = []*config.FlagGroup{
	&config.PostgresFlags,
	&config.DataPathFlags,
	&config.MatchupOddsFlags,
}

func cmdForecastMatchup() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "matchup",
		Short: "Simulate the rest of a team's head-to-head category week",
		Long: `Simulate the rest of one Yahoo team's current head-to-head category
matchup: the week-to-date totals rebuilt from the imported daily rosters and
box scores, plus the in-season forecast's draws of the games each day's
lineup starts, compared under the league's rules (ratio categories, ties at
Yahoo's displayed precision, the goalie minimum). Prints each category's and
the matchup's win, tie and loss probabilities, the categories still in play,
coverage, warnings and assumptions as Markdown. The matchup is the imported
one covering today, unless --odds-opponent and the week's dates name it.
Club schedules come from --data-path when set (else imported days only).
Reads the database and the file cache only; recommends nothing.`,
		Args:    cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(forecastMatchupFlagGroups...),
		RunE: func(cmd *cobra.Command, _ []string) error {
			request, err := matchupOddsRequestFromFlags(time.Now(), currentSeasonStart)
			if err != nil {
				return err
			}
			return writeDraftReport(cmd.OutOrStdout(), viper.GetString(config.FlagOddsOutput), func(w io.Writer) error {
				return runForecastMatchup(cmd.Context(), w, request, viper.GetString(config.FlagDataPath))
			})
		},
	}
	config.InitFlags(cmd.Flags(), forecastMatchupFlagGroups...)
	return cmd
}

// matchupOddsRequestFromFlags reads `forecast matchup`'s flags; now is the
// clock without --odds-now, currentSeason the season without --odds-season.
func matchupOddsRequestFromFlags(now time.Time, currentSeason func() int) (matchupodds.Request, error) {
	request := matchupodds.Request{
		Season: viper.GetInt(config.FlagOddsSeason), LeagueID: viper.GetInt(config.FlagOddsLeague),
		TeamID: viper.GetInt(config.FlagOddsTeam), Draws: viper.GetInt(config.FlagOddsDraws), Now: now,
	}
	if request.LeagueID <= 0 || request.TeamID <= 0 {
		return request, fmt.Errorf("--%s and --%s are required", config.FlagOddsLeague, config.FlagOddsTeam)
	}
	switch {
	case request.Season < 0:
		return request, fmt.Errorf("--%s must not be negative, got %d", config.FlagOddsSeason, request.Season)
	case request.Season == 0:
		request.Season = currentSeason()
	}
	seed := viper.GetInt(config.FlagOddsSeed)
	if seed < 0 {
		return request, fmt.Errorf("--%s must not be negative, got %d", config.FlagOddsSeed, seed)
	}
	request.Seed = uint64(seed)
	if raw := viper.GetString(config.FlagOddsNow); raw != "" {
		clock, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return request, fmt.Errorf("--%s must be RFC 3339, got %q", config.FlagOddsNow, raw)
		}
		request.Now = clock
	}
	week, err := matchupWeekFromFlags()
	request.Week = week
	return request, err
}

// matchupWeekFromFlags reads the hand-named matchup week: all three flags
// or none.
func matchupWeekFromFlags() (*matchupodds.Week, error) {
	opponent := viper.GetInt(config.FlagOddsOpponent)
	start, end := viper.GetString(config.FlagOddsWeekStart), viper.GetString(config.FlagOddsWeekEnd)
	if opponent == 0 && start == "" && end == "" {
		return nil, nil
	}
	if opponent <= 0 || start == "" || end == "" {
		return nil, fmt.Errorf("--%s, --%s and --%s go together", config.FlagOddsOpponent, config.FlagOddsWeekStart, config.FlagOddsWeekEnd)
	}
	week := &matchupodds.Week{OpponentTeamID: opponent}
	var err error
	if week.Start, err = time.Parse(time.DateOnly, start); err != nil {
		return nil, fmt.Errorf("--%s must be YYYY-MM-DD, got %q", config.FlagOddsWeekStart, start)
	}
	if week.End, err = time.Parse(time.DateOnly, end); err != nil {
		return nil, fmt.Errorf("--%s must be YYYY-MM-DD, got %q", config.FlagOddsWeekEnd, end)
	}
	return week, nil
}

func runForecastMatchup(ctx context.Context, w io.Writer, request matchupodds.Request, dataPath string) error {
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	service := matchupodds.Service{
		Queries: sqlcdb.New(pool), Forecasts: forecast.NewPGStore(pool), Projection: projection.DefaultConfig(),
	}
	if dataPath != "" {
		service.Schedules = planner.CachedSchedules{Storage: store.NewDefaultStorage(dataPath)}
	}
	report, err := service.Odds(ctx, request)
	if err != nil {
		return err
	}
	return matchupodds.RenderMarkdown(w, report)
}
