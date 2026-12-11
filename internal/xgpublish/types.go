// Package xgpublish materializes bounded expected-goals reads.
package xgpublish

import (
	"errors"
	"time"

	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/sperano/puckdb/internal/xgmodel"
)

const (
	Version        = "xgpublish-v1"
	MaxReadShots   = 500
	MaxReadGames   = 100
	MaxReadPlayers = 100
)

var (
	ErrTemporalLeakage = errors.New("xg publication model does not predate scoring season")
	ErrInvalidLimit    = errors.New("xg publication limit is out of bounds")
	ErrNotPublished    = errors.New("xg publication is not available")
)

type Coverage struct {
	Candidates    int                         `json:"candidates"`
	Scored        int                         `json:"scored"`
	Goals         int                         `json:"goals"`
	EmptyNet      int                         `json:"emptyNet"`
	MissingGoalie int                         `json:"missingGoalie"`
	Exclusions    map[xgfeature.Exclusion]int `json:"exclusions"`
}

type Metadata struct {
	ID                int64     `json:"id"`
	Season            int32     `json:"season"`
	GameType          string    `json:"gameType"`
	Version           string    `json:"version"`
	FeatureVersion    string    `json:"featureVersion"`
	FeatureHash       string    `json:"featureHash"`
	ModelVersion      string    `json:"modelVersion"`
	ModelHash         string    `json:"modelHash"`
	TrainingCutoff    string    `json:"trainingCutoff"`
	SourceMaxGameDate string    `json:"sourceMaxGameDate"`
	Coverage          Coverage  `json:"coverage"`
	BuiltAt           time.Time `json:"builtAt"`
}

type Shot struct {
	GameID       int64                 `json:"gameId"`
	EventID      int64                 `json:"eventId"`
	GameDate     string                `json:"gameDate"`
	Period       int32                 `json:"period"`
	Clock        string                `json:"clock"`
	TeamID       *int64                `json:"teamId"`
	ShooterID    *int64                `json:"shooterId"`
	GoalieID     *int64                `json:"goalieId"`
	ShotType     string                `json:"shotType"`
	Location     *xgfeature.Point      `json:"location"`
	Goal         bool                  `json:"goal"`
	EmptyNet     bool                  `json:"emptyNet"`
	ExpectedGoal *float64              `json:"expectedGoal"`
	Exclusions   []xgfeature.Exclusion `json:"exclusions"`
}

type Quality struct {
	GameID             int64   `json:"gameId"`
	PlayerID           *int64  `json:"playerId,omitempty"`
	TeamID             *int64  `json:"teamId,omitempty"`
	Role               string  `json:"role"`
	Attempts           int     `json:"attempts"`
	Goals              int     `json:"goals"`
	ExpectedGoals      float64 `json:"expectedGoals"`
	GoalsAboveExpected float64 `json:"goalsAboveExpected"`
}

type Publication struct {
	Metadata Metadata      `json:"metadata"`
	Model    xgmodel.Model `json:"model"`
	Shots    []Shot        `json:"shots"`
	Games    []Quality     `json:"games"`
	Players  []Quality     `json:"players"`
}

type ShotRequest struct {
	Season           int32
	GameType         string
	GameID, PlayerID int64
	Limit            int
}
type QualityRequest struct {
	Season           int32
	GameType         string
	GameID, PlayerID int64
	Limit            int
}
type ShotResult struct {
	Metadata  Metadata
	Shots     []Shot
	Truncated bool
}
type QualityResult struct {
	Metadata Metadata
	Rows     []Quality
}
