package xgmodel

import (
	"cmp"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"sort"

	"github.com/sperano/puckdb/internal/canonhash"
	"github.com/sperano/puckdb/internal/xgfeature"
)

const (
	minimumProbability = 1e-15
	wilsonZ            = 1.959963984540054
)

type prediction struct {
	observation
	value float64
}

// Evaluate fits both logistic models on seasons strictly before holdout and
// scores them beside the training-rate baseline.
func Evaluate(train []SeasonDataset, holdout SeasonDataset, config Config) (Evaluation, error) {
	if err := config.validate(); err != nil {
		return Evaluation{}, err
	}
	seasons, training, validation, err := prepare(train, holdout)
	if err != nil {
		return Evaluation{}, err
	}
	distance, err := fitModel(modelDistance, training, seasons, config.Ridge)
	if err != nil {
		return Evaluation{}, err
	}
	full, err := fitModel(modelFull, training, seasons, config.Ridge)
	if err != nil {
		return Evaluation{}, err
	}
	constant, err := constantModel(training, seasons)
	if err != nil {
		return Evaluation{}, err
	}
	result := Evaluation{ModelVersion: Version, FeatureVersion: xgfeature.Version,
		HoldoutSeason: holdout.Season, Models: []Model{constant, distance, full},
		TrainingCoverage: combinedCoverage(seasons), HoldoutCoverage: datasetCoverage(holdout),
	}
	for _, model := range result.Models {
		predictions, predictErr := scoreModel(model, validation)
		if predictErr != nil {
			return Evaluation{}, predictErr
		}
		metric, bins := evaluatePredictions(model.Kind, predictions, config)
		result.Metrics = append(result.Metrics, metric)
		result.Calibration = append(result.Calibration, bins...)
		if model.Kind == modelFull {
			result.Sparse = sparseCells(predictions, config.SparseThreshold)
		}
	}
	return result, nil
}

func constantModel(rows []observation, seasons []SeasonDataset) (Model, error) {
	rate := meanOutcome(rows)
	model := Model{Version: Version, FeatureVersion: xgfeature.Version, Kind: modelConstant,
		FeatureNames: []string{"intercept"}, Coefficients: []float64{math.Log(rate / (1 - rate))}}
	for _, season := range seasons {
		model.TrainingSeasons = append(model.TrainingSeasons, season.Season)
		model.SourceHashes = append(model.SourceHashes, season.Dataset.SourceHash)
		model.TrainingCutoff = max(model.TrainingCutoff, season.Dataset.SourceMaxGameDate)
	}
	var err error
	model.Hash, err = canonhash.Versioned(Version, model)
	if err != nil {
		return Model{}, fmt.Errorf("hash constant model: %w", err)
	}
	return model, nil
}

func scoreModel(model Model, rows []observation) ([]prediction, error) {
	result := make([]prediction, 0, len(rows))
	for _, row := range rows {
		value := sigmoid(model.Coefficients[0])
		if model.Kind != modelConstant {
			var err error
			value, err = model.Predict(xgfeature.Version, row.row)
			if err != nil {
				return nil, err
			}
		}
		result = append(result, prediction{observation: row, value: value})
	}
	return result, nil
}

func evaluatePredictions(name string, rows []prediction, config Config) (Metric, []CalibrationBin) {
	metric := pointMetric(name, rows)
	metric.BrierCI, metric.LogLossCI, metric.AUCCI, metric.BootstrapOK, metric.BootstrapFailed =
		bootstrap(rows, config.BootstrapSamples, config.Seed)
	bins := calibration(name, rows, config.CalibrationBins)
	weighted := 0.0
	for _, bin := range bins {
		weighted += float64(bin.N) * math.Abs(bin.MeanPrediction-bin.ObservedRate)
	}
	metric.ECE = weighted / float64(len(rows))
	return metric, bins
}

func pointMetric(name string, rows []prediction) Metric {
	metric := Metric{Model: name, N: len(rows), AUC: auc(rows)}
	for _, row := range rows {
		metric.Goals += int(row.y)
		difference := row.value - row.y
		metric.Brier += difference * difference
		probability := min(max(row.value, minimumProbability), 1-minimumProbability)
		metric.LogLoss -= row.y*math.Log(probability) + (1-row.y)*math.Log(1-probability)
	}
	metric.Brier /= float64(len(rows))
	metric.LogLoss /= float64(len(rows))
	return metric
}

func auc(rows []prediction) float64 {
	ordered := slices.Clone(rows)
	slices.SortFunc(ordered, func(a, b prediction) int { return cmp.Compare(a.value, b.value) })
	positives, negatives, rankSum := 0, 0, 0.0
	for start := 0; start < len(ordered); {
		end := start + 1
		for end < len(ordered) && ordered[end].value == ordered[start].value {
			end++
		}
		averageRank := (float64(start+1) + float64(end)) / 2
		for _, row := range ordered[start:end] {
			if row.y == 1 {
				positives++
				rankSum += averageRank
			} else {
				negatives++
			}
		}
		start = end
	}
	if positives == 0 || negatives == 0 {
		return math.NaN()
	}
	return (rankSum - float64(positives*(positives+1))/2) / float64(positives*negatives)
}

func calibration(name string, rows []prediction, count int) []CalibrationBin {
	bins := make([]CalibrationBin, count)
	for i := range bins {
		bins[i] = CalibrationBin{Model: name, Lower: float64(i) / float64(count), Upper: float64(i+1) / float64(count)}
	}
	for _, row := range rows {
		index := min(int(row.value*float64(count)), count-1)
		bins[index].N++
		bins[index].Goals += int(row.y)
		bins[index].MeanPrediction += row.value
	}
	result := bins[:0]
	for _, bin := range bins {
		if bin.N == 0 {
			continue
		}
		bin.MeanPrediction /= float64(bin.N)
		bin.ObservedRate = float64(bin.Goals) / float64(bin.N)
		bin.ObservedCI = wilson(bin.Goals, bin.N)
		result = append(result, bin)
	}
	return result
}

func wilson(successes, total int) Interval {
	n := float64(total)
	p := float64(successes) / n
	denominator := 1 + wilsonZ*wilsonZ/n
	center := (p + wilsonZ*wilsonZ/(2*n)) / denominator
	margin := wilsonZ * math.Sqrt(p*(1-p)/n+wilsonZ*wilsonZ/(4*n*n)) / denominator
	return Interval{Low: max(0, center-margin), High: min(1, center+margin)}
}

func bootstrap(rows []prediction, samples int, seed uint64) (Interval, Interval, Interval, int, int) {
	if samples == 0 {
		return Interval{}, Interval{}, Interval{}, 0, 0
	}
	seenGames := map[int64]struct{}{}
	var games []int64
	for _, row := range rows {
		if _, ok := seenGames[row.gameID]; !ok {
			games = append(games, row.gameID)
			seenGames[row.gameID] = struct{}{}
		}
	}
	slices.Sort(games)
	gameIndexes := make(map[int64]int, len(games))
	for index, gameID := range games {
		gameIndexes[gameID] = index
	}
	ordered := slices.Clone(rows)
	slices.SortFunc(ordered, func(a, b prediction) int { return cmp.Compare(a.value, b.value) })
	rowGames := make([]int, len(ordered))
	for index, row := range ordered {
		rowGames[index] = gameIndexes[row.gameID]
	}
	rng := rand.New(rand.NewSource(int64(seed)))
	briers, losses, aucs := make([]float64, 0, samples), make([]float64, 0, samples), make([]float64, 0, samples)
	failed := 0
	for range samples {
		weights := make([]int, len(games))
		for range games {
			weights[rng.Intn(len(games))]++
		}
		metric := weightedPointMetric(ordered, rowGames, weights)
		if math.IsNaN(metric.AUC) {
			failed++
			continue
		}
		briers, losses, aucs = append(briers, metric.Brier), append(losses, metric.LogLoss), append(aucs, metric.AUC)
	}
	return percentileInterval(briers), percentileInterval(losses), percentileInterval(aucs), len(aucs), failed
}

func weightedPointMetric(ordered []prediction, rowGames, weights []int) Metric {
	metric, positives, negatives := weightedLoss(ordered, rowGames, weights)
	if positives == 0 || negatives == 0 {
		metric.AUC = math.NaN()
		return metric
	}
	metric.AUC = weightedAUC(ordered, rowGames, weights, positives, negatives)
	return metric
}

func weightedLoss(ordered []prediction, rowGames, weights []int) (Metric, int, int) {
	metric, positives, negatives := Metric{}, 0, 0
	for index, row := range ordered {
		weight := weights[rowGames[index]]
		if weight == 0 {
			continue
		}
		metric.N += weight
		metric.Goals += weight * int(row.y)
		difference := row.value - row.y
		metric.Brier += float64(weight) * difference * difference
		probability := min(max(row.value, minimumProbability), 1-minimumProbability)
		metric.LogLoss -= float64(weight) * (row.y*math.Log(probability) + (1-row.y)*math.Log(1-probability))
		if row.y == 1 {
			positives += weight
		} else {
			negatives += weight
		}
	}
	metric.Brier /= float64(metric.N)
	metric.LogLoss /= float64(metric.N)
	return metric, positives, negatives
}

func weightedAUC(ordered []prediction, rowGames, weights []int, positives, negatives int) float64 {
	favorable, earlierNegatives := 0.0, 0
	for start := 0; start < len(ordered); {
		end := start + 1
		for end < len(ordered) && ordered[end].value == ordered[start].value {
			end++
		}
		groupPositives, groupNegatives := 0, 0
		for index := start; index < end; index++ {
			weight := weights[rowGames[index]]
			if ordered[index].y == 1 {
				groupPositives += weight
			} else {
				groupNegatives += weight
			}
		}
		favorable += float64(groupPositives) * (float64(earlierNegatives) + float64(groupNegatives)/2)
		earlierNegatives += groupNegatives
		start = end
	}
	return favorable / float64(positives*negatives)
}

func percentileInterval(values []float64) Interval {
	if len(values) == 0 {
		return Interval{Low: math.NaN(), High: math.NaN()}
	}
	sort.Float64s(values)
	return Interval{Low: percentile(values, 0.025), High: percentile(values, 0.975)}
}

func percentile(values []float64, probability float64) float64 {
	position := probability * float64(len(values)-1)
	lower := int(math.Floor(position))
	upper := int(math.Ceil(position))
	if lower == upper {
		return values[lower]
	}
	weight := position - float64(lower)
	return values[lower]*(1-weight) + values[upper]*weight
}

func datasetCoverage(dataset SeasonDataset) Coverage {
	result := Coverage{Season: dataset.Season, Exclusions: map[xgfeature.Exclusion]int{}}
	for _, row := range dataset.Dataset.Rows {
		result.Candidates++
		if row.Eligible {
			result.Eligible++
			result.Goals += int(boolFloat(row.IsGoal))
			if canonicalShotType(row.ShotType) == "" {
				result.MissingShotType++
			}
			if canonicalShotType(row.ShotType) == shotTypeOther {
				result.OtherShotType++
			}
		}
		for _, reason := range row.Exclusions {
			result.Exclusions[reason]++
		}
	}
	return result
}

func combinedCoverage(datasets []SeasonDataset) Coverage {
	result := Coverage{Exclusions: map[xgfeature.Exclusion]int{}}
	for _, dataset := range datasets {
		part := datasetCoverage(dataset)
		result.Candidates += part.Candidates
		result.Eligible += part.Eligible
		result.Goals += part.Goals
		result.MissingShotType += part.MissingShotType
		result.OtherShotType += part.OtherShotType
		for reason, count := range part.Exclusions {
			result.Exclusions[reason] += count
		}
	}
	return result
}

func sparseCells(rows []prediction, threshold int) []SparseCell {
	type key struct{ shotType, strength string }
	cells := map[key]SparseCell{}
	for _, row := range rows {
		cellKey := key{canonicalShotType(row.row.ShotType), string(row.row.Situation.Strength)}
		cell := cells[cellKey]
		cell.ShotType, cell.Strength = cellKey.shotType, cellKey.strength
		if cell.ShotType == "" {
			cell.ShotType = "missing"
		}
		cell.N++
		cell.Goals += int(row.y)
		cell.MeanPrediction += row.value
		cells[cellKey] = cell
	}
	var result []SparseCell
	for _, cell := range cells {
		if cell.N < threshold {
			cell.MeanPrediction /= float64(cell.N)
			result = append(result, cell)
		}
	}
	slices.SortFunc(result, func(a, b SparseCell) int {
		return cmp.Or(cmp.Compare(a.N, b.N), cmp.Compare(a.ShotType, b.ShotType), cmp.Compare(a.Strength, b.Strength))
	})
	return result
}
