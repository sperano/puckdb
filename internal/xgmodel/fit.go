package xgmodel

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/canonhash"
	"github.com/sperano/puckdb/internal/xgfeature"
)

const (
	modelConstant      = "training_rate"
	modelDistance      = "distance_only"
	modelFull          = "event_model"
	maxFitIterations   = 50
	fitTolerance       = 1e-8
	maxLogit           = 35.0
	minPivot           = 1e-12
	maxLineSearchSteps = 20
)

type observation struct {
	row    xgfeature.Row
	y      float64
	gameID int64
}

func (c Config) validate() error {
	if math.IsNaN(c.Ridge) || math.IsInf(c.Ridge, 0) || c.Ridge <= 0 {
		return fmt.Errorf("%w: ridge must be positive and finite", ErrInvalidConfig)
	}
	if c.CalibrationBins < 2 || c.CalibrationBins > 50 {
		return fmt.Errorf("%w: calibration bins must be in [2, 50]", ErrInvalidConfig)
	}
	if c.BootstrapSamples < 0 || c.BootstrapSamples > 10000 {
		return fmt.Errorf("%w: bootstrap samples must be in [0, 10000]", ErrInvalidConfig)
	}
	if c.SparseThreshold <= 0 {
		return fmt.Errorf("%w: sparse threshold must be positive", ErrInvalidConfig)
	}
	return nil
}

// Validate checks model fitting and reporting bounds.
func (c Config) Validate() error { return c.validate() }

func prepare(train []SeasonDataset, holdout SeasonDataset) ([]SeasonDataset, []observation, []observation, error) {
	ordered := slices.Clone(train)
	slices.SortFunc(ordered, func(a, b SeasonDataset) int { return cmp.Compare(a.Season, b.Season) })
	seen := map[int32]bool{}
	for _, season := range append(slices.Clone(ordered), holdout) {
		if season.Dataset.Version != xgfeature.Version {
			return nil, nil, nil, fmt.Errorf("%w: season %d has %q", ErrFeatureVersion, season.Season, season.Dataset.Version)
		}
		if season.Dataset.SourceHash == "" {
			return nil, nil, nil, fmt.Errorf("season %d has no feature source hash", season.Season)
		}
		for _, row := range season.Dataset.Rows {
			if row.Season != season.Season {
				return nil, nil, nil, fmt.Errorf("season %d contains row from season %d", season.Season, row.Season)
			}
		}
	}
	for _, season := range ordered {
		if season.Season >= holdout.Season {
			return nil, nil, nil, fmt.Errorf("%w: training %d, holdout %d", ErrTemporalLeakage, season.Season, holdout.Season)
		}
		if seen[season.Season] {
			return nil, nil, nil, fmt.Errorf("duplicate training season %d", season.Season)
		}
		if !slices.ContainsFunc(season.Dataset.Rows, func(row xgfeature.Row) bool { return row.Eligible }) {
			return nil, nil, nil, fmt.Errorf("%w: season %d has no eligible rows", ErrNoTrainingRows, season.Season)
		}
		seen[season.Season] = true
	}
	training := observations(ordered)
	validation := observations([]SeasonDataset{holdout})
	if len(training) == 0 {
		return nil, nil, nil, ErrNoTrainingRows
	}
	if len(validation) == 0 {
		return nil, nil, nil, ErrNoHoldoutRows
	}
	return ordered, training, validation, nil
}

func observations(datasets []SeasonDataset) []observation {
	var result []observation
	for _, dataset := range datasets {
		for _, row := range dataset.Dataset.Rows {
			if row.Eligible {
				result = append(result, observation{row: row, y: boolFloat(row.IsGoal), gameID: row.GameID})
			}
		}
	}
	return result
}

func fitModel(kind string, train []observation, seasons []SeasonDataset, ridge float64) (Model, error) {
	names := fullFeatureNames()
	if kind == modelDistance {
		names = distanceFeatureNames()
	}
	x := make([][]float64, len(train))
	goals := 0
	for i, item := range train {
		var err error
		x[i], err = features(item.row, kind)
		if err != nil {
			return Model{}, err
		}
		if item.y == 1 {
			goals++
		}
	}
	if goals == 0 || goals == len(train) {
		return Model{}, ErrSingleClass
	}
	beta, err := logisticIRLS(x, train, ridge)
	if err != nil {
		return Model{}, fmt.Errorf("fit %s: %w", kind, err)
	}
	model := Model{Version: Version, FeatureVersion: xgfeature.Version, Kind: kind,
		FeatureNames: names, Coefficients: beta, Ridge: ridge}
	for _, season := range seasons {
		model.TrainingSeasons = append(model.TrainingSeasons, season.Season)
		model.SourceHashes = append(model.SourceHashes, season.Dataset.SourceHash)
		model.TrainingCutoff = max(model.TrainingCutoff, season.Dataset.SourceMaxGameDate)
	}
	identity := model
	model.Hash, err = canonhash.Versioned(Version, identity)
	if err != nil {
		return Model{}, fmt.Errorf("hash %s: %w", kind, err)
	}
	return model, nil
}

// FitEvent fits the production event model from complete, ordered seasons.
// The caller chooses the scoring season; this function records the latest
// training cutoff so a publisher can enforce that the model predates it.
func FitEvent(train []SeasonDataset, ridge float64) (Model, error) {
	if math.IsNaN(ridge) || math.IsInf(ridge, 0) || ridge <= 0 {
		return Model{}, fmt.Errorf("%w: ridge must be positive and finite", ErrInvalidConfig)
	}
	ordered := slices.Clone(train)
	slices.SortFunc(ordered, func(a, b SeasonDataset) int { return cmp.Compare(a.Season, b.Season) })
	seen := make(map[int32]bool, len(ordered))
	for _, season := range ordered {
		if seen[season.Season] {
			return Model{}, fmt.Errorf("duplicate training season %d", season.Season)
		}
		seen[season.Season] = true
		if season.Dataset.Version != xgfeature.Version {
			return Model{}, fmt.Errorf("%w: season %d has %q", ErrFeatureVersion, season.Season, season.Dataset.Version)
		}
		if season.Dataset.SourceHash == "" {
			return Model{}, fmt.Errorf("season %d has no feature source hash", season.Season)
		}
		for _, row := range season.Dataset.Rows {
			if row.Season != season.Season {
				return Model{}, fmt.Errorf("season %d contains row from season %d", season.Season, row.Season)
			}
		}
	}
	rows := observations(ordered)
	if len(rows) == 0 {
		return Model{}, ErrNoTrainingRows
	}
	return fitModel(modelFull, rows, ordered, ridge)
}

func logisticIRLS(x [][]float64, rows []observation, ridge float64) ([]float64, error) {
	p := len(x[0])
	beta := make([]float64, p)
	penalty := ridge * float64(len(rows))
	active := make([][]int, len(x))
	for index, values := range x {
		active[index] = nonzeroIndexes(values)
	}
	rate := meanOutcome(rows)
	beta[0] = math.Log(rate / (1 - rate))
	for range maxFitIterations {
		objective := logisticObjective(beta, x, rows, penalty)
		gradient, hessian := normalEquation(beta, x, rows, active, penalty)
		delta, err := solve(hessian, gradient)
		if err != nil {
			return nil, err
		}
		largestDelta := 0.0
		for _, value := range delta {
			largestDelta = max(largestDelta, math.Abs(value))
		}
		if largestDelta < fitTolerance {
			return beta, nil
		}
		candidate, step, accepted := lineSearch(beta, delta, objective, x, rows, penalty)
		if !accepted {
			return beta, nil
		}
		largest := 0.0
		for j := range beta {
			beta[j] = candidate[j]
			largest = max(largest, math.Abs(step*delta[j]))
		}
		if largest < fitTolerance {
			return beta, nil
		}
	}
	return beta, nil
}

func normalEquation(beta []float64, x [][]float64, rows []observation, active [][]int, penalty float64) ([]float64, [][]float64) {
	p := len(beta)
	gradient, hessian := make([]float64, p), make([][]float64, p)
	for index := range p {
		hessian[index] = make([]float64, p)
	}
	for i, values := range x {
		probability := sigmoid(dot(beta, values))
		weight := probability * (1 - probability)
		for _, j := range active[i] {
			gradient[j] += values[j] * (rows[i].y - probability)
			for _, k := range active[i] {
				if k > j {
					break
				}
				hessian[j][k] += weight * values[j] * values[k]
			}
		}
	}
	for j := range p {
		for k := 0; k < j; k++ {
			hessian[k][j] = hessian[j][k]
		}
		if j > 0 {
			gradient[j] -= penalty * beta[j]
			hessian[j][j] += penalty
		}
	}
	return gradient, hessian
}

func lineSearch(beta, delta []float64, objective float64, x [][]float64, rows []observation, penalty float64) ([]float64, float64, bool) {
	step, candidate := 1.0, slices.Clone(beta)
	for range maxLineSearchSteps {
		for index := range beta {
			candidate[index] = beta[index] + step*delta[index]
		}
		if logisticObjective(candidate, x, rows, penalty) >= objective {
			return candidate, step, true
		}
		step /= 2
	}
	return candidate, step, false
}

func logisticObjective(beta []float64, x [][]float64, rows []observation, penalty float64) float64 {
	objective := 0.0
	for index, values := range x {
		logit := dot(beta, values)
		if rows[index].y == 1 {
			objective -= softplus(-logit)
		} else {
			objective -= softplus(logit)
		}
	}
	for index := 1; index < len(beta); index++ {
		objective -= penalty * beta[index] * beta[index] / 2
	}
	return objective
}

func softplus(value float64) float64 {
	if value > maxLogit {
		return value
	}
	return math.Log1p(math.Exp(value))
}

func nonzeroIndexes(values []float64) []int {
	result := make([]int, 0, len(values))
	for index, value := range values {
		if value != 0 {
			result = append(result, index)
		}
	}
	return result
}

func solve(matrix [][]float64, right []float64) ([]float64, error) {
	n := len(right)
	a := make([][]float64, n)
	for i := range n {
		a[i] = append(slices.Clone(matrix[i]), right[i])
	}
	for column := range n {
		pivot := column
		for row := column + 1; row < n; row++ {
			if math.Abs(a[row][column]) > math.Abs(a[pivot][column]) {
				pivot = row
			}
		}
		if math.Abs(a[pivot][column]) < minPivot {
			return nil, errors.New("singular information matrix")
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
		value := a[row][n]
		for column := row + 1; column < n; column++ {
			value -= a[row][column] * result[column]
		}
		result[row] = value / a[row][row]
	}
	return result, nil
}

func (m Model) Predict(featureVersion string, row xgfeature.Row) (float64, error) {
	if featureVersion != m.FeatureVersion {
		return 0, fmt.Errorf("%w: model %q, dataset %q", ErrFeatureVersion, m.FeatureVersion, featureVersion)
	}
	values, err := features(row, m.Kind)
	if err != nil {
		return 0, err
	}
	if len(values) != len(m.Coefficients) {
		return 0, fmt.Errorf("model coefficient count %d does not match feature count %d", len(m.Coefficients), len(values))
	}
	return sigmoid(dot(m.Coefficients, values)), nil
}

func dot(a, b []float64) float64 {
	total := 0.0
	for i := range a {
		total += a[i] * b[i]
	}
	return total
}

func sigmoid(value float64) float64 {
	value = min(max(value, -maxLogit), maxLogit)
	return 1 / (1 + math.Exp(-value))
}

func meanOutcome(rows []observation) float64 {
	total := 0.0
	for _, row := range rows {
		total += row.y
	}
	return total / float64(len(rows))
}
