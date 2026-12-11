// Package winprob fits, calibrates and serves a home-team win-probability
// model from corrected replay states. Expected goals are evidence attached to
// a story; they are deliberately not model inputs.
package winprob

import (
	"errors"
	"time"

	"github.com/sperano/puckdb/internal/replay"
)

const (
	ModelVersion       = "winprob-model-v1"
	CalculationVersion = "game-story-v1"
	SnapshotSeconds    = int32(60)
	DefaultRidge       = 0.001
	DefaultTurningMin  = 0.03
	DefaultTurningMax  = 5
)

var (
	ErrNoTrainingRows  = errors.New("win-probability model has no training rows")
	ErrNoCalibration   = errors.New("win-probability model has no calibration rows")
	ErrSingleClass     = errors.New("win-probability rows require home and away wins")
	ErrTemporalLeakage = errors.New("win-probability seasons are not temporally ordered")
	ErrNotPublished    = errors.New("win-probability model is not published")
	ErrInvalidModel    = errors.New("invalid win-probability model")
)

// State is one non-terminal game state. Remaining is nominal seconds left in
// the current phase: regulation through 60:00, then the current overtime.
type State struct {
	GameID        int64
	GameSecond    int32
	Period        int32
	EventID       int64
	EventType     string
	TeamID        *int64
	Score         replay.Score
	Remaining     int32
	Overtime      bool
	StrengthDiff  int32
	StrengthKnown bool
	HomeWin       bool
}

type SeasonDataset struct {
	Season  int32
	Rows    []State
	Games   int
	Hash    string
	MaxDate string
}

type CalibrationStep struct {
	Upper float64 `json:"upper"`
	Value float64 `json:"value"`
}

type Model struct {
	Version           string            `json:"version"`
	FeatureNames      []string          `json:"featureNames"`
	Coefficients      []float64         `json:"coefficients"`
	Calibration       []CalibrationStep `json:"calibration"`
	TrainingSeasons   []int32           `json:"trainingSeasons"`
	CalibrationSeason int32             `json:"calibrationSeason"`
	TrainingCutoff    string            `json:"trainingCutoff"`
	Ridge             float64           `json:"ridge"`
	Hash              string            `json:"hash"`
}

type Metric struct {
	N        int     `json:"n"`
	HomeWins int     `json:"homeWins"`
	Brier    float64 `json:"brier"`
	LogLoss  float64 `json:"logLoss"`
	ECE      float64 `json:"ece"`
}

type Evaluation struct {
	HoldoutSeason     int32  `json:"holdoutSeason"`
	FitSeasonEnd      int32  `json:"fitSeasonEnd"`
	CalibrationSeason int32  `json:"calibrationSeason"`
	Model             Metric `json:"model"`
	Baseline          Metric `json:"baseline"`
}

type Publication struct {
	ID       int64     `json:"id"`
	Season   int32     `json:"season"`
	GameType string    `json:"gameType"`
	Model    Model     `json:"model"`
	BuiltAt  time.Time `json:"builtAt"`
}

type Point struct {
	Seq             int          `json:"seq"`
	EventID         int64        `json:"eventId"`
	GameSecond      int32        `json:"gameSecond"`
	Period          int32        `json:"period"`
	EventType       string       `json:"eventType"`
	Score           replay.Score `json:"score"`
	HomeProbability float64      `json:"homeProbability"`
	Terminal        bool         `json:"terminal"`
}

type XGEvidence struct {
	ExpectedGoal float64 `json:"expectedGoal"`
	Goal         bool    `json:"goal"`
	TeamID       *int64  `json:"teamId"`
}

type TurningPoint struct {
	Seq        int          `json:"seq"`
	EventID    int64        `json:"eventId"`
	GameSecond int32        `json:"gameSecond"`
	Period     int32        `json:"period"`
	EventType  string       `json:"eventType"`
	TeamID     *int64       `json:"teamId"`
	Score      replay.Score `json:"score"`
	BeforeHome float64      `json:"beforeHome"`
	AfterHome  float64      `json:"afterHome"`
	ChangeHome float64      `json:"changeHome"`
	XG         *XGEvidence  `json:"xg,omitempty"`
}

type XGCoverage struct {
	Available    bool   `json:"available"`
	ModelVersion string `json:"modelVersion,omitempty"`
	ModelHash    string `json:"modelHash,omitempty"`
	Truncated    bool   `json:"truncated"`
}

type Story struct {
	ModelVersion  string         `json:"modelVersion"`
	ModelHash     string         `json:"modelHash"`
	Points        []Point        `json:"points"`
	TurningPoints []TurningPoint `json:"turningPoints"`
	XG            XGCoverage     `json:"xg"`
}
