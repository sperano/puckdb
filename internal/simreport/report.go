package simreport

import "time"

// Report is one batch's report.
type Report struct {
	Version     int           `json:"version"`
	Batch       BatchSummary  `json:"batch"`
	Runs        RunAccounting `json:"runs"`
	Outcomes    []ArmOutcome  `json:"outcomes"`
	Contrasts   []Contrast    `json:"arm_contrasts"`
	Ablations   []Ablation    `json:"ablations"`
	Costs       CostReport    `json:"costs"`
	Tools       []ArmTools    `json:"tools"`
	Leakage     Leakage       `json:"leakage"`
	Protocol    []string      `json:"prospective_protocol"`
	Assumptions []string      `json:"assumptions"`
}

// BatchSummary identifies the batch and the builds behind its results.
type BatchSummary struct {
	ID           int32     `json:"id"`
	Name         string    `json:"name"`
	Status       string    `json:"status"`
	SpecHash     string    `json:"spec_hash"`
	SpecVersion  int32     `json:"spec_version"`
	BuildVersion string    `json:"build_version"`
	CreatedAt    time.Time `json:"created_at"`
	// ResultBuilds lists the distinct worker builds of the result
	// attempts, sorted.
	ResultBuilds []string `json:"result_builds"`
	// ReferenceArm and ReferenceVariant are the spec's first arm and
	// variant, which contrasts and ablations compare against.
	ReferenceArm     string `json:"reference_arm"`
	ReferenceVariant string `json:"reference_variant"`
}

// RunAccounting separates the results from every other run.
type RunAccounting struct {
	Planned int `json:"planned"`
	// Results counts the complete runs whose pool has final standings.
	Results int `json:"results"`
	// ByStatus counts every run by status.
	ByStatus map[string]int `json:"by_status"`
	// Excluded lists every run that is not a result, in index order.
	Excluded []ExcludedRun `json:"excluded"`
}

// ExcludedRun is a run left out of the results, and why.
type ExcludedRun struct {
	Index    int    `json:"index"`
	Season   int32  `json:"season"`
	Seed     int64  `json:"seed"`
	Rotation int    `json:"rotation"`
	Variant  string `json:"variant"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
	// Reason: the run's status, or "no final standings" for a complete
	// run whose pool stopped before the season (stopAfter).
	Reason    string `json:"reason"`
	LastError string `json:"last_error,omitempty"`
}

// ArmOutcome is one arm's final roto points under one variant, over the
// variant's results.
type ArmOutcome struct {
	Variant string   `json:"variant"`
	Arm     string   `json:"arm"`
	Points  Estimate `json:"roto_points"`
	// MeanRank: 1 = first, ties sharing the mean of their ranks.
	MeanRank float64 `json:"mean_rank"`
	// Wins sums the arm's shares of first place (1/k for a k-way tie).
	Wins float64 `json:"wins"`
}

// Contrast is a paired difference of final roto points. In an arm
// contrast, Estimate is over the pairs (Arm − Against) of Variant, each
// pair from the same seeded pool. In an ablation, Against is the reference
// variant and Estimate is over the pairs (Arm under Variant − Arm under
// Against), each pair from the same season, seed and draft rotation.
type Contrast struct {
	Variant  string   `json:"variant"`
	Arm      string   `json:"arm"`
	Against  string   `json:"against"`
	Estimate Estimate `json:"difference"`
}

// Ablation compares a variant with the reference variant, per arm.
type Ablation struct {
	Variant string `json:"variant"`
	Against string `json:"against"`
	// Changes names each pool setting that differs, as "setting: from →
	// to".
	Changes []string `json:"changes"`
	// ToolAblation: the variants differ in research tools.
	ToolAblation bool       `json:"tool_ablation"`
	Arms         []Contrast `json:"arms"`
}
