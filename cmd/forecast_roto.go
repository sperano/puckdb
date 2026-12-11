package cmd

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/rotoodds"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
)

// rotoCutoffHourUTC is the UTC hour of a backtest cutoff's clock: 08:00
// Pacific standard time (09:00 in daylight time), the same fantasy day.
const rotoCutoffHourUTC = 16

// forecastRotoFlagGroups and forecastRotoBacktestFlagGroups list every
// flag group of `forecast roto` and `forecast roto-backtest`.
var (
	forecastRotoFlagGroups = []*config.FlagGroup{
		&config.PostgresFlags, &config.DataPathFlags, &config.RotoOddsFlags, &config.RotoClockFlags,
	}
	forecastRotoBacktestFlagGroups = []*config.FlagGroup{
		&config.PostgresFlags, &config.DataPathFlags, &config.RotoOddsFlags, &config.RotoBacktestFlags,
	}
)

func cmdForecastRoto() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "roto",
		Short: "Simulate the rest of a rotisserie league's season",
		Long: `Simulate the rest of one Yahoo rotisserie league's season: every team's
season-to-date totals rebuilt from the imported daily rosters and box
scores under the games-played limits, plus the in-season forecast's draws
of the games each day's lineup starts to the season's end, ranked under the
exact roto rules (tied teams share their places' points, ratio categories
at Yahoo's displayed precision). Prints each team's distribution of final
roto points and rank, its expected points and leverage per category, its
games by position, coverage, warnings and assumptions as Markdown. Club
schedules come from --data-path when set (else imported days only). Reads
the database and the file cache only; recommends nothing.`,
		Args:    cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(forecastRotoFlagGroups...),
		RunE: func(cmd *cobra.Command, _ []string) error {
			request, err := rotoRequestFromFlags(time.Now(), currentSeasonStart)
			if err != nil {
				return err
			}
			return writeDraftReport(cmd.OutOrStdout(), viper.GetString(config.FlagRotoOutput), func(w io.Writer) error {
				return runForecastRoto(cmd.Context(), w, request, viper.GetString(config.FlagDataPath))
			})
		},
	}
	config.InitFlags(cmd.Flags(), forecastRotoFlagGroups...)
	return cmd
}

func cmdForecastRotoBacktest() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "roto-backtest",
		Short: "Score rotisserie rank forecasts against a completed season",
		Long: `Forecast a completed Yahoo rotisserie season's final standings at each
--roto-cutoffs day (16:00 UTC: 08:00 Pacific standard time, 09:00
daylight), as forecast roto would have then, and
score the rank distributions against the standings the season ended with
(rebuilt the same way): ranked probability score, expected-rank error and
Brier score of first place beside the current-standings and uniform
baselines, coverage of the central 50% and 80% rank intervals, and the
reliability of the "finish k-th or better" events. Markdown output.`,
		Args:    cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(forecastRotoBacktestFlagGroups...),
		RunE: func(cmd *cobra.Command, _ []string) error {
			request, err := rotoBacktestRequestFromFlags(time.Now(), currentSeasonStart)
			if err != nil {
				return err
			}
			return writeDraftReport(cmd.OutOrStdout(), viper.GetString(config.FlagRotoOutput), func(w io.Writer) error {
				return runForecastRotoBacktest(cmd.Context(), w, request, viper.GetString(config.FlagDataPath))
			})
		},
	}
	config.InitFlags(cmd.Flags(), forecastRotoBacktestFlagGroups...)
	return cmd
}

// rotoRequestFromFlags reads `forecast roto`'s flags; now is the clock
// without --roto-now, currentSeason the season without --roto-season.
func rotoRequestFromFlags(now time.Time, currentSeason func() int) (rotoodds.Request, error) {
	request, err := rotoBaseRequestFromFlags(currentSeason)
	if err != nil {
		return request, err
	}
	request.Now = now
	if raw := viper.GetString(config.FlagRotoNow); raw != "" {
		clock, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return request, fmt.Errorf("--%s must be RFC 3339, got %q", config.FlagRotoNow, raw)
		}
		request.Now = clock
	}
	return request, nil
}

// rotoBaseRequestFromFlags reads the flags both roto commands share.
func rotoBaseRequestFromFlags(currentSeason func() int) (rotoodds.Request, error) {
	request := rotoodds.Request{
		Season: viper.GetInt(config.FlagRotoSeason), LeagueID: viper.GetInt(config.FlagRotoLeague), Draws: viper.GetInt(config.FlagRotoDraws),
	}
	if request.LeagueID <= 0 {
		return request, fmt.Errorf("--%s is required", config.FlagRotoLeague)
	}
	switch {
	case request.Season < 0:
		return request, fmt.Errorf("--%s must not be negative, got %d", config.FlagRotoSeason, request.Season)
	case request.Season == 0:
		request.Season = currentSeason()
	}
	seed := viper.GetInt(config.FlagRotoSeed)
	if seed < 0 {
		return request, fmt.Errorf("--%s must not be negative, got %d", config.FlagRotoSeed, seed)
	}
	request.Seed = uint64(seed)
	switch maxGames := viper.GetInt(config.FlagRotoMaxGames); {
	case maxGames >= 0:
		request.MaxGamesPerSlot = &maxGames
	case maxGames != config.DefaultRotoMaxGames:
		return request, fmt.Errorf("--%s must be %d (the league's) or not negative, got %d", config.FlagRotoMaxGames, config.DefaultRotoMaxGames, maxGames)
	}
	return request, nil
}

// rotoBacktestRequestFromFlags reads `forecast roto-backtest`'s flags.
func rotoBacktestRequestFromFlags(now time.Time, currentSeason func() int) (rotoodds.BacktestRequest, error) {
	base, err := rotoBaseRequestFromFlags(currentSeason)
	if err != nil {
		return rotoodds.BacktestRequest{}, err
	}
	request := rotoodds.BacktestRequest{Season: base.Season, LeagueID: base.LeagueID, Now: now,
		MaxGamesPerSlot: base.MaxGamesPerSlot, Draws: base.Draws, Seed: base.Seed}
	raw := viper.GetString(config.FlagRotoCutoffs)
	if strings.TrimSpace(raw) == "" {
		return request, fmt.Errorf("--%s is required", config.FlagRotoCutoffs)
	}
	for _, field := range strings.Split(raw, ",") {
		day, err := time.Parse(forecastDateLayout, strings.TrimSpace(field))
		if err != nil {
			return request, fmt.Errorf("--%s must list YYYY-MM-DD days, got %q", config.FlagRotoCutoffs, field)
		}
		request.Clocks = append(request.Clocks, day.Add(rotoCutoffHourUTC*time.Hour))
	}
	return request, nil
}

func rotoService(ctx context.Context, dataPath string) (rotoodds.Service, func(), error) {
	pool, err := openPGXPool(ctx)
	if err != nil {
		return rotoodds.Service{}, nil, fmt.Errorf("open database pool: %w", err)
	}
	service := rotoodds.Service{
		Queries: sqlcdb.New(pool), Forecasts: forecast.NewPGStore(pool), Projection: projection.DefaultConfig(),
	}
	if dataPath != "" {
		service.Schedules = planner.CachedSchedules{Storage: store.NewDefaultStorage(dataPath)}
	}
	return service, pool.Close, nil
}

func runForecastRoto(ctx context.Context, w io.Writer, request rotoodds.Request, dataPath string) error {
	service, closePool, err := rotoService(ctx, dataPath)
	if err != nil {
		return err
	}
	defer closePool()
	report, err := service.Standings(ctx, request)
	if err != nil {
		return err
	}
	return rotoodds.RenderMarkdown(w, report)
}

func runForecastRotoBacktest(ctx context.Context, w io.Writer, request rotoodds.BacktestRequest, dataPath string) error {
	service, closePool, err := rotoService(ctx, dataPath)
	if err != nil {
		return err
	}
	defer closePool()
	report, err := service.Backtest(ctx, request)
	if err != nil {
		return err
	}
	return rotoodds.RenderBacktestMarkdown(w, report)
}
