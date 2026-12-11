package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/winprob"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const (
	minimumWinProbSeasonStart = 1900
	maximumWinProbSeasonStart = 3000
)

var winProbFlagGroups = []*config.FlagGroup{&config.PostgresFlags, &config.WinProbFlags}

func cmdWinProb() *cobra.Command {
	command := &cobra.Command{Use: "winprob", Short: "Calibrated in-game win probability"}
	command.AddCommand(cmdWinProbEval(), cmdWinProbPublish())
	return command
}

func cmdWinProbPublish() *cobra.Command {
	command := &cobra.Command{Use: "publish <season-start>", Short: "Publish a season's calibrated model", Args: cobra.ExactArgs(1),
		PreRunE: bindFlagsPreRunE(winProbFlagGroups...), RunE: func(command *cobra.Command, args []string) error {
			target, err := strconv.Atoi(args[0])
			if err != nil {
				return fmt.Errorf("season start must be an integer")
			}
			request := winProbRequestFromFlags()
			request.target = target
			if err = request.validatePublish(); err != nil {
				return err
			}
			return runWinProbPublish(command.Context(), command.OutOrStdout(), request)
		}}
	config.InitFlags(command.Flags(), winProbFlagGroups...)
	return command
}

func cmdWinProbEval() *cobra.Command {
	command := &cobra.Command{Use: "eval", Short: "Evaluate calibrated win probability on temporal holdouts", Args: cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(winProbFlagGroups...), RunE: func(command *cobra.Command, _ []string) error {
			request := winProbRequestFromFlags()
			if err := request.validateEval(); err != nil {
				return err
			}
			return writeDraftReport(command.OutOrStdout(), request.output, func(w io.Writer) error { return runWinProbEval(command.Context(), w, request) })
		}}
	config.InitFlags(command.Flags(), winProbFlagGroups...)
	return command
}

type winProbRequest struct {
	first, firstHoldout, lastHoldout, target int
	gameType                                 string
	ridge                                    float64
	output                                   string
}

func winProbRequestFromFlags() winProbRequest {
	last := viper.GetInt(config.FlagWinProbLastHoldoutSeason)
	firstHoldout := viper.GetInt(config.FlagWinProbFirstHoldoutSeason)
	if last == 0 {
		last = firstHoldout
	}
	return winProbRequest{first: viper.GetInt(config.FlagWinProbFirstTrainingSeason), firstHoldout: firstHoldout,
		lastHoldout: last, gameType: viper.GetString(config.FlagWinProbGameType), ridge: viper.GetFloat64(config.FlagWinProbRidge),
		output: viper.GetString(config.FlagWinProbOutput)}
}

func (r winProbRequest) validateCommon() error {
	if r.first < minimumWinProbSeasonStart || r.first > maximumWinProbSeasonStart {
		return fmt.Errorf("--%s must be a season start year", config.FlagWinProbFirstTrainingSeason)
	}
	if r.gameType != "regular_season" && r.gameType != "playoffs" {
		return fmt.Errorf("--%s must be regular_season or playoffs", config.FlagWinProbGameType)
	}
	if r.ridge <= 0 || math.IsNaN(r.ridge) || math.IsInf(r.ridge, 0) {
		return fmt.Errorf("--%s must be positive and finite", config.FlagWinProbRidge)
	}
	return nil
}

func (r winProbRequest) validatePublish() error {
	if err := r.validateCommon(); err != nil {
		return err
	}
	if r.target < r.first+2 || r.target > maximumWinProbSeasonStart {
		return fmt.Errorf("target needs fitting and calibration seasons after --%s", config.FlagWinProbFirstTrainingSeason)
	}
	return nil
}

func (r winProbRequest) validateEval() error {
	if err := r.validateCommon(); err != nil {
		return err
	}
	if r.firstHoldout < r.first+2 || r.lastHoldout < r.firstHoldout || r.lastHoldout > maximumWinProbSeasonStart {
		return fmt.Errorf("holdouts need earlier fitting and calibration seasons")
	}
	return nil
}

func loadWinProbDatasets(ctx context.Context, store *winprob.PGStore, first, last int, gameType string) (map[int]winprob.SeasonDataset, error) {
	result := make(map[int]winprob.SeasonDataset, last-first+1)
	for year := first; year <= last; year++ {
		season := int32(draft.NHLSeasonID(year))
		timelines, err := store.LoadSeason(ctx, season, gameType)
		if err != nil {
			return nil, err
		}
		dataset, err := winprob.Dataset(season, timelines)
		if err != nil {
			return nil, fmt.Errorf("build season %d: %w", year, err)
		}
		result[year] = dataset
	}
	return result, nil
}

func fitWinProb(datasets map[int]winprob.SeasonDataset, first, target int, ridge float64) (winprob.Model, error) {
	fit := make([]winprob.SeasonDataset, 0, target-first-1)
	for year := first; year < target-1; year++ {
		fit = append(fit, datasets[year])
	}
	return winprob.Fit(fit, datasets[target-1], ridge)
}

func runWinProbPublish(ctx context.Context, w io.Writer, request winProbRequest) error {
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	store := winprob.NewPGStore(pool)
	datasets, err := loadWinProbDatasets(ctx, store, request.first, request.target-1, request.gameType)
	if err != nil {
		return err
	}
	model, err := fitWinProb(datasets, request.first, request.target, request.ridge)
	if err != nil {
		return err
	}
	publication, err := store.Save(ctx, int32(draft.NHLSeasonID(request.target)), request.gameType, model)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(publication)
}

func runWinProbEval(ctx context.Context, w io.Writer, request winProbRequest) error {
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	store := winprob.NewPGStore(pool)
	datasets, err := loadWinProbDatasets(ctx, store, request.first, request.lastHoldout, request.gameType)
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "# Win-probability temporal evaluation")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| Holdout | Fit through | Calibration | Model Brier | Baseline Brier | Model log loss | Baseline log loss | Model ECE | Baseline ECE |")
	fmt.Fprintln(w, "|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	for holdout := request.firstHoldout; holdout <= request.lastHoldout; holdout++ {
		model, fitErr := fitWinProb(datasets, request.first, holdout, request.ridge)
		if fitErr != nil {
			return fitErr
		}
		metric, baseline, evalErr := winprob.Evaluate(model, datasets[holdout].Rows)
		if evalErr != nil {
			return evalErr
		}
		fmt.Fprintf(w, "| %d | %d | %d | %.5f | %.5f | %.5f | %.5f | %.5f | %.5f |\n", holdout, holdout-2, holdout-1,
			metric.Brier, baseline.Brier, metric.LogLoss, baseline.LogLoss, metric.ECE, baseline.ECE)
	}
	return nil
}
