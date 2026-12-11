package xgmodel

import (
	"fmt"
	"math"
	"strings"

	"github.com/sperano/puckdb/internal/xgfeature"
)

const (
	maxShotDistance     = 200.0
	maxShotAngle        = 180.0
	maxPriorSeconds     = 1200.0
	maxPriorDistance    = 220.0
	maxSkaterDifference = 3.0
)

var shotTypes = []string{
	"backhand", "bat", "between-legs", "cradle", "deflected", "poke",
	"slap", "snap", "tip-in", "wrap-around", "wrist",
}
var encodedShotTypes = shotTypes[:len(shotTypes)-1] // wrist is the reference shared by missing and future types.
var strengths = []xgfeature.Strength{
	xgfeature.StrengthEven, xgfeature.StrengthPowerPlay, xgfeature.StrengthShortHanded,
	xgfeature.StrengthEmptyNet, xgfeature.StrengthExtraAttacker,
}

func fullFeatureNames() []string {
	names := []string{"intercept", "distance", "distance_squared", "angle", "angle_squared"}
	for _, kind := range encodedShotTypes {
		names = append(names, "shot_type_"+strings.ReplaceAll(kind, "-", "_"))
	}
	for _, strength := range strengths {
		names = append(names, "strength_"+string(strength))
	}
	return append(names, "skater_difference", "overtime", "prior_present", "prior_same_team",
		"prior_seconds", "prior_distance", "prior_distance_missing", "prior_shot_attempt")
}

func distanceFeatureNames() []string {
	return []string{"intercept", "distance", "distance_squared"}
}

func features(row xgfeature.Row, kind string) ([]float64, error) {
	if !row.Eligible {
		return nil, ErrIneligibleRow
	}
	if row.Distance == nil || row.Angle == nil || row.Situation == nil {
		return nil, fmt.Errorf("%w: eligible row lacks required fields", ErrIneligibleRow)
	}
	distance := *row.Distance / maxShotDistance
	if kind == modelDistance {
		return []float64{1, distance, distance * distance}, nil
	}
	angle := *row.Angle / maxShotAngle
	x := []float64{1, distance, distance * distance, angle, angle * angle}
	shotType := canonicalShotType(row.ShotType)
	for _, value := range encodedShotTypes {
		x = append(x, boolFloat(shotType == value))
	}
	for _, value := range strengths {
		x = append(x, boolFloat(row.Situation.Strength == value))
	}
	difference := float64(row.Situation.ShootingSkaters-row.Situation.DefendingSkaters) / maxSkaterDifference
	x = append(x, difference, boolFloat(row.PeriodType == "OT"))
	return append(x, priorFeatures(row)...), nil
}

func priorFeatures(row xgfeature.Row) []float64 {
	if row.Prior == nil {
		return []float64{0, 0, 0, 0, 1, 0}
	}
	seconds := math.Min(math.Abs(float64(row.Prior.Seconds)), maxPriorSeconds) / maxPriorSeconds
	distance, missing := 0.0, 1.0
	if row.Prior.Distance != nil {
		distance = math.Min(*row.Prior.Distance, maxPriorDistance) / maxPriorDistance
		missing = 0
	}
	sameTeam := row.TeamID != nil && row.Prior.TeamID != nil && *row.TeamID == *row.Prior.TeamID
	return []float64{1, boolFloat(sameTeam), seconds, distance, missing, boolFloat(isShotAttempt(row.Prior.Type))}
}

const shotTypeOther = "other"

func canonicalShotType(raw string) string {
	kind := strings.ToLower(strings.TrimSpace(raw))
	if kind == "" {
		return ""
	}
	for _, known := range shotTypes {
		if kind == known {
			return kind
		}
	}
	return shotTypeOther
}

func isShotAttempt(kind string) bool {
	return kind == "goal" || kind == "shot-on-goal" || kind == "missed-shot" || kind == "blocked-shot"
}

func boolFloat(value bool) float64 {
	if value {
		return 1
	}
	return 0
}
