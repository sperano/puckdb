package simulation

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testExperimentSpec is a two-season, two-seed, three-arm, two-variant
// spec over the supported pool shape.
func testExperimentSpec() ExperimentSpec {
	return ExperimentSpec{
		Seasons:        []int32{20222023, 20232024},
		Seeds:          []int64{7, 11},
		DraftRotations: 3,
		Pool: ExperimentPool{
			Categories:      append([]string(nil), v1FixedCategories...),
			RosterPositions: map[RosterSlot]int{SlotC: 2, SlotLW: 2, SlotRW: 2, SlotD: 3, SlotUtil: 1, SlotG: 2, SlotBN: 6, SlotIR: 3},
			WaiverDays:      2,
			DraftRounds:     21,
			StopAfter:       StopAfterNever,
			MaxSeasonDays:   10,
			LineupMode:      LineupModeAgent,
			TurnCadence:     TurnCadenceDaily,
		},
		Arms: []ExperimentArm{
			{Name: "best", Agent: ExperimentAgent{Provider: "baseline", Model: "best-available"}},
			{Name: "stream", Agent: ExperimentAgent{Provider: "baseline", Model: "streamer"}},
			{Name: "punt", Agent: ExperimentAgent{Provider: "baseline", Model: "punt-goalies"}},
		},
		Variants: []ExperimentVariant{
			{Name: "agent", LineupMode: LineupModeAgent, TurnCadence: TurnCadenceDaily},
			{Name: "autopilot", LineupMode: LineupModeAutopilot, TurnCadence: TurnCadenceWeekly},
		},
		Budget: ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 2, MaxAttemptsPerRun: 2},
	}
}

func TestExperimentSpecRunsExpandTheGridWithVariantsInnermost(t *testing.T) {
	spec := testExperimentSpec()
	runs := spec.Runs()
	require.Len(t, runs, 2*2*3*2)
	require.Equal(t, spec.RunCount(), len(runs))

	assert.Equal(t, ExperimentRunPlan{Index: 0, Season: 20222023, Seed: 7, Rotation: 0, Variant: "agent",
		ArmOrder: []string{"best", "stream", "punt"}}, runs[0])
	assert.Equal(t, ExperimentRunPlan{Index: 1, Season: 20222023, Seed: 7, Rotation: 0, Variant: "autopilot",
		ArmOrder: []string{"best", "stream", "punt"}}, runs[1])
	assert.Equal(t, ExperimentRunPlan{Index: 2, Season: 20222023, Seed: 7, Rotation: 1, Variant: "agent",
		ArmOrder: []string{"stream", "punt", "best"}}, runs[2])
	assert.Equal(t, ExperimentRunPlan{Index: 6, Season: 20222023, Seed: 11, Rotation: 0, Variant: "agent",
		ArmOrder: []string{"best", "stream", "punt"}}, runs[6])
	assert.Equal(t, ExperimentRunPlan{Index: 23, Season: 20232024, Seed: 11, Rotation: 2, Variant: "autopilot",
		ArmOrder: []string{"punt", "best", "stream"}}, runs[23])
	for i, r := range runs {
		assert.Equal(t, i, r.Index)
	}
}

func TestExperimentSpecFullRotationGivesEveryArmEveryDraftPosition(t *testing.T) {
	spec := testExperimentSpec()
	positions := map[string]map[int]bool{}
	for rotation := range spec.DraftRotations {
		for pos, name := range spec.ArmOrder(rotation) {
			if positions[name] == nil {
				positions[name] = map[int]bool{}
			}
			positions[name][pos] = true
		}
	}
	for _, arm := range spec.Arms {
		assert.Equal(t, map[int]bool{0: true, 1: true, 2: true}, positions[arm.Name], arm.Name)
	}
}

func TestExperimentSpecHashIsVersionedAndFollowsTheSpec(t *testing.T) {
	spec := testExperimentSpec()
	h1, err := spec.Hash()
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(h1, "1:"), h1)

	h2, err := testExperimentSpec().Hash()
	require.NoError(t, err)
	assert.Equal(t, h1, h2)

	spec.Seeds = []int64{7, 12}
	h3, err := spec.Hash()
	require.NoError(t, err)
	assert.NotEqual(t, h1, h3)
}

func TestExperimentSpecVariantAndArmLookups(t *testing.T) {
	spec := testExperimentSpec()
	v, err := spec.Variant("autopilot")
	require.NoError(t, err)
	assert.Equal(t, TurnCadenceWeekly, v.TurnCadence)
	_, err = spec.Variant("nope")
	assert.EqualError(t, err, `simulation: experiment variant "nope" not in spec`)

	a, err := spec.Arm("punt")
	require.NoError(t, err)
	assert.Equal(t, "punt-goalies", a.Agent.Model)
	_, err = spec.Arm("nope")
	assert.EqualError(t, err, `simulation: experiment arm "nope" not in spec`)
}

func TestTruncateErrorKeepsWholeRunes(t *testing.T) {
	assert.Equal(t, "short", truncateError("short"))
	atLimit := strings.Repeat("x", MaxExperimentErrorBytes)
	assert.Equal(t, atLimit, truncateError(atLimit), "exactly the limit is kept whole")

	ascii := strings.Repeat("x", MaxExperimentErrorBytes+10)
	assert.Equal(t, strings.Repeat("x", MaxExperimentErrorBytes), truncateError(ascii))

	// "é" is two bytes; one leading byte puts a rune across the limit.
	multi := "a" + strings.Repeat("é", MaxExperimentErrorBytes)
	got := truncateError(multi)
	assert.Equal(t, "a"+strings.Repeat("é", (MaxExperimentErrorBytes-2)/2), got)
	assert.LessOrEqual(t, len(got), MaxExperimentErrorBytes)
}
