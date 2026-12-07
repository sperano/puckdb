package cmd

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// forecastEvalFlagGroups lists every flag group of `forecast eval`.
var forecastEvalFlagGroups = []*config.FlagGroup{
	&config.PostgresFlags,
	&config.ForecastEvalFlags,
}

// forecastDateLayout is the layout of the cutoff flags.
const forecastDateLayout = time.DateOnly

func cmdForecast() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "forecast",
		Short: "In-season joint outcome forecasts",
	}
	cmd.AddCommand(cmdForecastEval())
	return cmd
}

func cmdForecastEval() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "Score in-season forecasts on temporal holdouts of a past season",
		Long: `Score internal/forecast on temporal holdouts of one completed season:
at each cutoff, forecast every player's next window of games from the
preseason projection and the games before the cutoff, then score the
forecast, its variant without the shared club environment, and the pace
and preseason baselines against the window's box scores (MAE, CRPS,
interval coverage, PIT calibration), per player and per club total.
Prints a Markdown report. Reads the database only.`,
		Args:    cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(forecastEvalFlagGroups...),
		RunE: func(cmd *cobra.Command, _ []string) error {
			request, err := forecastEvalRequestFromFlags()
			if err != nil {
				return err
			}
			return writeDraftReport(cmd.OutOrStdout(), viper.GetString(config.FlagForecastOutput), func(w io.Writer) error {
				return runForecastEval(cmd.Context(), w, request)
			})
		},
	}
	config.InitFlags(cmd.Flags(), forecastEvalFlagGroups...)
	return cmd
}

// forecastEvalRequest is a parsed `forecast eval` invocation; zero cutoffs
// take their season-relative defaults.
type forecastEvalRequest struct {
	season      int
	firstCutoff time.Time
	lastCutoff  time.Time
	stepDays    int
	windowDays  int
	activeDays  int
	config      forecast.Config
}

func forecastEvalRequestFromFlags() (forecastEvalRequest, error) {
	request := forecastEvalRequest{
		season:     viper.GetInt(config.FlagForecastSeason),
		stepDays:   viper.GetInt(config.FlagForecastStepDays),
		windowDays: viper.GetInt(config.FlagForecastWindowDays),
		activeDays: viper.GetInt(config.FlagForecastActiveDays),
		config:     forecast.DefaultConfig(),
	}
	if request.season <= 0 {
		return request, fmt.Errorf("--%s is required", config.FlagForecastSeason)
	}
	for _, f := range []struct {
		flag  string
		value int
	}{
		{config.FlagForecastStepDays, request.stepDays},
		{config.FlagForecastWindowDays, request.windowDays},
		{config.FlagForecastActiveDays, request.activeDays},
	} {
		if f.value <= 0 {
			return request, fmt.Errorf("--%s must be positive, got %d", f.flag, f.value)
		}
	}
	seed := viper.GetInt(config.FlagForecastSeed)
	if seed < 0 {
		return request, fmt.Errorf("--%s must not be negative, got %d", config.FlagForecastSeed, seed)
	}
	request.config.Seed = uint64(seed)
	request.config.Draws = viper.GetInt(config.FlagForecastDraws)
	request.config.TeamGameShape = viper.GetFloat64(config.FlagForecastTeamGameShape)
	request.config.PlayerGameShape = viper.GetFloat64(config.FlagForecastPlayerGameShape)
	if err := request.config.Validate(); err != nil {
		return request, err
	}
	var err error
	if request.firstCutoff, err = optionalForecastDate(config.FlagForecastFirstCutoff); err != nil {
		return request, err
	}
	request.lastCutoff, err = optionalForecastDate(config.FlagForecastLastCutoff)
	return request, err
}

func optionalForecastDate(flag string) (time.Time, error) {
	raw := viper.GetString(flag)
	if raw == "" {
		return time.Time{}, nil
	}
	date, err := time.Parse(forecastDateLayout, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("--%s must be YYYY-MM-DD, got %q", flag, raw)
	}
	return date, nil
}

// seasonID turns a season start year into the NHL season ID (2024 →
// 20242025).
func seasonID(startYear int) int {
	return startYear*10000 + startYear + 1
}

func runForecastEval(ctx context.Context, w io.Writer, request forecastEvalRequest) error {
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	season := seasonID(request.season)
	row, err := sqlcdb.New(pool).GetSeason(ctx, int32(season))
	if err != nil {
		return fmt.Errorf("load season %d: %w", season, err)
	}
	cutoffs := request.cutoffs(row.StandingsStart.Time, row.StandingsEnd.Time)
	if len(cutoffs) == 0 {
		return fmt.Errorf("no cutoff between the first and last cutoff dates")
	}
	store := forecast.NewPGStore(pool)
	prior, err := store.LoadPrior(ctx, projection.DefaultConfig(), season)
	if err != nil {
		return fmt.Errorf("preseason projection: %w", err)
	}
	data, err := store.LoadSeason(ctx, season)
	if err != nil {
		return err
	}
	cases := make([]forecast.HoldoutCase, 0, len(cutoffs))
	for _, cutoff := range cutoffs {
		cases = append(cases, data.Holdout(prior, cutoff, request.windowDays))
	}
	report, err := forecast.Evaluate(request.config, request.activeDays, cases)
	if err != nil {
		return err
	}
	title := fmt.Sprintf("In-season forecast evaluation, %d-%d", request.season, request.season+1)
	return forecast.RenderMarkdown(w, title, report)
}

// cutoffs resolves the request's cutoffs within a season starting at start
// and ending at end: by default from DefaultForecastFirstCutoffDays after
// start to the last day a full window ends by end.
func (r forecastEvalRequest) cutoffs(start, end time.Time) []time.Time {
	first, last := r.firstCutoff, r.lastCutoff
	if first.IsZero() {
		first = start.AddDate(0, 0, config.DefaultForecastFirstCutoffDays)
	}
	if last.IsZero() {
		last = end.AddDate(0, 0, 1-r.windowDays)
	}
	return forecast.Cutoffs(first, last, r.stepDays)
}
