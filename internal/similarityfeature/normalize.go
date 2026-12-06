package similarityfeature

import (
	"math"
)

const edgePercentileScale = 25

type cohortKey struct {
	season int
	group  PositionGroup
	name   Name
}

type cohort struct {
	mean   float64
	stddev float64
	count  int
}

func normalize(rows []rawRow) []PlayerSeason {
	cohorts := buildCohorts(rows)
	result := make([]PlayerSeason, len(rows))
	for i, raw := range rows {
		row := raw.row
		row.Features = make([]Feature, len(raw.features))
		for j, feature := range raw.features {
			row.Features[j] = normalizeFeature(row, feature, cohorts)
		}
		result[i] = row
	}
	return result
}

func buildCohorts(rows []rawRow) map[cohortKey]cohort {
	values := map[cohortKey][]float64{}
	for _, row := range rows {
		if !row.row.Eligible {
			continue
		}
		for _, feature := range row.features {
			if feature.value == nil || feature.fixed {
				continue
			}
			key := cohortKey{row.row.Season, row.row.PositionGroup, feature.name}
			values[key] = append(values[key], *feature.value)
		}
	}
	result := make(map[cohortKey]cohort, len(values))
	for key, samples := range values {
		result[key] = summarize(samples)
	}
	return result
}

func summarize(values []float64) cohort {
	var sum float64
	constant := true
	for _, value := range values {
		sum += value
		constant = constant && value == values[0]
	}
	mean := sum / float64(len(values))
	if constant {
		return cohort{mean: mean, count: len(values)}
	}
	var squared float64
	for _, value := range values {
		delta := value - mean
		squared += delta * delta
	}
	return cohort{mean: mean, stddev: math.Sqrt(squared / float64(len(values))), count: len(values)}
}

func normalizeFeature(row PlayerSeason, raw rawFeature, cohorts map[cohortKey]cohort) Feature {
	feature := Feature{Name: raw.name, Source: raw.source, Status: StatusMissing, Raw: raw.value,
		CoveredGames: raw.coveredGames, SampleGames: raw.sampleGames}
	if raw.value == nil {
		return feature
	}
	if !row.Eligible {
		feature.Status = StatusInsufficientSample
		return feature
	}
	if raw.fixed {
		feature.Status = StatusAvailable
		feature.Normalized = fixedNormalization(raw)
		return feature
	}
	key := cohortKey{row.Season, row.PositionGroup, raw.name}
	group := cohorts[key]
	feature.CohortSize = group.count
	if group.count < MinCohortPlayers || group.stddev == 0 {
		feature.Status = StatusInsufficientCohort
		return feature
	}
	value := (*raw.value - group.mean) / group.stddev
	feature.Status = StatusAvailable
	feature.Normalized = &value
	return feature
}

func fixedNormalization(feature rawFeature) *float64 {
	var value float64
	if feature.name == FeatureAge {
		value = (*feature.value - AgeReferenceYears) / AgeScaleYears
	} else {
		value = (*feature.value - 50) / edgePercentileScale
	}
	return &value
}
