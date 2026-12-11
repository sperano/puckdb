// Package xgmodel fits and validates event-based expected-goals models.
package xgmodel

import (
	"errors"

	"github.com/sperano/puckdb/internal/xgfeature"
)

const (
	// Version identifies the fitted-model definition and feature encoding.
	Version = "xgmodel-v1"
	// DefaultBootstrapSamples balances stable intervals with evaluation cost.
	DefaultBootstrapSamples = 500
	DefaultSeed             = 1
	DefaultRidge            = 0.0001
	DefaultCalibrationBins  = 10
	DefaultSparseThreshold  = 30
)

var (
	ErrNoTrainingRows  = errors.New("xg model has no eligible training rows")
	ErrNoHoldoutRows   = errors.New("xg model has no eligible holdout rows")
	ErrSingleClass     = errors.New("xg model training rows require goals and non-goals")
	ErrTemporalLeakage = errors.New("xg model training season is not before holdout")
	ErrFeatureVersion  = errors.New("xg feature version does not match")
	ErrIneligibleRow   = errors.New("xg model cannot score an ineligible row")
	ErrInvalidConfig   = errors.New("invalid xg model configuration")
)

type Config struct {
	Ridge            float64 `json:"ridge"`
	CalibrationBins  int     `json:"calibrationBins"`
	BootstrapSamples int     `json:"bootstrapSamples"`
	Seed             uint64  `json:"seed"`
	SparseThreshold  int     `json:"sparseThreshold"`
}

func DefaultConfig() Config {
	return Config{
		Ridge: DefaultRidge, CalibrationBins: DefaultCalibrationBins,
		BootstrapSamples: DefaultBootstrapSamples, Seed: DefaultSeed,
		SparseThreshold: DefaultSparseThreshold,
	}
}

type SeasonDataset struct {
	Season  int32
	Dataset xgfeature.Dataset
}

type Model struct {
	Version         string    `json:"version"`
	FeatureVersion  string    `json:"featureVersion"`
	Kind            string    `json:"kind"`
	FeatureNames    []string  `json:"featureNames"`
	Coefficients    []float64 `json:"coefficients"`
	TrainingSeasons []int32   `json:"trainingSeasons"`
	SourceHashes    []string  `json:"sourceHashes"`
	TrainingCutoff  string    `json:"trainingCutoff"`
	Ridge           float64   `json:"ridge"`
	Hash            string    `json:"hash"`
}

type Coverage struct {
	Season          int32
	Candidates      int
	Eligible        int
	Goals           int
	Exclusions      map[xgfeature.Exclusion]int
	MissingShotType int
	OtherShotType   int
}

type Interval struct {
	Low  float64
	High float64
}

type Metric struct {
	Model           string
	N               int
	Goals           int
	Brier           float64
	LogLoss         float64
	AUC             float64
	ECE             float64
	BrierCI         Interval
	LogLossCI       Interval
	AUCCI           Interval
	BootstrapOK     int
	BootstrapFailed int
}

type CalibrationBin struct {
	Model          string
	Lower, Upper   float64
	N, Goals       int
	MeanPrediction float64
	ObservedRate   float64
	ObservedCI     Interval
}

type SparseCell struct {
	ShotType, Strength string
	N, Goals           int
	MeanPrediction     float64
}

type Evaluation struct {
	ModelVersion     string
	FeatureVersion   string
	HoldoutSeason    int32
	TrainingCoverage Coverage
	HoldoutCoverage  Coverage
	Models           []Model
	Metrics          []Metric
	Calibration      []CalibrationBin
	Sparse           []SparseCell
}

type Report struct {
	Config      Config
	GameType    string
	Evaluations []Evaluation
}
