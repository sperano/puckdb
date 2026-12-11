package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/sperano/puckdb/internal/xgmodel"
	"github.com/sperano/puckdb/internal/xgpublish"
)

const (
	minimumXGSeasonStart = 1900
	maximumXGSeasonStart = 3000
)

var xgEvalFlagGroups = []*config.FlagGroup{&config.PostgresFlags, &config.XGEvalFlags}

func cmdXG() *cobra.Command {
	command := &cobra.Command{Use: "xg", Short: "Event-based expected-goals models"}
	command.AddCommand(cmdXGEval(), cmdXGPublish())
	return command
}

func cmdXGPublish() *cobra.Command {
	command := &cobra.Command{Use: "publish <season-start>", Short: "Materialize shot maps and xG quality",
		Long: "Fit the event model on configured training seasons strictly before the target, then atomically replace the target season's bounded shot-map and quality publication.",
		Args: cobra.ExactArgs(1), PreRunE: bindFlagsPreRunE(xgEvalFlagGroups...), RunE: func(command *cobra.Command, args []string) error {
			target, err := strconv.Atoi(args[0])
			if err != nil || target < minimumXGSeasonStart || target > maximumXGSeasonStart {
				return fmt.Errorf("season start must be between %d and %d", minimumXGSeasonStart, maximumXGSeasonStart)
			}
			return runXGPublish(command.Context(), command.OutOrStdout(), viper.GetInt(config.FlagXGFirstTrainingSeason), target, viper.GetString(config.FlagXGGameType), viper.GetFloat64(config.FlagXGRidge))
		}}
	config.InitFlags(command.Flags(), xgEvalFlagGroups...)
	return command
}

func runXGPublish(ctx context.Context, w io.Writer, firstTraining, target int, gameType string, ridge float64) error {
	if firstTraining < minimumXGSeasonStart || firstTraining >= target {
		return fmt.Errorf("--%s must be earlier than target season", config.FlagXGFirstTrainingSeason)
	}
	if gameType != "regular_season" && gameType != "playoffs" {
		return fmt.Errorf("--%s must be regular_season or playoffs, got %q", config.FlagXGGameType, gameType)
	}
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	features := xgfeature.NewPGStore(pool)
	training := make([]xgmodel.SeasonDataset, 0, target-firstTraining)
	for year := firstTraining; year < target; year++ {
		season := int32(draft.NHLSeasonID(year))
		dataset, loadErr := features.LoadSeason(ctx, season, gameType)
		if loadErr != nil {
			return loadErr
		}
		training = append(training, xgmodel.SeasonDataset{Season: season, Dataset: dataset})
	}
	model, err := xgmodel.FitEvent(training, ridge)
	if err != nil {
		return fmt.Errorf("fit production model: %w", err)
	}
	targetSeason := int32(draft.NHLSeasonID(target))
	dataset, err := features.LoadSeason(ctx, targetSeason, gameType)
	if err != nil {
		return err
	}
	publication, err := xgpublish.Build(model, dataset, targetSeason, gameType)
	if err != nil {
		return err
	}
	metadata, err := xgpublish.NewPGStore(pool).Save(ctx, publication)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(metadata)
}

func cmdXGEval() *cobra.Command {
	command := &cobra.Command{
		Use: "eval", Short: "Fit and validate expected goals on temporal season holdouts",
		Long: `Fit deterministic ridge-logistic expected-goals models on completed seasons
strictly before each holdout. Compare an event model with distance-only and
training-rate baselines, then report coverage, calibration, discrimination,
sparse situations and game-cluster bootstrap uncertainty. Reads the database only.`,
		Args: cobra.NoArgs, PreRunE: bindFlagsPreRunE(xgEvalFlagGroups...),
		RunE: func(command *cobra.Command, _ []string) error {
			request, err := xgEvalRequestFromFlags()
			if err != nil {
				return err
			}
			return writeDraftReport(command.OutOrStdout(), viper.GetString(config.FlagXGOutput), func(w io.Writer) error {
				return runXGEval(command.Context(), w, request)
			})
		},
	}
	config.InitFlags(command.Flags(), xgEvalFlagGroups...)
	return command
}

type xgEvalRequest struct {
	firstTrainingYear int
	firstHoldoutYear  int
	lastHoldoutYear   int
	gameType          string
	config            xgmodel.Config
}

func xgEvalRequestFromFlags() (xgEvalRequest, error) {
	request := xgEvalRequest{
		firstTrainingYear: viper.GetInt(config.FlagXGFirstTrainingSeason),
		firstHoldoutYear:  viper.GetInt(config.FlagXGFirstHoldoutSeason),
		lastHoldoutYear:   viper.GetInt(config.FlagXGLastHoldoutSeason),
		gameType:          viper.GetString(config.FlagXGGameType),
		config: xgmodel.Config{
			Ridge:            viper.GetFloat64(config.FlagXGRidge),
			CalibrationBins:  viper.GetInt(config.FlagXGCalibrationBins),
			BootstrapSamples: viper.GetInt(config.FlagXGBootstrapSamples),
			Seed:             uint64(viper.GetInt(config.FlagXGSeed)),
			SparseThreshold:  viper.GetInt(config.FlagXGSparseThreshold),
		},
	}
	if request.lastHoldoutYear == 0 {
		request.lastHoldoutYear = request.firstHoldoutYear
	}
	if err := request.validate(viper.GetInt(config.FlagXGSeed)); err != nil {
		return request, err
	}
	return request, nil
}

func (r xgEvalRequest) validate(seed int) error {
	if r.firstTrainingYear < minimumXGSeasonStart || r.firstTrainingYear > maximumXGSeasonStart {
		return fmt.Errorf("--%s must be a season start year", config.FlagXGFirstTrainingSeason)
	}
	if r.firstHoldoutYear <= r.firstTrainingYear || r.firstHoldoutYear > maximumXGSeasonStart {
		return fmt.Errorf("--%s must be later than --%s", config.FlagXGFirstHoldoutSeason, config.FlagXGFirstTrainingSeason)
	}
	if r.lastHoldoutYear < r.firstHoldoutYear || r.lastHoldoutYear > maximumXGSeasonStart {
		return fmt.Errorf("--%s must not precede --%s", config.FlagXGLastHoldoutSeason, config.FlagXGFirstHoldoutSeason)
	}
	if r.gameType != "regular_season" && r.gameType != "playoffs" {
		return fmt.Errorf("--%s must be regular_season or playoffs, got %q", config.FlagXGGameType, r.gameType)
	}
	if seed < 0 {
		return fmt.Errorf("--%s must not be negative, got %d", config.FlagXGSeed, seed)
	}
	if math.IsNaN(r.config.Ridge) || math.IsInf(r.config.Ridge, 0) {
		return fmt.Errorf("--%s must be finite", config.FlagXGRidge)
	}
	return r.config.Validate()
}

func runXGEval(ctx context.Context, w io.Writer, request xgEvalRequest) error {
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	store := xgfeature.NewPGStore(pool)
	datasets := make(map[int]xgmodel.SeasonDataset)
	for year := request.firstTrainingYear; year <= request.lastHoldoutYear; year++ {
		season := int32(draft.NHLSeasonID(year))
		dataset, loadErr := store.LoadSeason(ctx, season, request.gameType)
		if loadErr != nil {
			return loadErr
		}
		datasets[year] = xgmodel.SeasonDataset{Season: season, Dataset: dataset}
	}
	report := xgmodel.Report{Config: request.config, GameType: request.gameType}
	for holdout := request.firstHoldoutYear; holdout <= request.lastHoldoutYear; holdout++ {
		training := make([]xgmodel.SeasonDataset, 0, holdout-request.firstTrainingYear)
		for year := request.firstTrainingYear; year < holdout; year++ {
			training = append(training, datasets[year])
		}
		evaluation, evaluateErr := xgmodel.Evaluate(training, datasets[holdout], request.config)
		if evaluateErr != nil {
			return fmt.Errorf("evaluate holdout %d: %w", holdout, evaluateErr)
		}
		report.Evaluations = append(report.Evaluations, evaluation)
	}
	return xgmodel.RenderMarkdown(w, report)
}
