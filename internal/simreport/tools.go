package simreport

import (
	"sort"

	"github.com/sperano/puckdb/internal/worker/simulation"
)

// ArmTools is one arm's tool calls under one variant, over the results.
type ArmTools struct {
	Variant string `json:"variant"`
	Arm     string `json:"arm"`
	Runs    int    `json:"runs"`
	Calls   int    `json:"calls"`
	// Accepted counts the calls the simulator applied or answered.
	Accepted int `json:"accepted"`
	// ResearchCalls counts the calls of read-only research tools.
	ResearchCalls int `json:"research_calls"`
	// CallsPerRun is over the results, a run without calls counting 0.
	CallsPerRun Estimate    `json:"calls_per_run"`
	Tools       []ToolCount `json:"tools"`
}

// ToolCount is one tool's calls, by outcome (accepted, parse_error,
// validation_rejected, unknown_tool, unhandled).
type ToolCount struct {
	Tool     string         `json:"tool"`
	Research bool           `json:"research"`
	Calls    int            `json:"calls"`
	Outcomes map[string]int `json:"outcomes"`
}

// toolUsage builds every arm's tool usage under every variant, tools
// sorted by name.
func toolUsage(in Input, results []result, variants, arms []string) []ArmTools {
	byPool := map[int32]result{}
	for _, r := range results {
		byPool[r.attempt.PoolID] = r
	}
	rows := map[armKey]*ArmTools{}
	tools := map[armKey]map[string]*ToolCount{}
	perRun := map[armKey]map[int32]float64{}
	for _, v := range variants {
		for _, arm := range arms {
			k := armKey{variant: v, arm: arm}
			rows[k] = &ArmTools{Variant: v, Arm: arm}
			tools[k] = map[string]*ToolCount{}
			perRun[k] = map[int32]float64{}
		}
	}
	for _, r := range results {
		for _, arm := range arms {
			k := armKey{variant: r.run.Variant, arm: arm}
			rows[k].Runs++
			perRun[k][r.attempt.PoolID] = 0
		}
	}
	for _, u := range in.Tools {
		res, ok := byPool[u.PoolID]
		if !ok {
			continue
		}
		k := armKey{variant: res.run.Variant, arm: res.arms[u.AgentID]}
		if rows[k] == nil {
			continue
		}
		addToolCalls(rows[k], tools[k], u)
		perRun[k][u.PoolID] += float64(u.Calls)
	}
	out := make([]ArmTools, 0, len(variants)*len(arms))
	for _, v := range variants {
		for _, arm := range arms {
			k := armKey{variant: v, arm: arm}
			row := *rows[k]
			row.CallsPerRun = estimate(poolValues(perRun[k], results))
			row.Tools = sortedTools(tools[k])
			out = append(out, row)
		}
	}
	return out
}

func addToolCalls(row *ArmTools, byTool map[string]*ToolCount, u ToolUsage) {
	research := simulation.IsResearchTool(u.Tool)
	row.Calls += u.Calls
	if u.Outcome == toolAccepted {
		row.Accepted += u.Calls
	}
	if research {
		row.ResearchCalls += u.Calls
	}
	tc, ok := byTool[u.Tool]
	if !ok {
		tc = &ToolCount{Tool: u.Tool, Research: research, Outcomes: map[string]int{}}
		byTool[u.Tool] = tc
	}
	tc.Calls += u.Calls
	tc.Outcomes[u.Outcome] += u.Calls
}

func sortedTools(m map[string]*ToolCount) []ToolCount {
	out := make([]ToolCount, 0, len(m))
	for _, tc := range m {
		out = append(out, *tc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tool < out[j].Tool })
	return out
}
