package graph

import (
	"fmt"
	"math"
	"strings"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/worker/simulation"
)

// minExperimentAttempts and minExperimentConcurrency are the smallest
// budget settings createSimExperimentBatch accepts.
const (
	minExperimentAttempts    = 1
	minExperimentConcurrency = 1
	minExperimentRotations   = 1
)

// microDollarsPerUSD scales a USD amount to the six fractional digits the
// NUMERIC budget columns store (pgconv.NumericFromFloat); the smallest
// budget amount accepted is one micro-dollar, so the stored amount stays
// positive.
const microDollarsPerUSD = 1e6

// SimExperimentConfigError lists every rejected field of one
// createSimExperimentBatch input, in input order; Field is the GraphQL
// input path, also the YAML key of `puckdb sim batch create --config`.
type SimExperimentConfigError struct {
	Fields []*SimPoolFieldError
}

func (e *SimExperimentConfigError) Error() string {
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Error()
	}
	return "invalid sim experiment config: " + strings.Join(parts, "; ")
}

// Unwrap exposes each field error to errors.Is / errors.As.
func (e *SimExperimentConfigError) Unwrap() []error {
	out := make([]error, len(e.Fields))
	for i, f := range e.Fields {
		out[i] = f
	}
	return out
}

// ValidateCreateSimExperimentBatchInput checks a createSimExperimentBatch
// input without touching the database (the seasons are looked up at
// creation). Every rejected field is reported in one
// *SimExperimentConfigError.
func ValidateCreateSimExperimentBatchInput(input model.CreateSimExperimentBatchInput) error {
	_, err := buildExperimentSpec(input)
	return err
}

// buildExperimentSpec validates input and returns the normalized spec the
// batch stores: defaults applied, providers kept as given (lowercased at
// pool creation), every variant resolved against the pool's settings.
func buildExperimentSpec(input model.CreateSimExperimentBatchInput) (simulation.ExperimentSpec, error) {
	v := &simPoolValidator{}
	if strings.TrimSpace(input.Name) == "" {
		v.failf("name", "required")
	}
	spec := simulation.ExperimentSpec{
		Seasons: v.experimentSeasons(input.Seasons),
		Seeds:   v.experimentSeeds(input.Seeds),
		Arms:    v.experimentArms(input.Arms),
	}
	spec.DraftRotations = v.draftRotations(input.DraftRotations, len(input.Arms))
	spec.Budget = v.experimentBudget(input.Budget)
	pool, poolOK := v.experimentPool(input.Pool)
	spec.Pool = pool
	spec.Variants = v.experimentVariants(input.Variants, pool, poolOK)
	if n := spec.RunCount(); len(v.fields) == 0 && n > simulation.MaxExperimentRuns {
		v.failf("seasons", "%d seasons x %d seeds x %d draft rotations x %d variants = %d runs, more than %d",
			len(spec.Seasons), len(spec.Seeds), spec.DraftRotations, len(spec.Variants), n, simulation.MaxExperimentRuns)
	}
	if len(v.fields) > 0 {
		return simulation.ExperimentSpec{}, &SimExperimentConfigError{Fields: v.fields}
	}
	return spec, nil
}

// experimentSeasons requires at least one season, each a positive int32,
// listed once.
func (v *simPoolValidator) experimentSeasons(seasons []int) []int32 {
	if len(seasons) == 0 {
		v.failf("seasons", "at least one season required")
	}
	out := make([]int32, 0, len(seasons))
	seen := map[int]bool{}
	for i, s := range seasons {
		field := fmt.Sprintf("seasons[%d]", i)
		switch {
		case s < 1 || s > math.MaxInt32:
			v.failf(field, "%d out of range [1, %d]", s, math.MaxInt32)
		case seen[s]:
			v.failf(field, "season %d listed twice", s)
		default:
			out = append(out, int32(s))
		}
		seen[s] = true
	}
	return out
}

// experimentSeeds requires at least one seed, each non-negative, listed
// once (a repeated seed would repeat runs).
func (v *simPoolValidator) experimentSeeds(seeds []int) []int64 {
	if len(seeds) == 0 {
		v.failf("seeds", "at least one seed required")
	}
	out := make([]int64, 0, len(seeds))
	seen := map[int]bool{}
	for i, s := range seeds {
		field := fmt.Sprintf("seeds[%d]", i)
		switch {
		case s < 0 || s > math.MaxInt32:
			v.failf(field, "%d out of range [0, %d]", s, math.MaxInt32)
		case seen[s]:
			v.failf(field, "seed %d listed twice", s)
		default:
			out = append(out, int64(s))
		}
		seen[s] = true
	}
	return out
}

// experimentArms checks the arm count, names and each agent as
// createSimPool checks its agents.
func (v *simPoolValidator) experimentArms(arms []*model.SimExperimentArmInput) []simulation.ExperimentArm {
	if len(arms) < minSimAgents || len(arms) > simulation.MaxExperimentArms {
		v.failf("arms", "%d arms out of range [%d, %d]", len(arms), minSimAgents, simulation.MaxExperimentArms)
	}
	out := make([]simulation.ExperimentArm, 0, len(arms))
	seen := map[string]bool{}
	for i, a := range arms {
		field := fmt.Sprintf("arms[%d]", i)
		if a == nil {
			v.failf(field, "required")
			continue
		}
		name := strings.TrimSpace(a.Name)
		switch {
		case name == "":
			v.failf(field+".name", "required")
		case seen[name]:
			v.failf(field+".name", "arm %q listed twice", name)
		}
		seen[name] = true
		if a.Agent == nil {
			v.failf(field+".agent", "required")
			continue
		}
		v.agent(field+".agent", a.Agent)
		out = append(out, simulation.ExperimentArm{Name: name, Agent: experimentAgent(a.Agent)})
	}
	return out
}

func experimentAgent(a *model.CreateSimAgentInput) simulation.ExperimentAgent {
	return simulation.ExperimentAgent{
		Provider:       a.Provider,
		Model:          a.Model,
		Strategy:       a.Strategy,
		TimeoutSeconds: derefInt(a.TimeoutSeconds),
		Temperature:    a.Temperature,
		APIBase:        derefString(a.APIBase),
		MaxTokens:      derefInt(a.MaxTokens),
	}
}

// draftRotations defaults to the arm count and must lie in [1, arms].
func (v *simPoolValidator) draftRotations(rotations *int, arms int) int {
	if rotations == nil {
		return arms
	}
	if arms >= minExperimentRotations && (*rotations < minExperimentRotations || *rotations > arms) {
		v.failf("draftRotations", "%d out of range [%d, %d] (the number of arms)", *rotations, minExperimentRotations, arms)
	}
	return *rotations
}

// experimentBudget checks the spend caps and the run bounds, applying the
// defaults.
func (v *simPoolValidator) experimentBudget(b *model.SimExperimentBudgetInput) simulation.ExperimentBudget {
	if b == nil {
		v.failf("budget", "required")
		return simulation.ExperimentBudget{}
	}
	out := simulation.ExperimentBudget{
		MaxCostUSD:        roundMicroDollars(b.MaxCostUsd),
		MaxCostUSDPerRun:  roundMicroDollars(b.MaxCostUsdPerRun),
		MaxConcurrentRuns: simulation.DefaultExperimentConcurrentRuns,
		MaxAttemptsPerRun: simulation.DefaultExperimentAttemptsPerRun,
	}
	totalOK := v.budgetAmount("budget.maxCostUsd", b.MaxCostUsd, out.MaxCostUSD)
	if v.budgetAmount("budget.maxCostUsdPerRun", b.MaxCostUsdPerRun, out.MaxCostUSDPerRun) &&
		totalOK && out.MaxCostUSDPerRun > out.MaxCostUSD {
		v.failf("budget.maxCostUsdPerRun", "%v exceeds maxCostUsd %v", b.MaxCostUsdPerRun, b.MaxCostUsd)
	}
	if b.MaxConcurrentRuns != nil {
		out.MaxConcurrentRuns = *b.MaxConcurrentRuns
		v.boundedInt("budget.maxConcurrentRuns", out.MaxConcurrentRuns, minExperimentConcurrency, simulation.MaxExperimentConcurrentRuns)
	}
	if b.MaxAttemptsPerRun != nil {
		out.MaxAttemptsPerRun = *b.MaxAttemptsPerRun
		v.boundedInt("budget.maxAttemptsPerRun", out.MaxAttemptsPerRun, minExperimentAttempts, simulation.MaxExperimentAttemptsPerRun)
	}
	return out
}

// budgetAmount checks one USD amount, given as raw and as stored
// (rounded): finite and at least one micro-dollar once rounded. A finite
// amount too large to scale to micro-dollars rounds to +Inf.
func (v *simPoolValidator) budgetAmount(field string, raw, rounded float64) bool {
	switch {
	case math.IsInf(raw, 0) || math.IsNaN(raw) || rounded <= 0:
		v.failf(field, "%v must be a number of at least %v", raw, 1/microDollarsPerUSD)
		return false
	case math.IsInf(rounded, 0):
		v.failf(field, "%v is too large", raw)
		return false
	}
	return true
}

// roundMicroDollars rounds a USD amount to six fractional digits, as the
// NUMERIC columns store it, so the spec and the batch row agree.
func roundMicroDollars(f float64) float64 {
	return math.Round(f*microDollarsPerUSD) / microDollarsPerUSD
}

func (v *simPoolValidator) boundedInt(field string, value, minimum, maximum int) {
	if value < minimum || value > maximum {
		v.failf(field, "%d out of range [%d, %d]", value, minimum, maximum)
	}
}
