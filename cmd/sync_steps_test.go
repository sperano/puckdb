package cmd

import (
	"context"
	"fmt"
	"testing"

	"github.com/sperano/puckdb/internal/config"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildSeasonsInput_ReimportDays(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	assert.Nil(t, buildSeasonsInput().ReimportDays, "omitted unless the flag is set")

	viper.Set(config.FlagReimportDays, true)
	input := buildSeasonsInput()
	if assert.NotNil(t, input.ReimportDays) {
		assert.True(t, *input.ReimportDays)
	}
}

func allSyncStepsEnabled() map[string]bool {
	enabled := make(map[string]bool, len(config.AllSyncSteps()))
	for _, step := range config.AllSyncSteps() {
		enabled[step] = true
	}
	return enabled
}

func testSyncSteps() []syncStep {
	return syncSteps(context.Background(), NewGraphQLClient("http://localhost:8787"))
}

// syncStepNames maps step indexes to their names.
func syncStepNames(steps []syncStep, indexes []int) []string {
	names := []string{}
	for _, i := range indexes {
		names = append(names, steps[i].name)
	}
	return names
}

// effectiveDepNames is effectiveDeps by name, for the enabled steps only.
func effectiveDepNames(t *testing.T, steps []syncStep, enabled map[string]bool) map[string][]string {
	t.Helper()
	deps, err := effectiveDeps(steps, enabled)
	require.NoError(t, err)
	byName := map[string][]string{}
	for i, s := range steps {
		if enabled[s.name] {
			byName[s.name] = syncStepNames(steps, deps[i])
		}
	}
	return byName
}

func TestSyncStepsCoverEveryStepInOrder(t *testing.T) {
	t.Parallel()
	var names []string
	for _, step := range testSyncSteps() {
		names = append(names, step.name)
	}
	assert.Equal(t, config.AllSyncSteps(), names)
}

// The graph sync runs with every step: what each step waits for.
func TestSyncSteps_Prerequisites(t *testing.T) {
	t.Parallel()
	assert.Equal(t, map[string][]string{
		config.StepInit:                   {},
		config.StepYahooPlayers:           {},
		config.StepFetchSeasons:           {},
		config.StepExtractBoxscorePlayers: {config.StepFetchSeasons},
		config.StepFetchPlayerLandings:    {config.StepExtractBoxscorePlayers},
		config.StepFetchPlayerLogs:        {config.StepExtractBoxscorePlayers},
		config.StepProcessPlayers:         {config.StepInit, config.StepYahooPlayers, config.StepFetchPlayerLandings},
		config.StepImportSeasons:          {config.StepInit, config.StepFetchSeasons, config.StepProcessPlayers},
		config.StepImportPlayerLogs:       {config.StepFetchPlayerLogs, config.StepImportSeasons},
		config.StepFetchEdgeStats:         {config.StepInit},
		config.StepImportEdgeStats:        {config.StepProcessPlayers, config.StepFetchEdgeStats},
		config.StepRefreshNews:            {},
		config.StepRefreshDraftRankings:   {config.StepImportPlayerLogs, config.StepRefreshNews},
		config.StepFetchAssets:            {config.StepProcessPlayers, config.StepImportSeasons},
	}, effectiveDepNames(t, testSyncSteps(), allSyncStepsEnabled()))
}

// The daily seasons CronJob's steps keep the order the sequential sync gave
// them: a disabled step's own prerequisites stand in for it.
func TestSyncSteps_DisabledStepsPassOnTheirPrerequisites(t *testing.T) {
	t.Parallel()
	enabled, err := config.ParseSyncSteps([]string{"seasons", config.StepExtractBoxscorePlayers,
		config.StepFetchPlayerLogs, config.StepImportPlayerLogs})
	require.NoError(t, err)

	assert.Equal(t, map[string][]string{
		config.StepFetchSeasons:           {},
		config.StepExtractBoxscorePlayers: {config.StepFetchSeasons},
		config.StepFetchPlayerLogs:        {config.StepExtractBoxscorePlayers},
		config.StepImportSeasons:          {config.StepFetchSeasons, config.StepExtractBoxscorePlayers},
		config.StepImportPlayerLogs:       {config.StepFetchPlayerLogs, config.StepImportSeasons},
	}, effectiveDepNames(t, testSyncSteps(), enabled))
}

func TestSyncSteps_DraftGroupWaitsOnlyForTheNews(t *testing.T) {
	t.Parallel()
	enabled, err := config.ParseSyncSteps([]string{"draft"})
	require.NoError(t, err)

	assert.Equal(t, map[string][]string{
		config.StepRefreshNews:          {},
		config.StepRefreshDraftRankings: {config.StepRefreshNews},
	}, effectiveDepNames(t, testSyncSteps(), enabled))
}

func TestEffectiveDeps_RejectsAPrerequisiteThatIsNotAnEarlierStep(t *testing.T) {
	t.Parallel()
	for name, steps := range map[string][]syncStep{
		"later step":   {{name: "a", deps: []string{"b"}}, {name: "b"}},
		"unknown step": {{name: "a", deps: []string{"nope"}}},
		"itself":       {{name: "a", deps: []string{"a"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := effectiveDeps(steps, map[string]bool{"a": true, "b": true})
			require.EqualError(t, err, fmt.Sprintf("sync step a: prerequisite %q is not an earlier step", steps[0].deps[0]))
		})
	}
}
