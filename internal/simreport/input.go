// Package simreport reports a strategy lab experiment batch (wiki
// puckdb/simulation-experiments.md): outcomes and their variability per
// arm and variant, paired arm contrasts and variant ablations (research
// tool ablations named as such), inference cost with unknown costs kept
// apart, tool usage, failed and incomplete runs, historical LLM memory
// leakage and the prospective evaluation protocol.
//
// Build is pure: PGStore.Load reads its Input in one repeatable-read
// snapshot. Only complete runs count as results; every other run, and
// every attempt that is not a run's result, is reported apart with its
// spend. The report describes what happened in replays of past seasons:
// it never claims a causal gain.
package simreport

import (
	"time"

	"github.com/sperano/puckdb/internal/worker/simulation"
)

// ReportVersion versions the report's contents and statistics: bump it
// when the same batch would give another report.
const ReportVersion = 1

// Statuses the report reads, as stored.
const (
	statusComplete = string(simulation.ExperimentRunComplete)
	turnSkipped    = string(simulation.TurnStatusSkipped)
	turnErrored    = string(simulation.TurnStatusErrored)
	toolAccepted   = string(simulation.ToolCallOutcomeAccepted)
)

// Input is everything Build reads about one batch.
type Input struct {
	Batch Batch
	Spec  simulation.ExperimentSpec
	// Runs in run index order, each with every attempt.
	Runs      []Run
	Agents    []Agent
	Standings []Standing
	Turns     []TurnUsage
	Tools     []ToolUsage
	// RegisteredAt is the caller's claimed registration (freeze) time of
	// the spec; nil = the batch's creation is the reference.
	RegisteredAt *time.Time
}

// Batch is the batch row.
type Batch struct {
	ID           int32
	Name         string
	Status       string
	SpecHash     string
	SpecVersion  int32
	BuildVersion string
	CreatedAt    time.Time
}

// Run is one grid cell.
type Run struct {
	Index    int
	Season   int32
	Seed     int64
	Rotation int
	Variant  string
	ArmOrder []string
	Status   string
	// LastError is the run's last attempt error.
	LastError string
	Attempts  []Attempt
}

// Attempt is one pool a run started.
type Attempt struct {
	Attempt      int32
	PoolID       int32
	Status       string
	BuildVersion string
	// CostUSD is the pool's live spend.
	CostUSD float64
}

// Agent is one team of a pool; DraftPosition 1..n indexes the run's
// ArmOrder.
type Agent struct {
	PoolID        int32
	AgentID       int32
	DraftPosition int
	Provider      string
	Model         string
}

// Standing is an agent's roto points on its pool's last standings day.
type Standing struct {
	PoolID     int32
	AgentID    int32
	FirstDay   time.Time
	LastDay    time.Time
	RotoPoints float64
}

// TurnUsage sums an agent's turns of one provider, model and status that
// did or did not record a zero cost.
type TurnUsage struct {
	PoolID              int32
	AgentID             int32
	Provider            string
	Model               string
	Status              string
	ZeroCost            bool
	Turns               int
	Rounds              int64
	PromptTokens        int64
	CompletionTokens    int64
	CacheCreationTokens int64
	CacheReadTokens     int64
	CostUSD             float64
	LatencyMs           int64
	// FirstDay is the earliest sim date of these turns; zero when only
	// team-name turns (no date) are summed.
	FirstDay time.Time
}

// ToolUsage counts an agent's tool calls of one tool and outcome.
type ToolUsage struct {
	PoolID  int32
	AgentID int32
	Tool    string
	Outcome string
	Calls   int
}
