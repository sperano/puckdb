package similarityfeature

import (
	"math"
	"time"
)

func safeSkaterEdge(asOf time.Time, rows []SkaterEdge) map[int64]SkaterEdge {
	result := map[int64]SkaterEdge{}
	for _, row := range rows {
		if !edgeSafe(asOf, row.ImportedAt, row.RegularSeasonComplete) {
			continue
		}
		result[row.PlayerID] = sanitizedSkaterEdge(row)
	}
	return result
}

func safeGoalieEdge(asOf time.Time, rows []GoalieEdge) map[int64]GoalieEdge {
	result := map[int64]GoalieEdge{}
	for _, row := range rows {
		if !edgeSafe(asOf, row.ImportedAt, row.RegularSeasonComplete) {
			continue
		}
		result[row.PlayerID] = sanitizedGoalieEdge(row)
	}
	return result
}

func edgeSafe(asOf, importedAt time.Time, complete bool) bool {
	return complete && !importedAt.IsZero() && !importedAt.After(asOf)
}

func sanitizedSkaterEdge(row SkaterEdge) SkaterEdge {
	row.TopSpeedPercentile = validPercentile(row.TopSpeedPercentile)
	row.TopShotSpeedPercentile = validPercentile(row.TopShotSpeedPercentile)
	row.OffensiveZonePercentile = validPercentile(row.OffensiveZonePercentile)
	return row
}

func sanitizedGoalieEdge(row GoalieEdge) GoalieEdge {
	row.GoalDiffPer60Percentile = validPercentile(row.GoalDiffPer60Percentile)
	row.GamesAbove900Percentile = validPercentile(row.GamesAbove900Percentile)
	return row
}

func validPercentile(value *float64) *float64 {
	if value == nil || math.IsNaN(*value) || *value < 0 || *value > 100 {
		return nil
	}
	return value
}
