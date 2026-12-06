package simreport

import (
	"time"

	"github.com/sperano/puckdb/internal/worker/simulation"
)

// Fixture batch: arms "a" (baseline policy) and "b" (a priced LLM),
// variants "default" and "research" (research tools on), seeds 1-3 in one
// season, one draft rotation, so runs 0..5 alternate default/research.
// Run 3's first attempt failed (pool 104) before pool 103 completed; run
// 5 failed (pool 106). Pool p's agents are p*10+1 (a) and p*10+2 (b).
const (
	fixtureSeason   = int32(20232024)
	fixtureLLMModel = "claude-opus-4-8"
)

var (
	fixtureCreated  = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	fixtureFirstDay = time.Date(2023, 10, 10, 0, 0, 0, 0, time.UTC)
	fixtureLastDay  = time.Date(2024, 4, 18, 0, 0, 0, 0, time.UTC)
	fixtureDraftDay = time.Date(2023, 10, 8, 0, 0, 0, 0, time.UTC)
)

func fixtureSpec() simulation.ExperimentSpec {
	return simulation.ExperimentSpec{
		Seasons:        []int32{fixtureSeason},
		Seeds:          []int64{1, 2, 3},
		DraftRotations: 1,
		Arms: []simulation.ExperimentArm{
			{Name: "a", Agent: simulation.ExperimentAgent{Provider: "baseline", Model: "best-available"}},
			{Name: "b", Agent: simulation.ExperimentAgent{Provider: "anthropic", Model: fixtureLLMModel}},
		},
		Variants: []simulation.ExperimentVariant{
			{Name: "default", LineupMode: simulation.LineupModeAgent, TurnCadence: simulation.TurnCadenceDaily},
			{Name: "research", LineupMode: simulation.LineupModeAgent, TurnCadence: simulation.TurnCadenceDaily, ResearchTools: true},
		},
		Budget: simulation.ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 1, MaxAttemptsPerRun: 2},
	}
}

func fixtureRun(index int, seed int64, variant, status string, attempts ...Attempt) Run {
	return Run{Index: index, Season: fixtureSeason, Seed: seed, Variant: variant, ArmOrder: []string{"a", "b"},
		Status: status, Attempts: attempts}
}

func done(pool int32, attempt int32, cost float64) Attempt {
	return Attempt{Attempt: attempt, PoolID: pool, Status: "complete", BuildVersion: "w1", CostUSD: cost}
}

func failed(pool int32, attempt int32, cost float64) Attempt {
	return Attempt{Attempt: attempt, PoolID: pool, Status: "failed", BuildVersion: "w1", CostUSD: cost}
}

// fixturePoints: pool → (a, b) final roto points.
var fixturePoints = map[int32][2]float64{100: {12, 8}, 101: {10, 10}, 102: {14, 6}, 103: {9, 11}, 105: {11, 9}}

func llmTurns(pool int32, status string, turns int, cost float64) TurnUsage {
	return TurnUsage{PoolID: pool, AgentID: pool*10 + 2, Provider: "anthropic", Model: fixtureLLMModel, Status: status,
		ZeroCost: cost == 0, Turns: turns, PromptTokens: int64(turns) * 100, CompletionTokens: int64(turns) * 10,
		CostUSD: cost, LatencyMs: int64(turns) * 1000, FirstDay: fixtureFirstDay}
}

func fixtureInput() Input {
	in := Input{
		Batch: Batch{ID: 7, Name: "lab", Status: "incomplete", SpecHash: "1:abc", SpecVersion: 1, BuildVersion: "api1", CreatedAt: fixtureCreated},
		Spec:  fixtureSpec(),
		Runs: []Run{
			fixtureRun(0, 1, "default", "complete", done(100, 1, 0.4)),
			fixtureRun(1, 1, "research", "complete", done(101, 1, 0.6)),
			fixtureRun(2, 2, "default", "complete", done(102, 1, 0.5)),
			fixtureRun(3, 2, "research", "complete", failed(104, 1, 0.5), done(103, 2, 0.7)),
			fixtureRun(4, 3, "default", "complete", done(105, 1, 0.3)),
			fixtureRun(5, 3, "research", "failed", failed(106, 1, 0.25)),
		},
	}
	in.Runs[5].LastError = "boom"
	for _, pool := range []int32{100, 101, 102, 103, 104, 105, 106} {
		in.Agents = append(in.Agents,
			Agent{PoolID: pool, AgentID: pool*10 + 1, DraftPosition: 1, Provider: "baseline", Model: "best-available"},
			Agent{PoolID: pool, AgentID: pool*10 + 2, DraftPosition: 2, Provider: "anthropic", Model: fixtureLLMModel})
		in.Turns = append(in.Turns, TurnUsage{PoolID: pool, AgentID: pool*10 + 1, Provider: "baseline",
			Model: "best-available", Status: "ok", ZeroCost: true, Turns: 10, FirstDay: fixtureFirstDay})
	}
	for pool, pts := range fixturePoints {
		in.Standings = append(in.Standings,
			Standing{PoolID: pool, AgentID: pool*10 + 1, FirstDay: fixtureFirstDay, LastDay: fixtureLastDay, RotoPoints: pts[0]},
			Standing{PoolID: pool, AgentID: pool*10 + 2, FirstDay: fixtureFirstDay, LastDay: fixtureLastDay, RotoPoints: pts[1]})
	}
	draft := llmTurns(100, "ok", 10, 0.4)
	draft.FirstDay = fixtureDraftDay
	unpriced := llmTurns(105, "ok", 1, 0)
	unpriced.Model = "mystery-model"
	excluded := llmTurns(106, "errored", 2, 0)
	excluded.Provider = "claude-code"
	in.Turns = append(in.Turns, draft,
		llmTurns(101, "ok", 12, 0.6), llmTurns(101, "errored", 1, 0),
		llmTurns(102, "ok", 10, 0.5), llmTurns(103, "ok", 10, 0.7),
		llmTurns(105, "ok", 10, 0.3), unpriced, excluded)
	in.Tools = []ToolUsage{
		{PoolID: 100, AgentID: 1002, Tool: "add_player", Outcome: "accepted", Calls: 3},
		{PoolID: 100, AgentID: 1002, Tool: "add_player", Outcome: "validation_rejected", Calls: 1},
		{PoolID: 101, AgentID: 1012, Tool: "add_player", Outcome: "accepted", Calls: 2},
		{PoolID: 101, AgentID: 1012, Tool: simulation.ToolSearchPlayer, Outcome: "accepted", Calls: 4},
		{PoolID: 106, AgentID: 1062, Tool: "add_player", Outcome: "accepted", Calls: 5},
	}
	return in
}
