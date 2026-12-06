package simulation

import (
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/sperano/puckdb/internal/canonhash"
)

// ExperimentSpecVersion versions the stored ExperimentSpec shape and the
// way a batch expands it into runs (ExperimentSpec.Runs). Bump it when the
// same spec would give other runs or pools; it prefixes the spec hash.
const ExperimentSpecVersion = 1

// Experiment batch bounds (wiki puckdb/simulation-experiments.md). They
// bound the compute one batch may ask for; spend is bounded separately by
// the batch's ExperimentBudget.
const (
	// MaxExperimentRuns caps seasons × seeds × draft rotations × variants.
	MaxExperimentRuns = 200
	// MaxExperimentArms caps the teams of each pool.
	MaxExperimentArms = 12
	// MaxExperimentVariants caps the pool-level configurations compared.
	MaxExperimentVariants = 8
	// MaxExperimentConcurrentRuns caps the pools a batch runs at once.
	MaxExperimentConcurrentRuns = 4
	// DefaultExperimentConcurrentRuns is used when the spec gives none.
	DefaultExperimentConcurrentRuns = 1
	// MaxExperimentAttemptsPerRun caps the pools one run may start, over
	// every execution of its batch.
	MaxExperimentAttemptsPerRun = 5
	// DefaultExperimentAttemptsPerRun is used when the spec gives none:
	// the first attempt and one retry by a resume.
	DefaultExperimentAttemptsPerRun = 2
	// MaxExperimentErrorBytes bounds a stored attempt or batch error.
	MaxExperimentErrorBytes = 2000
	// DefaultExperimentVariant names the single variant of a spec that
	// lists none.
	DefaultExperimentVariant = "default"
)

// ExperimentSpec is a batch's normalized, immutable input, stored as
// sim_experiment_batches.spec. Every field is already validated and
// defaulted (internal/graph builds it).
type ExperimentSpec struct {
	Seasons []int32 `json:"seasons"`
	Seeds   []int64 `json:"seeds"`
	// DraftRotations: 1..len(Arms). Rotation r drafts arm (i+r) mod n at
	// position i, so len(Arms) rotations give every arm every position.
	DraftRotations int                 `json:"draft_rotations"`
	Pool           ExperimentPool      `json:"pool"`
	Arms           []ExperimentArm     `json:"arms"`
	Variants       []ExperimentVariant `json:"variants"`
	Budget         ExperimentBudget    `json:"budget"`
}

// ExperimentPool is the pool configuration every run shares, before its
// variant's overrides.
type ExperimentPool struct {
	Categories      []string           `json:"categories"`
	RosterPositions map[RosterSlot]int `json:"roster_positions"`
	WaiverDays      int                `json:"waiver_days"`
	DraftRounds     int                `json:"draft_rounds"`
	StopAfter       StopAfter          `json:"stop_after"`
	MaxSeasonDays   int                `json:"max_season_days"`
	LineupMode      LineupMode         `json:"lineup_mode"`
	TurnCadence     TurnCadence        `json:"turn_cadence"`
	ResearchTools   bool               `json:"research_tools"`
}

// ExperimentArm is one team of every pool of the batch.
type ExperimentArm struct {
	Name  string          `json:"name"`
	Agent ExperimentAgent `json:"agent"`
}

// ExperimentAgent is the sim_agents configuration of an arm.
type ExperimentAgent struct {
	Provider       string   `json:"provider"`
	Model          string   `json:"model"`
	Strategy       string   `json:"strategy"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	Temperature    *float64 `json:"temperature,omitempty"`
	APIBase        string   `json:"api_base"`
	MaxTokens      int      `json:"max_tokens"`
}

// ExperimentVariant is one pool-level configuration compared over the
// same grid, fully resolved (no override left unset).
type ExperimentVariant struct {
	Name          string      `json:"name"`
	LineupMode    LineupMode  `json:"lineup_mode"`
	TurnCadence   TurnCadence `json:"turn_cadence"`
	ResearchTools bool        `json:"research_tools"`
}

// ExperimentBudget bounds a batch's spend and concurrency.
type ExperimentBudget struct {
	MaxCostUSD        float64 `json:"max_cost_usd"`
	MaxCostUSDPerRun  float64 `json:"max_cost_usd_per_run"`
	MaxConcurrentRuns int     `json:"max_concurrent_runs"`
	MaxAttemptsPerRun int     `json:"max_attempts_per_run"`
}

// ExperimentRunPlan is one cell of the grid.
type ExperimentRunPlan struct {
	Index    int
	Season   int32
	Seed     int64
	Rotation int
	Variant  string
	// ArmOrder lists the arm names by draft position.
	ArmOrder []string
}

// RunCount is the number of runs Runs returns.
func (s ExperimentSpec) RunCount() int {
	return len(s.Seasons) * len(s.Seeds) * s.DraftRotations * len(s.Variants)
}

// Runs expands the grid, variants innermost: the variants of one season,
// seed and rotation are adjacent and share seed and draft order, so a
// batch stopped by its budget leaves complete pairs first.
func (s ExperimentSpec) Runs() []ExperimentRunPlan {
	runs := make([]ExperimentRunPlan, 0, s.RunCount())
	for _, season := range s.Seasons {
		for _, seed := range s.Seeds {
			for rotation := range s.DraftRotations {
				order := s.ArmOrder(rotation)
				for _, variant := range s.Variants {
					runs = append(runs, ExperimentRunPlan{
						Index:    len(runs),
						Season:   season,
						Seed:     seed,
						Rotation: rotation,
						Variant:  variant.Name,
						ArmOrder: order,
					})
				}
			}
		}
	}
	return runs
}

// ArmOrder is the arm names by draft position under rotation.
func (s ExperimentSpec) ArmOrder(rotation int) []string {
	n := len(s.Arms)
	order := make([]string, n)
	for pos := range n {
		order[pos] = s.Arms[(pos+rotation)%n].Name
	}
	return order
}

// Hash is the spec's canonical identity (canonhash.Versioned under
// ExperimentSpecVersion): a retried create compares it to tell a repeat
// from a different batch under the same name.
func (s ExperimentSpec) Hash() (string, error) {
	return canonhash.Versioned(strconv.Itoa(ExperimentSpecVersion), s)
}

// Variant returns the named variant.
func (s ExperimentSpec) Variant(name string) (ExperimentVariant, error) {
	for _, v := range s.Variants {
		if v.Name == name {
			return v, nil
		}
	}
	return ExperimentVariant{}, fmt.Errorf("simulation: experiment variant %q not in spec", name)
}

// Arm returns the named arm.
func (s ExperimentSpec) Arm(name string) (ExperimentArm, error) {
	for _, a := range s.Arms {
		if a.Name == name {
			return a, nil
		}
	}
	return ExperimentArm{}, fmt.Errorf("simulation: experiment arm %q not in spec", name)
}

// truncateError bounds an error text to MaxExperimentErrorBytes without
// splitting a UTF-8 sequence.
func truncateError(s string) string {
	if len(s) <= MaxExperimentErrorBytes {
		return s
	}
	cut := MaxExperimentErrorBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
