package simreport

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCostKnown(t *testing.T) {
	for _, tc := range []struct {
		name            string
		provider, model string
		status          string
		zero            bool
		want            bool
	}{
		{"skipped turn calls no model", "ollama", "llama3", "skipped", true, true},
		{"baseline policy", "baseline", "streamer", "ok", true, true},
		{"baseline any case", " Baseline ", "streamer", "ok", true, true},
		{"claude-code reported cost", "claude-code", "sonnet", "ok", false, true},
		{"claude-code reported none", "claude-code", "sonnet", "errored", true, false},
		{"ollama local compute", "ollama", "llama3", "ok", true, false},
		{"priced model", "anthropic", fixtureLLMModel, "ok", false, true},
		{"priced model zero cost", "anthropic", fixtureLLMModel, "errored", true, true},
		{"gemini alias priced", "gemini", "gemini-2.0-flash", "ok", true, true},
		{"unpriced model zero cost", "anthropic", "mystery-model", "ok", true, false},
		{"unpriced model with a cost", "anthropic", "mystery-model", "ok", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, costKnown(tc.provider, tc.model, tc.status, tc.zero))
		})
	}
}
