package graph

import (
	"math"
	"testing"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/worker/simulation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validExperimentInput() model.CreateSimExperimentBatchInput {
	pool := validSimPoolInput()
	return model.CreateSimExperimentBatchInput{
		Name:    "baselines",
		Seasons: []int{helperFixtureSeason},
		Seeds:   []int{1, 2},
		Budget:  &model.SimExperimentBudgetInput{MaxCostUsd: 5, MaxCostUsdPerRun: 1},
		Pool: &model.SimExperimentPoolInput{
			Categories:      pool.Categories,
			RosterPositions: pool.RosterPositions,
			WaiverDays:      2,
			DraftRounds:     3,
			MaxSeasonDays:   intPtr(7),
		},
		Arms: []*model.SimExperimentArmInput{
			{Name: "best", Agent: &model.CreateSimAgentInput{Provider: "baseline", Model: "best-available", Strategy: "s"}},
			{Name: "stream", Agent: &model.CreateSimAgentInput{Provider: "Baseline", Model: "streamer", Strategy: "s"}},
		},
	}
}

// experimentFields returns the field names of a *SimExperimentConfigError.
func experimentFields(t *testing.T, err error) []string {
	t.Helper()
	var cfgErr *SimExperimentConfigError
	require.ErrorAs(t, err, &cfgErr)
	out := make([]string, len(cfgErr.Fields))
	for i, f := range cfgErr.Fields {
		out[i] = f.Field
	}
	return out
}

func TestBuildExperimentSpecAppliesTheDefaults(t *testing.T) {
	spec, err := buildExperimentSpec(validExperimentInput())
	require.NoError(t, err)

	assert.Equal(t, []int32{helperFixtureSeason}, spec.Seasons)
	assert.Equal(t, []int64{1, 2}, spec.Seeds)
	assert.Equal(t, 2, spec.DraftRotations, "every arm from every position")
	assert.Equal(t, simulation.ExperimentBudget{
		MaxCostUSD: 5, MaxCostUSDPerRun: 1,
		MaxConcurrentRuns: simulation.DefaultExperimentConcurrentRuns,
		MaxAttemptsPerRun: simulation.DefaultExperimentAttemptsPerRun,
	}, spec.Budget)
	assert.Equal(t, []simulation.ExperimentVariant{{
		Name: simulation.DefaultExperimentVariant, LineupMode: simulation.LineupModeAgent, TurnCadence: simulation.TurnCadenceDaily,
	}}, spec.Variants)
	assert.Equal(t, simulation.StopAfterNever, spec.Pool.StopAfter)
	assert.Equal(t, 7, spec.Pool.MaxSeasonDays)
	assert.Equal(t, simulation.SupportedRosterPositions(), spec.Pool.RosterPositions)
	assert.Equal(t, []simulation.ExperimentArm{
		{Name: "best", Agent: simulation.ExperimentAgent{Provider: "baseline", Model: "best-available", Strategy: "s"}},
		{Name: "stream", Agent: simulation.ExperimentAgent{Provider: "Baseline", Model: "streamer", Strategy: "s"}},
	}, spec.Arms)
	assert.Equal(t, 4, spec.RunCount())
}

func TestBuildExperimentSpecKeepsEveryAgentSettingOfAnArm(t *testing.T) {
	input := validExperimentInput()
	temperature := 0.25
	input.Arms[1].Agent = &model.CreateSimAgentInput{
		Provider: "ollama", Model: "llama3", Strategy: "punt",
		TimeoutSeconds: intPtr(45), Temperature: &temperature,
		APIBase: strPtr("http://ollama:11434/v1"), MaxTokens: intPtr(2048),
	}
	spec, err := buildExperimentSpec(input)
	require.NoError(t, err)
	assert.Equal(t, simulation.ExperimentAgent{
		Provider: "ollama", Model: "llama3", Strategy: "punt",
		TimeoutSeconds: 45, Temperature: &temperature,
		APIBase: "http://ollama:11434/v1", MaxTokens: 2048,
	}, spec.Arms[1].Agent)
}

// Budget amounts are stored at six fractional digits: the spec keeps the
// rounded amounts, one rounding to zero is refused under its field, and
// the per-run cap is compared with the total once both are rounded.
func TestBuildExperimentSpecRoundsBudgetAmountsToMicroDollars(t *testing.T) {
	input := validExperimentInput()
	input.Budget = &model.SimExperimentBudgetInput{MaxCostUsd: 2.0000004, MaxCostUsdPerRun: 0.0000015}
	spec, err := buildExperimentSpec(input)
	require.NoError(t, err)
	assert.Equal(t, 2.0, spec.Budget.MaxCostUSD)
	assert.Equal(t, 0.000002, spec.Budget.MaxCostUSDPerRun)

	input.Budget = &model.SimExperimentBudgetInput{MaxCostUsd: 0.0000004, MaxCostUsdPerRun: 0.0000004}
	_, err = buildExperimentSpec(input)
	assert.Equal(t, []string{"budget.maxCostUsd", "budget.maxCostUsdPerRun"}, experimentFields(t, err))
	assert.ErrorContains(t, err, "budget.maxCostUsd: 4e-07 must be a number of at least 1e-06")

	input.Budget = &model.SimExperimentBudgetInput{MaxCostUsd: 0.000001, MaxCostUsdPerRun: 0.000001}
	_, err = buildExperimentSpec(input)
	require.NoError(t, err, "one micro-dollar is the smallest amount")

	// Equal once rounded: accepted.
	input.Budget = &model.SimExperimentBudgetInput{MaxCostUsd: 1.0000001, MaxCostUsdPerRun: 1.0000004}
	_, err = buildExperimentSpec(input)
	require.NoError(t, err)
	// Larger once rounded: refused.
	input.Budget = &model.SimExperimentBudgetInput{MaxCostUsd: 1.0000004, MaxCostUsdPerRun: 1.0000006}
	_, err = buildExperimentSpec(input)
	assert.Equal(t, []string{"budget.maxCostUsdPerRun"}, experimentFields(t, err))
}

func TestBuildExperimentSpecRejectsZeroDraftRotations(t *testing.T) {
	input := validExperimentInput()
	input.DraftRotations = intPtr(0)
	_, err := buildExperimentSpec(input)
	assert.Equal(t, []string{"draftRotations"}, experimentFields(t, err))
}

func TestBuildExperimentSpecResolvesVariantsAgainstThePool(t *testing.T) {
	input := validExperimentInput()
	input.Pool.ResearchTools = experimentBool(true)
	input.DraftRotations = intPtr(1)
	input.Variants = []*model.SimExperimentVariantInput{
		{Name: "tools"},
		{Name: "no-tools", ResearchTools: experimentBool(false)},
		{Name: "weekly", LineupMode: strPtr("autopilot"), TurnCadence: strPtr("weekly")},
	}
	spec, err := buildExperimentSpec(input)
	require.NoError(t, err)
	assert.Equal(t, []simulation.ExperimentVariant{
		{Name: "tools", LineupMode: simulation.LineupModeAgent, TurnCadence: simulation.TurnCadenceDaily, ResearchTools: true},
		{Name: "no-tools", LineupMode: simulation.LineupModeAgent, TurnCadence: simulation.TurnCadenceDaily},
		{Name: "weekly", LineupMode: simulation.LineupModeAutopilot, TurnCadence: simulation.TurnCadenceWeekly, ResearchTools: true},
	}, spec.Variants)
	assert.Equal(t, 1, spec.DraftRotations)
	assert.Equal(t, 1*2*1*3, spec.RunCount())
}

func TestBuildExperimentSpecReportsEveryBadField(t *testing.T) {
	input := validExperimentInput()
	input.Name = " "
	input.Seasons = []int{0, helperFixtureSeason, helperFixtureSeason}
	input.Seeds = []int{-1, 3, 3}
	input.DraftRotations = intPtr(6) // five arms listed
	input.Budget = &model.SimExperimentBudgetInput{
		MaxCostUsd: 1, MaxCostUsdPerRun: 2,
		MaxConcurrentRuns: intPtr(simulation.MaxExperimentConcurrentRuns + 1),
		MaxAttemptsPerRun: intPtr(0),
	}
	input.Pool.Categories = []string{"G"}
	input.Pool.DraftRounds = 0
	input.Pool.StopAfter = strPtr("halftime")
	input.Pool.LineupMode = strPtr("robot")
	input.Arms = append(input.Arms,
		&model.SimExperimentArmInput{Name: "best", Agent: &model.CreateSimAgentInput{Provider: "nope", Model: "m"}},
		nil,
		&model.SimExperimentArmInput{Name: "x"},
	)
	input.Variants = []*model.SimExperimentVariantInput{
		{Name: "a", TurnCadence: strPtr("hourly")},
		{Name: "a"},
		nil,
	}
	_, err := buildExperimentSpec(input)
	assert.Equal(t, []string{
		"name",
		"seasons[0]", "seasons[2]",
		"seeds[0]", "seeds[2]",
		"arms[2].name", "arms[2].agent.provider", "arms[3]", "arms[4].agent",
		"draftRotations",
		"budget.maxCostUsdPerRun", "budget.maxConcurrentRuns", "budget.maxAttemptsPerRun",
		"pool.categories", "pool.draftRounds", "pool.stopAfter", "pool.lineupMode",
		"variants[0].turnCadence", "variants[1].name", "variants[2]",
	}, experimentFields(t, err))
	assert.ErrorContains(t, err, "invalid sim experiment config: name: required; seasons[0]: 0 out of range")
}

func TestBuildExperimentSpecRejectsMissingSections(t *testing.T) {
	_, err := buildExperimentSpec(model.CreateSimExperimentBatchInput{Name: "n"})
	assert.Equal(t, []string{"seasons", "seeds", "arms", "budget", "pool"}, experimentFields(t, err))
}

func TestBuildExperimentSpecRejectsNonFiniteBudgets(t *testing.T) {
	input := validExperimentInput()
	input.Budget = &model.SimExperimentBudgetInput{MaxCostUsd: math.Inf(1), MaxCostUsdPerRun: math.NaN()}
	_, err := buildExperimentSpec(input)
	assert.Equal(t, []string{"budget.maxCostUsd", "budget.maxCostUsdPerRun"}, experimentFields(t, err))
}

// A finite amount whose micro-dollar scaling overflows rounds to +Inf: it
// is refused under its field, not encoded into the spec.
func TestBuildExperimentSpecRejectsBudgetsOverflowingWhenRounded(t *testing.T) {
	input := validExperimentInput()
	input.Budget = &model.SimExperimentBudgetInput{MaxCostUsd: math.MaxFloat64, MaxCostUsdPerRun: 1}
	_, err := buildExperimentSpec(input)
	assert.Equal(t, []string{"budget.maxCostUsd"}, experimentFields(t, err))
	assert.ErrorContains(t, err, "budget.maxCostUsd: 1.7976931348623157e+308 is too large")
}

func TestBuildExperimentSpecChecksTheCadenceOfEachResolvedVariant(t *testing.T) {
	weeklyAgentPool := validExperimentInput()
	weeklyAgentPool.Pool.TurnCadence = strPtr("weekly")
	_, err := buildExperimentSpec(weeklyAgentPool)
	assert.Equal(t, []string{"pool.turnCadence"}, experimentFields(t, err))

	// Every variant switching to autopilot makes the weekly pool valid.
	weeklyAgentPool.Variants = []*model.SimExperimentVariantInput{{Name: "auto", LineupMode: strPtr("autopilot")}}
	_, err = buildExperimentSpec(weeklyAgentPool)
	require.NoError(t, err)

	mixed := validExperimentInput()
	mixed.Variants = []*model.SimExperimentVariantInput{{Name: "ok"}, {Name: "weekly", TurnCadence: strPtr("weekly")}}
	_, err = buildExperimentSpec(mixed)
	assert.Equal(t, []string{"variants[1].turnCadence"}, experimentFields(t, err))
}

func TestBuildExperimentSpecCapsTheRunCount(t *testing.T) {
	input := validExperimentInput()
	input.Seeds = make([]int, simulation.MaxExperimentRuns/2+1)
	for i := range input.Seeds {
		input.Seeds[i] = i
	}
	_, err := buildExperimentSpec(input)
	assert.Equal(t, []string{"seasons"}, experimentFields(t, err))
	assert.ErrorContains(t, err, "1 seasons x 101 seeds x 2 draft rotations x 1 variants = 202 runs, more than 200")

	input.Seeds = input.Seeds[:simulation.MaxExperimentRuns/2]
	spec, err := buildExperimentSpec(input)
	require.NoError(t, err, "exactly the cap")
	assert.Equal(t, simulation.MaxExperimentRuns, spec.RunCount())
}

func TestBuildExperimentSpecCapsArmsAndVariants(t *testing.T) {
	input := validExperimentInput()
	input.Arms = nil
	for i := range simulation.MaxExperimentArms + 1 {
		input.Arms = append(input.Arms, &model.SimExperimentArmInput{
			Name: string(rune('a' + i)), Agent: &model.CreateSimAgentInput{Provider: "baseline", Model: "streamer"},
		})
	}
	input.DraftRotations = intPtr(1)
	for i := range simulation.MaxExperimentVariants + 1 {
		input.Variants = append(input.Variants, &model.SimExperimentVariantInput{Name: string(rune('a' + i))})
	}
	_, err := buildExperimentSpec(input)
	assert.Equal(t, []string{"arms", "variants"}, experimentFields(t, err))
}

func TestValidateCreateSimExperimentBatchInputIsBuildExperimentSpecsCheck(t *testing.T) {
	require.NoError(t, ValidateCreateSimExperimentBatchInput(validExperimentInput()))
	bad := validExperimentInput()
	bad.Seeds = nil
	assert.Equal(t, []string{"seeds"}, experimentFields(t, ValidateCreateSimExperimentBatchInput(bad)))
}

func experimentBool(b bool) *bool { return &b }
