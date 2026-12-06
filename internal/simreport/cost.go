package simreport

import (
	"strings"

	"github.com/sperano/puckdb/internal/worker/simulation"
)

// CostReport is the batch's inference spend, results apart from the
// rest, with every turn whose cost is unknown counted.
type CostReport struct {
	// BudgetUSD is the batch's cap.
	BudgetUSD float64 `json:"budget_usd"`
	// TotalSpendUSD is every attempt's pool spend.
	TotalSpendUSD float64 `json:"total_spend_usd"`
	// ResultSpendUSD is the result attempts' spend, ExcludedSpendUSD
	// every other attempt's (failed, cancelled, paused, running, and
	// complete runs without standings).
	ResultSpendUSD   float64 `json:"result_spend_usd"`
	ExcludedSpendUSD float64 `json:"excluded_spend_usd"`
	// ExcludedUnknownCostTurns counts the turns of excluded attempts
	// whose cost is unknown, so ExcludedSpendUSD is a lower bound when
	// it is not zero.
	ExcludedUnknownCostTurns int       `json:"excluded_unknown_cost_turns"`
	Arms                     []ArmCost `json:"arms"`
}

// ArmCost is one arm's inference under one variant, over the results.
type ArmCost struct {
	Variant  string `json:"variant"`
	Arm      string `json:"arm"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Runs     int    `json:"runs"`
	Turns    int    `json:"turns"`
	Errored  int    `json:"errored_turns"`
	Skipped  int    `json:"skipped_turns"`
	// UnknownCostTurns: turns that called (or may have called) a model
	// whose cost was not recorded; KnownCostUSD and CostPerRun are then
	// lower bounds.
	UnknownCostTurns int     `json:"unknown_cost_turns"`
	KnownCostUSD     float64 `json:"known_cost_usd"`
	// CostPerRun is the known cost per result run.
	CostPerRun          Estimate `json:"cost_per_run_usd"`
	PromptTokens        int64    `json:"prompt_tokens"`
	CompletionTokens    int64    `json:"completion_tokens"`
	CacheCreationTokens int64    `json:"cache_creation_tokens"`
	CacheReadTokens     int64    `json:"cache_read_tokens"`
	// MeanLatencyMs is per turn; 0 without turns.
	MeanLatencyMs float64 `json:"mean_latency_ms"`
}

// costKnown reports whether turns of this provider, model, status and
// recorded zero-or-not cost have a known cost. A skipped turn and a
// baseline policy call no model (known zero); a claude-code turn's cost
// is what the CLI reported, so a zero means none was; an Ollama model
// runs on unpriced local compute; a priced model's recorded cost is the
// price table's; anything else recorded zero is unpriced.
func costKnown(provider, model, status string, zeroCost bool) bool {
	if status == turnSkipped {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case simulation.ProviderBaseline:
		return true
	case simulation.ProviderClaudeCode:
		return !zeroCost
	case simulation.PricingProviderOllama:
		return false
	}
	if _, ok := simulation.LookupPricing(provider, model); ok {
		return true
	}
	return !zeroCost
}

// costs builds the cost report: arm rows over the results' turns, spend
// split between result and excluded attempts.
func costs(in Input, results []result, variants, arms []string) CostReport {
	rep := CostReport{BudgetUSD: in.Spec.Budget.MaxCostUSD, Arms: make([]ArmCost, 0, len(variants)*len(arms))}
	byPool := map[int32]result{}
	for _, r := range results {
		byPool[r.attempt.PoolID] = r
		rep.ResultSpendUSD += r.attempt.CostUSD
	}
	for _, r := range in.Runs {
		for _, a := range r.Attempts {
			rep.TotalSpendUSD += a.CostUSD
		}
	}
	rep.ExcludedSpendUSD = rep.TotalSpendUSD - rep.ResultSpendUSD
	acc := newCostAccumulator(in.Spec, results, variants, arms)
	for _, t := range in.Turns {
		known := costKnown(t.Provider, t.Model, t.Status, t.ZeroCost)
		res, ok := byPool[t.PoolID]
		if !ok {
			if !known {
				rep.ExcludedUnknownCostTurns += t.Turns
			}
			continue
		}
		acc.add(res, t, known)
	}
	for _, v := range variants {
		for _, arm := range arms {
			rep.Arms = append(rep.Arms, acc.row(armKey{variant: v, arm: arm}, results))
		}
	}
	return rep
}

// costAccumulator sums the results' turns per arm and variant, and each
// arm's known cost per result pool.
type costAccumulator struct {
	rows   map[armKey]*ArmCost
	perRun map[armKey]map[int32]float64
}

func newCostAccumulator(spec simulation.ExperimentSpec, results []result, variants, arms []string) costAccumulator {
	acc := costAccumulator{rows: map[armKey]*ArmCost{}, perRun: map[armKey]map[int32]float64{}}
	for _, v := range variants {
		for _, arm := range arms {
			k := armKey{variant: v, arm: arm}
			acc.rows[k] = newArmCost(spec, v, arm)
			acc.perRun[k] = map[int32]float64{}
		}
	}
	for _, r := range results {
		for _, arm := range arms {
			k := armKey{variant: r.run.Variant, arm: arm}
			acc.rows[k].Runs++
			acc.perRun[k][r.attempt.PoolID] = 0
		}
	}
	return acc
}

func (acc costAccumulator) add(res result, t TurnUsage, known bool) {
	k := armKey{variant: res.run.Variant, arm: res.arms[t.AgentID]}
	row, ok := acc.rows[k]
	if !ok {
		return
	}
	addTurns(row, t, known)
	if known {
		acc.perRun[k][t.PoolID] += t.CostUSD
	}
}

// row finishes one arm's row: cost per run over the results, mean
// latency per turn.
func (acc costAccumulator) row(k armKey, results []result) ArmCost {
	row := *acc.rows[k]
	row.CostPerRun = estimate(poolValues(acc.perRun[k], results))
	if row.Turns > 0 {
		row.MeanLatencyMs /= float64(row.Turns)
	}
	return row
}

// armKey identifies an arm under a variant.
type armKey struct{ variant, arm string }

func newArmCost(spec simulation.ExperimentSpec, variant, arm string) *ArmCost {
	row := &ArmCost{Variant: variant, Arm: arm}
	if a, err := spec.Arm(arm); err == nil {
		row.Provider, row.Model = a.Agent.Provider, a.Agent.Model
	}
	return row
}

// addTurns adds t to row; MeanLatencyMs holds the latency sum until
// costs divides it.
func addTurns(row *ArmCost, t TurnUsage, known bool) {
	row.Turns += t.Turns
	switch t.Status {
	case turnSkipped:
		row.Skipped += t.Turns
	case turnErrored:
		row.Errored += t.Turns
	}
	if known {
		row.KnownCostUSD += t.CostUSD
	} else {
		row.UnknownCostTurns += t.Turns
	}
	row.PromptTokens += t.PromptTokens
	row.CompletionTokens += t.CompletionTokens
	row.CacheCreationTokens += t.CacheCreationTokens
	row.CacheReadTokens += t.CacheReadTokens
	row.MeanLatencyMs += float64(t.LatencyMs)
}

// poolValues lists m's values in the results' run order.
func poolValues(m map[int32]float64, results []result) []float64 {
	var out []float64
	for _, r := range results {
		if v, ok := m[r.attempt.PoolID]; ok {
			out = append(out, v)
		}
	}
	return out
}
