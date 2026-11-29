package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/maurice"
)

// The API refuses to start with an unregistered model, so the default must
// always be in the registry.
func TestDefaultMauriceModelIsRegistered(t *testing.T) {
	t.Parallel()
	_, err := maurice.FindModel(mauriceModels, config.DefaultMauriceModel)
	assert.NoError(t, err)
}

func TestMauriceEfforts_Defaults(t *testing.T) {
	t.Parallel()
	effort, final, err := mauriceEfforts(boundViper(t, nil, &config.MauriceFlags))
	require.NoError(t, err)
	assert.Equal(t, llm.EffortMedium, effort)
	assert.Equal(t, llm.EffortLow, final)
}

func TestMauriceEfforts_Explicit(t *testing.T) {
	t.Parallel()
	effort, final, err := mauriceEfforts(boundViper(t,
		[]string{"--maurice-effort=xhigh", "--maurice-final-answer-effort="}, &config.MauriceFlags))
	require.NoError(t, err)
	assert.Equal(t, llm.EffortXHigh, effort)
	assert.Empty(t, final, "empty keeps the model default")
}

func TestMauriceEfforts_RejectsUnknownLevel(t *testing.T) {
	t.Parallel()
	_, _, err := mauriceEfforts(boundViper(t, []string{"--maurice-effort=none"}, &config.MauriceFlags))
	require.ErrorIs(t, err, llm.ErrInvalidEffort)
	assert.ErrorContains(t, err, "--maurice-effort: ")
	_, _, err = mauriceEfforts(boundViper(t, []string{"--maurice-final-answer-effort=HIGH"}, &config.MauriceFlags))
	require.ErrorIs(t, err, llm.ErrInvalidEffort)
	assert.ErrorContains(t, err, "--maurice-final-answer-effort: ")
}

// The default model takes the configured efforts; the others in the list
// are not sent a setting they would reject or that would turn thinking on.
func TestMauriceModelsAdaptiveEffort(t *testing.T) {
	t.Parallel()
	for _, e := range mauriceModels {
		assert.Equal(t, e.ID == "claude-sonnet-5-5", e.AdaptiveEffort, e.ID)
	}
}
