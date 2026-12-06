package simreport

import (
	"math"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/worker/simulation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// floatTolerance absorbs float rounding in sums and means.
const floatTolerance = 1e-9

func ptr(f float64) *float64 { return &f }

// assertEstimate checks n, mean and, when wantSD is non-nil, the SD and
// the t interval mean ± t(n-1)·sd/√n.
func assertEstimate(t *testing.T, e Estimate, n int, mean float64, wantSD *float64) {
	t.Helper()
	assert.Equal(t, n, e.N)
	assert.InDelta(t, mean, e.Mean, floatTolerance)
	if wantSD == nil {
		assert.Nil(t, e.SD)
		assert.Nil(t, e.CILow)
		assert.Nil(t, e.CIHigh)
		return
	}
	require.NotNil(t, e.SD)
	assert.InDelta(t, *wantSD, *e.SD, floatTolerance)
	half := tCritical975[n-2] * *wantSD / math.Sqrt(float64(n))
	assert.InDelta(t, mean-half, *e.CILow, floatTolerance)
	assert.InDelta(t, mean+half, *e.CIHigh, floatTolerance)
}

func buildFixture(t *testing.T) Report {
	t.Helper()
	rep, err := Build(fixtureInput())
	require.NoError(t, err)
	return rep
}

func TestBuildSeparatesResultsFromExcludedRuns(t *testing.T) {
	rep := buildFixture(t)
	assert.Equal(t, 6, rep.Runs.Planned)
	assert.Equal(t, 5, rep.Runs.Results)
	assert.Equal(t, map[string]int{"complete": 5, "failed": 1}, rep.Runs.ByStatus)
	assert.Equal(t, []ExcludedRun{{Index: 5, Season: fixtureSeason, Seed: 3, Variant: "research",
		Status: "failed", Attempts: 1, Reason: "failed", LastError: "boom"}}, rep.Runs.Excluded)
	assert.Equal(t, []string{"w1"}, rep.Batch.ResultBuilds)
	assert.Equal(t, "a", rep.Batch.ReferenceArm)
	assert.Equal(t, "default", rep.Batch.ReferenceVariant)
	assert.Equal(t, ReportVersion, rep.Version)
}

func TestBuildOutcomes(t *testing.T) {
	rep := buildFixture(t)
	require.Len(t, rep.Outcomes, 4)
	// default: a = 12, 14, 11 (first every time); b = 8, 6, 9.
	o := rep.Outcomes[0]
	assert.Equal(t, [2]string{"default", "a"}, [2]string{o.Variant, o.Arm})
	assertEstimate(t, o.Points, 3, 37.0/3, ptr(math.Sqrt(7.0/3)))
	assert.InDelta(t, 1, o.MeanRank, floatTolerance)
	assert.InDelta(t, 3, o.Wins, floatTolerance)
	o = rep.Outcomes[1]
	assertEstimate(t, o.Points, 3, 23.0/3, ptr(math.Sqrt(7.0/3)))
	assert.InDelta(t, 2, o.MeanRank, floatTolerance)
	assert.InDelta(t, 0, o.Wins, floatTolerance)
	// research: a = 10 (tied), 9; b = 10 (tied), 11.
	o = rep.Outcomes[2]
	assert.Equal(t, [2]string{"research", "a"}, [2]string{o.Variant, o.Arm})
	assertEstimate(t, o.Points, 2, 9.5, ptr(math.Sqrt(0.5)))
	assert.InDelta(t, 1.75, o.MeanRank, floatTolerance)
	assert.InDelta(t, 0.5, o.Wins, floatTolerance)
	o = rep.Outcomes[3]
	assertEstimate(t, o.Points, 2, 10.5, ptr(math.Sqrt(0.5)))
	assert.InDelta(t, 1.25, o.MeanRank, floatTolerance)
	assert.InDelta(t, 1.5, o.Wins, floatTolerance)
}

func TestBuildArmContrastsArePairedWithinPools(t *testing.T) {
	rep := buildFixture(t)
	require.Len(t, rep.Contrasts, 2)
	c := rep.Contrasts[0]
	assert.Equal(t, [3]string{"default", "b", "a"}, [3]string{c.Variant, c.Arm, c.Against})
	// b − a: −4, −8, −2.
	assertEstimate(t, c.Estimate, 3, -14.0/3, ptr(math.Sqrt(28.0/3)))
	c = rep.Contrasts[1]
	assert.Equal(t, "research", c.Variant)
	// 0, 2.
	assertEstimate(t, c.Estimate, 2, 1, ptr(math.Sqrt2))
}

func TestBuildToolAblationPairsOnlyCellsWithBothResults(t *testing.T) {
	rep := buildFixture(t)
	require.Len(t, rep.Ablations, 1)
	a := rep.Ablations[0]
	assert.Equal(t, "research", a.Variant)
	assert.Equal(t, "default", a.Against)
	assert.True(t, a.ToolAblation)
	assert.Equal(t, []string{"researchTools: false → true"}, a.Changes)
	require.Len(t, a.Arms, 2)
	assert.Equal(t, [2]string{"research", "default"}, [2]string{a.Arms[0].Variant, a.Arms[0].Against})
	// Seed 3 has no research result: two pairs. a: 10−12, 9−14.
	assertEstimate(t, a.Arms[0].Estimate, 2, -3.5, ptr(math.Sqrt(4.5)))
	// b: 10−8, 11−6.
	assertEstimate(t, a.Arms[1].Estimate, 2, 3.5, ptr(math.Sqrt(4.5)))
}

// A third variant changing only lineupMode is ablated against the first
// variant, not the second, and is no research tool ablation.
func TestBuildAblationWithoutResearchChange(t *testing.T) {
	in := fixtureInput()
	auto := in.Spec.Variants[0]
	auto.Name, auto.LineupMode = "auto", simulation.LineupModeAutopilot
	in.Spec.Variants = append(in.Spec.Variants, auto)
	in.Runs = append(in.Runs, fixtureRun(6, 1, "auto", "complete", done(107, 1, 0)))
	in.Agents = append(in.Agents,
		Agent{PoolID: 107, AgentID: 1071, DraftPosition: 1, Provider: "baseline", Model: "best-available"},
		Agent{PoolID: 107, AgentID: 1072, DraftPosition: 2, Provider: "anthropic", Model: fixtureLLMModel})
	in.Standings = append(in.Standings,
		Standing{PoolID: 107, AgentID: 1071, FirstDay: fixtureFirstDay, LastDay: fixtureLastDay, RotoPoints: 13},
		Standing{PoolID: 107, AgentID: 1072, FirstDay: fixtureFirstDay, LastDay: fixtureLastDay, RotoPoints: 7})
	rep, err := Build(in)
	require.NoError(t, err)
	require.Len(t, rep.Ablations, 2)
	assert.True(t, rep.Ablations[0].ToolAblation)
	a := rep.Ablations[1]
	assert.Equal(t, [2]string{"auto", "default"}, [2]string{a.Variant, a.Against})
	assert.False(t, a.ToolAblation)
	assert.Equal(t, []string{"lineupMode: agent → autopilot"}, a.Changes)
	require.Len(t, a.Arms, 2)
	// Seed 1 only: a 13−12, b 7−8.
	assertEstimate(t, a.Arms[0].Estimate, 1, 1, nil)
	assertEstimate(t, a.Arms[1].Estimate, 1, -1, nil)
}

// A skipped turn and cache tokens are counted on their arm's row; a
// skipped turn's cost is a known zero.
func TestBuildCostsCountSkippedTurnsAndCacheTokens(t *testing.T) {
	in := fixtureInput()
	skipped := llmTurns(102, turnSkipped, 2, 0)
	skipped.CacheCreationTokens, skipped.CacheReadTokens = 40, 300
	in.Turns = append(in.Turns, skipped)
	rep, err := Build(in)
	require.NoError(t, err)
	b := rep.Costs.Arms[1]
	assert.Equal(t, [2]string{"default", "b"}, [2]string{b.Variant, b.Arm})
	assert.Equal(t, 2, b.Skipped)
	assert.Equal(t, 33, b.Turns)
	assert.Equal(t, 1, b.UnknownCostTurns, "only the unpriced model's turn")
	assert.Equal(t, int64(40), b.CacheCreationTokens)
	assert.Equal(t, int64(300), b.CacheReadTokens)
	assert.Equal(t, 0, rep.Costs.Arms[0].Skipped)
}

func TestBuildCostsKeepUnknownAndExcludedApart(t *testing.T) {
	c := buildFixture(t).Costs
	assert.InDelta(t, 10, c.BudgetUSD, floatTolerance)
	assert.InDelta(t, 3.25, c.TotalSpendUSD, floatTolerance)
	assert.InDelta(t, 2.5, c.ResultSpendUSD, floatTolerance)
	assert.InDelta(t, 0.75, c.ExcludedSpendUSD, floatTolerance)
	assert.Equal(t, 2, c.ExcludedUnknownCostTurns)
	require.Len(t, c.Arms, 4)

	a := c.Arms[0]
	assert.Equal(t, [4]string{"default", "a", "baseline", "best-available"}, [4]string{a.Variant, a.Arm, a.Provider, a.Model})
	assert.Equal(t, 3, a.Runs)
	assert.Equal(t, 30, a.Turns)
	assert.Equal(t, 0, a.UnknownCostTurns)
	assertEstimate(t, a.CostPerRun, 3, 0, ptr(0))

	b := c.Arms[1]
	assert.Equal(t, 31, b.Turns)
	assert.Equal(t, 1, b.UnknownCostTurns, "the unpriced model's zero-cost turn")
	assert.InDelta(t, 1.2, b.KnownCostUSD, floatTolerance)
	assertEstimate(t, b.CostPerRun, 3, 0.4, ptr(0.1))
	assert.Equal(t, int64(3100), b.PromptTokens)
	assert.Equal(t, int64(310), b.CompletionTokens)
	assert.Equal(t, int64(0), b.CacheCreationTokens)
	assert.Equal(t, int64(0), b.CacheReadTokens)
	assert.InDelta(t, 1000, b.MeanLatencyMs, floatTolerance)

	b = c.Arms[3]
	assert.Equal(t, [2]string{"research", "b"}, [2]string{b.Variant, b.Arm})
	assert.Equal(t, 2, b.Runs)
	assert.Equal(t, 23, b.Turns)
	assert.Equal(t, 1, b.Errored)
	assert.Equal(t, 0, b.UnknownCostTurns, "a priced model's errored zero-cost turn is a known zero")
	assert.InDelta(t, 1.3, b.KnownCostUSD, floatTolerance)
	assertEstimate(t, b.CostPerRun, 2, 0.65, ptr(math.Sqrt(0.005)))
}

func TestBuildToolUsageCountsResultsOnly(t *testing.T) {
	tools := buildFixture(t).Tools
	require.Len(t, tools, 4)
	b := tools[1]
	assert.Equal(t, [2]string{"default", "b"}, [2]string{b.Variant, b.Arm})
	assert.Equal(t, 4, b.Calls)
	assert.Equal(t, 3, b.Accepted)
	assert.Equal(t, 0, b.ResearchCalls)
	assertEstimate(t, b.CallsPerRun, 3, 4.0/3, ptr(math.Sqrt(16.0/3)))
	assert.Equal(t, []ToolCount{{Tool: "add_player", Calls: 4,
		Outcomes: map[string]int{"accepted": 3, "validation_rejected": 1}}}, b.Tools)

	b = tools[3]
	assert.Equal(t, 6, b.Calls, "pool 106 (excluded) is not counted")
	assert.Equal(t, 4, b.ResearchCalls)
	assertEstimate(t, b.CallsPerRun, 2, 3, ptr(math.Sqrt(18)))
	assert.Equal(t, []ToolCount{
		{Tool: "add_player", Calls: 2, Outcomes: map[string]int{"accepted": 2}},
		{Tool: "search_player", Research: true, Calls: 4, Outcomes: map[string]int{"accepted": 4}},
	}, b.Tools)
	assert.Empty(t, tools[0].Tools)
}

func TestBuildLeakageRetrospectiveByDefault(t *testing.T) {
	l := buildFixture(t).Leakage
	assert.True(t, l.Retrospective)
	assert.Equal(t, ReferenceBatchCreated, l.ReferenceSource)
	assert.Equal(t, fixtureCreated, l.Reference)
	assert.Equal(t, []ArmLeakage{
		{Arm: "a", Provider: "baseline", Model: "best-available", Kind: KindPolicy, RetrospectiveRuns: 5, RetrospectiveSeasons: []int32{fixtureSeason}},
		{Arm: "b", Provider: "anthropic", Model: fixtureLLMModel, Kind: KindLLM, RetrospectiveRuns: 5, RetrospectiveSeasons: []int32{fixtureSeason}},
	}, l.Arms)
	assert.Contains(t, l.Statement, "Retrospective replay: results ran over seasons that began on or before 2026-12-06 (the batch's creation).")
	assert.Contains(t, l.Statement, "support no causal claim")
}

// A pool's first simulated day is its earliest turn or standings day:
// pool 100 drafted on 10-08, so a 10-09 registration leaves it
// retrospective while the pools starting on 10-10 are prospective.
func TestBuildLeakageUsesTheRegistrationAndTheDraftDay(t *testing.T) {
	in := fixtureInput()
	reg := time.Date(2023, 10, 9, 12, 0, 0, 0, time.UTC)
	in.RegisteredAt = &reg
	rep, err := Build(in)
	require.NoError(t, err)
	l := rep.Leakage
	assert.Equal(t, ReferenceRegistered, l.ReferenceSource)
	assert.True(t, l.Retrospective)
	assert.Equal(t, 1, l.Arms[1].RetrospectiveRuns)
	assert.Equal(t, 4, l.Arms[1].ProspectiveRuns)

	reg = time.Date(2023, 10, 7, 0, 0, 0, 0, time.UTC)
	rep, err = Build(in)
	require.NoError(t, err)
	assert.False(t, rep.Leakage.Retrospective)
	assert.Equal(t, 5, rep.Leakage.Arms[1].ProspectiveRuns)
	assert.Equal(t, []int32{}, rep.Leakage.Arms[1].RetrospectiveSeasons)
	assert.Equal(t, "Prospective: every result ran over a season window that began after 2023-10-07 "+
		"(the registration time given to the report (not verified by puckdb)). No model released before that day "+
		"can have seen those outcomes; check each LLM arm's model was fixed by then.", rep.Leakage.Statement)
}

func TestBuildLeakageWithoutLLMArms(t *testing.T) {
	in := fixtureInput()
	in.Spec.Arms[1].Agent.Provider = "baseline"
	rep, err := Build(in)
	require.NoError(t, err)
	assert.False(t, rep.Leakage.Retrospective)
	assert.Equal(t, KindPolicy, rep.Leakage.Arms[1].Kind)
	assert.Equal(t, "No arm calls a model: baseline policies read only their turn input, so no model memory is involved. "+
		"The policies' rules may still encode hindsight about the replayed seasons.", rep.Leakage.Statement)
}

// A complete run whose pool stopped before the season (no standings) is
// excluded, and a batch without results reports nothing to assess.
func TestBuildWithoutResults(t *testing.T) {
	in := fixtureInput()
	in.Standings = nil
	rep, err := Build(in)
	require.NoError(t, err)
	assert.Equal(t, 0, rep.Runs.Results)
	require.Len(t, rep.Runs.Excluded, 6)
	assert.Equal(t, reasonNoStandings, rep.Runs.Excluded[0].Reason)
	assert.Equal(t, "failed", rep.Runs.Excluded[5].Reason)
	assert.Equal(t, "No results: nothing to assess.", rep.Leakage.Statement)
	assertEstimate(t, rep.Outcomes[0].Points, 0, 0, nil)
	assert.InDelta(t, 0, rep.Costs.ResultSpendUSD, floatTolerance)
	assert.InDelta(t, 3.25, rep.Costs.ExcludedSpendUSD, floatTolerance)
	assert.Equal(t, 3, rep.Costs.ExcludedUnknownCostTurns, "the unpriced and claude-code zero-cost turns")
}

func TestBuildRejectsInconsistentPools(t *testing.T) {
	in := fixtureInput()
	in.Agents[0].DraftPosition = 3
	_, err := Build(in)
	assert.EqualError(t, err, "simreport: pool 100 agent 1001: draft position 3 outside run 0's 2 arms")

	in = fixtureInput()
	in.Standings = append(in.Standings, Standing{PoolID: 100, AgentID: 999, FirstDay: fixtureFirstDay})
	_, err = Build(in)
	assert.EqualError(t, err, "simreport: pool 100: standings of agent 999, not an arm of run 0")

	in = fixtureInput()
	var kept []Standing
	for _, s := range in.Standings {
		if s.AgentID != 1002 {
			kept = append(kept, s)
		}
	}
	in.Standings = kept
	_, err = Build(in)
	assert.EqualError(t, err, "simreport: pool 100: final standings cover 1 of run 0's 2 arms")

	in = fixtureInput()
	in.Spec.Variants = in.Spec.Variants[:1]
	_, err = Build(in)
	assert.EqualError(t, err, `simreport: run 1: variant "research" not in the spec`)

	in = fixtureInput()
	in.Runs[0].ArmOrder = []string{"a", "z"}
	_, err = Build(in)
	assert.EqualError(t, err, `simreport: run 0: arm "z" not in the spec`)
}

// A single variant has no ablation.
func TestBuildSingleVariant(t *testing.T) {
	in := fixtureInput()
	in.Spec.Variants = in.Spec.Variants[:1]
	var runs []Run
	for _, r := range in.Runs {
		if r.Variant == "default" {
			runs = append(runs, r)
		}
	}
	in.Runs = runs
	rep, err := Build(in)
	require.NoError(t, err)
	assert.Empty(t, rep.Ablations)
	assert.Len(t, rep.Contrasts, 1)
}

// A single arm has no contrast, while its outcomes keep its points.
func TestBuildSingleArm(t *testing.T) {
	in := fixtureInput()
	in.Spec.Arms = in.Spec.Arms[:1]
	for i := range in.Runs {
		in.Runs[i].ArmOrder = []string{"a"}
	}
	in.Agents = keepArmA(in.Agents, func(a Agent) int32 { return a.AgentID })
	in.Standings = keepArmA(in.Standings, func(s Standing) int32 { return s.AgentID })
	in.Turns = keepArmA(in.Turns, func(u TurnUsage) int32 { return u.AgentID })
	in.Tools = keepArmA(in.Tools, func(u ToolUsage) int32 { return u.AgentID })
	rep, err := Build(in)
	require.NoError(t, err)
	assert.Empty(t, rep.Contrasts)
	require.Len(t, rep.Outcomes, 2)
	assert.Equal(t, [2]string{"default", "a"}, [2]string{rep.Outcomes[0].Variant, rep.Outcomes[0].Arm})
	assertEstimate(t, rep.Outcomes[0].Points, 3, 37.0/3, ptr(math.Sqrt(7.0/3)))
	assert.InDelta(t, 1, rep.Outcomes[0].MeanRank, floatTolerance)
}

// keepArmA keeps the rows of arm a's agents (agent IDs ending in 1).
func keepArmA[T any](rows []T, agent func(T) int32) []T {
	var out []T
	for _, r := range rows {
		if agent(r)%10 == 1 {
			out = append(out, r)
		}
	}
	return out
}

func TestVariantChangesNamesEverySetting(t *testing.T) {
	spec := fixtureSpec()
	ref := spec.Variants[0]
	v := ref
	v.LineupMode, v.TurnCadence = "autopilot", "weekly"
	assert.Equal(t, []string{"lineupMode: agent → autopilot", "turnCadence: daily → weekly"}, variantChanges(ref, v))
	assert.Equal(t, []string{}, variantChanges(ref, ref))
}
