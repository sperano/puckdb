package winprob

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/canonhash"
)

const (
	maxFitIterations   = 80
	fitTolerance       = 1e-8
	minimumPivot       = 1e-12
	minimumProbability = 1e-12
	calibrationBins    = 10
)

var featureNames = []string{
	"intercept", "score_diff", "score_diff_elapsed", "remaining",
	"strength_diff", "strength_diff_remaining", "overtime",
}

// Fit learns coefficients on fit seasons and an isotonic calibration map on
// the later calibration season.
func Fit(fit []SeasonDataset, calibration SeasonDataset, ridge float64) (Model, error) {
	if ridge <= 0 || math.IsNaN(ridge) || math.IsInf(ridge, 0) {
		return Model{}, fmt.Errorf("%w: ridge must be positive and finite", ErrInvalidModel)
	}
	ordered := slices.Clone(fit)
	slices.SortFunc(ordered, func(a, b SeasonDataset) int { return cmp.Compare(a.Season, b.Season) })
	if len(ordered) == 0 || len(calibration.Rows) == 0 {
		if len(ordered) == 0 {
			return Model{}, ErrNoTrainingRows
		}
		return Model{}, ErrNoCalibration
	}
	for i, dataset := range ordered {
		if dataset.Season >= calibration.Season || (i > 0 && ordered[i-1].Season == dataset.Season) {
			return Model{}, ErrTemporalLeakage
		}
	}
	rows := flatten(ordered)
	coefficients, err := fitLogistic(rows, ridge)
	if err != nil {
		return Model{}, err
	}
	raw := predictions(coefficients, calibration.Rows)
	model := Model{Version: ModelVersion, FeatureNames: slices.Clone(featureNames), Coefficients: coefficients,
		Calibration: isotonic(raw, calibration.Rows), CalibrationSeason: calibration.Season, Ridge: ridge}
	for _, dataset := range ordered {
		model.TrainingSeasons = append(model.TrainingSeasons, dataset.Season)
		model.TrainingCutoff = max(model.TrainingCutoff, dataset.MaxDate)
	}
	model.TrainingCutoff = max(model.TrainingCutoff, calibration.MaxDate)
	identity := model
	var hashErr error
	model.Hash, hashErr = canonhash.Versioned(ModelVersion, identity)
	if hashErr != nil {
		return Model{}, fmt.Errorf("hash model: %w", hashErr)
	}
	return model, nil
}

func flatten(datasets []SeasonDataset) []State {
	var rows []State
	for _, dataset := range datasets {
		rows = append(rows, dataset.Rows...)
	}
	return rows
}

func features(row State) []float64 {
	remaining := float64(row.Remaining) / 3600
	elapsed := 1 - min(1, remaining)
	score := float64(row.Score.Home - row.Score.Away)
	strength := 0.0
	if row.StrengthKnown {
		strength = float64(row.StrengthDiff)
	}
	overtime := 0.0
	if row.Overtime {
		overtime = 1
	}
	return []float64{1, score, score * elapsed, remaining, strength, strength * remaining, overtime}
}

func fitLogistic(rows []State, ridge float64) ([]float64, error) {
	return fitLogisticIterations(rows, ridge, maxFitIterations)
}

func fitLogisticIterations(rows []State, ridge float64, iterations int) ([]float64, error) {
	if len(rows) == 0 {
		return nil, ErrNoTrainingRows
	}
	homeWins := 0
	for _, row := range rows {
		if row.HomeWin {
			homeWins++
		}
	}
	if homeWins == 0 || homeWins == len(rows) {
		return nil, ErrSingleClass
	}
	beta := make([]float64, len(featureNames))
	rate := float64(homeWins) / float64(len(rows))
	beta[0] = math.Log(rate / (1 - rate))
	penalty := ridge * float64(len(rows))
	for range iterations {
		gradient, hessian := normalEquation(rows, beta, penalty)
		delta, err := solve(hessian, gradient)
		if err != nil {
			return nil, err
		}
		largest := 0.0
		for i := range beta {
			beta[i] += delta[i]
			largest = max(largest, math.Abs(delta[i]))
		}
		if largest < fitTolerance {
			return beta, nil
		}
	}
	return nil, fmt.Errorf("%w: fit did not converge after %d iterations", ErrInvalidModel, iterations)
}

func normalEquation(rows []State, beta []float64, penalty float64) ([]float64, [][]float64) {
	p := len(beta)
	gradient := make([]float64, p)
	hessian := make([][]float64, p)
	for i := range hessian {
		hessian[i] = make([]float64, p)
	}
	for _, row := range rows {
		x := features(row)
		probability := sigmoid(dot(beta, x))
		y := 0.0
		if row.HomeWin {
			y = 1
		}
		weight := probability * (1 - probability)
		for j := range p {
			gradient[j] += x[j] * (y - probability)
			for k := range p {
				hessian[j][k] += weight * x[j] * x[k]
			}
		}
	}
	for i := 1; i < p; i++ {
		gradient[i] -= penalty * beta[i]
		hessian[i][i] += penalty
	}
	return gradient, hessian
}

func solve(matrix [][]float64, vector []float64) ([]float64, error) {
	n := len(vector)
	a := make([][]float64, n)
	for i := range n {
		a[i] = append(slices.Clone(matrix[i]), vector[i])
	}
	for column := range n {
		pivot := column
		for row := column + 1; row < n; row++ {
			if math.Abs(a[row][column]) > math.Abs(a[pivot][column]) {
				pivot = row
			}
		}
		if math.Abs(a[pivot][column]) < minimumPivot {
			return nil, fmt.Errorf("%w: singular fit", ErrInvalidModel)
		}
		a[column], a[pivot] = a[pivot], a[column]
		for row := column + 1; row < n; row++ {
			factor := a[row][column] / a[column][column]
			for k := column; k <= n; k++ {
				a[row][k] -= factor * a[column][k]
			}
		}
	}
	result := make([]float64, n)
	for row := n - 1; row >= 0; row-- {
		sum := a[row][n]
		for k := row + 1; k < n; k++ {
			sum -= a[row][k] * result[k]
		}
		result[row] = sum / a[row][row]
	}
	return result, nil
}

func dot(a, b []float64) float64 {
	total := 0.0
	for i := range a {
		total += a[i] * b[i]
	}
	return total
}
func sigmoid(value float64) float64 {
	if value >= 0 {
		return 1 / (1 + math.Exp(-value))
	}
	e := math.Exp(value)
	return e / (1 + e)
}
func predictions(beta []float64, rows []State) []float64 {
	values := make([]float64, len(rows))
	for i, row := range rows {
		values[i] = sigmoid(dot(beta, features(row)))
	}
	return values
}

type calibrationBlock struct {
	lower, upper, count int
	sum                 float64
}

func isotonic(raw []float64, rows []State) []CalibrationStep {
	order := make([]int, len(raw))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		if raw[a] < raw[b] {
			return -1
		}
		if raw[a] > raw[b] {
			return 1
		}
		return a - b
	})
	blocks := make([]calibrationBlock, 0, len(order))
	for position := 0; position < len(order); {
		end := position
		sum := 0.0
		for end < len(order) && raw[order[end]] == raw[order[position]] {
			if rows[order[end]].HomeWin {
				sum++
			}
			end++
		}
		blocks = append(blocks, calibrationBlock{lower: position, upper: end - 1, count: end - position, sum: sum})
		for len(blocks) > 1 && blocks[len(blocks)-2].sum/float64(blocks[len(blocks)-2].count) > blocks[len(blocks)-1].sum/float64(blocks[len(blocks)-1].count) {
			last := blocks[len(blocks)-1]
			blocks = blocks[:len(blocks)-1]
			blocks[len(blocks)-1].upper = last.upper
			blocks[len(blocks)-1].count += last.count
			blocks[len(blocks)-1].sum += last.sum
		}
		position = end
	}
	steps := make([]CalibrationStep, len(blocks))
	for i, block := range blocks {
		steps[i] = CalibrationStep{Upper: raw[order[block.upper]], Value: block.sum / float64(block.count)}
	}
	steps[len(steps)-1].Upper = 1
	return steps
}

func (m Model) Predict(row State) (float64, error) {
	if m.Version != ModelVersion || len(m.Coefficients) != len(featureNames) || len(m.Calibration) == 0 {
		return 0, ErrInvalidModel
	}
	raw := sigmoid(dot(m.Coefficients, features(row)))
	for _, step := range m.Calibration {
		if raw <= step.Upper {
			return step.Value, nil
		}
	}
	return m.Calibration[len(m.Calibration)-1].Value, nil
}

func Evaluate(model Model, rows []State) (Metric, Metric, error) {
	if len(rows) == 0 {
		return Metric{}, Metric{}, ErrNoTrainingRows
	}
	values := make([]float64, len(rows))
	baseline := make([]float64, len(rows))
	for i, row := range rows {
		value, err := model.Predict(row)
		if err != nil {
			return Metric{}, Metric{}, err
		}
		values[i] = value
		baseline[i] = baselineProbability(row)
	}
	return metric(values, rows), metric(baseline, rows), nil
}

func baselineProbability(row State) float64 {
	logit := 0.12 + 0.75*float64(row.Score.Home-row.Score.Away)
	if row.Overtime {
		logit = 0.75 * float64(row.Score.Home-row.Score.Away)
	}
	return sigmoid(logit)
}

func metric(values []float64, rows []State) Metric {
	result := Metric{N: len(rows)}
	type bin struct {
		n, wins int
		sum     float64
	}
	bins := make([]bin, calibrationBins)
	for i, value := range values {
		y := 0.0
		if rows[i].HomeWin {
			y = 1
			result.HomeWins++
		}
		d := value - y
		result.Brier += d * d
		p := min(max(value, minimumProbability), 1-minimumProbability)
		result.LogLoss -= y*math.Log(p) + (1-y)*math.Log(1-p)
		index := min(int(value*calibrationBins), calibrationBins-1)
		bins[index].n++
		bins[index].wins += int(y)
		bins[index].sum += value
	}
	result.Brier /= float64(len(rows))
	result.LogLoss /= float64(len(rows))
	for _, b := range bins {
		if b.n > 0 {
			result.ECE += float64(b.n) * math.Abs(b.sum/float64(b.n)-float64(b.wins)/float64(b.n))
		}
	}
	result.ECE /= float64(len(rows))
	return result
}
