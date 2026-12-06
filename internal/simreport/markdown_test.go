package simreport

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden report")

const goldenReport = "fixture_report.md"

// The fixture batch's whole Markdown report, compared with the golden
// file (go test ./internal/simreport -run TestRenderMarkdownGolden -update
// rewrites it; review the diff).
func TestRenderMarkdownGolden(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, RenderMarkdown(&out, buildFixture(t)))
	path := filepath.Join("testdata", goldenReport)
	if *updateGolden {
		require.NoError(t, os.WriteFile(path, out.Bytes(), 0o600))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), out.String())
}

func TestMarkdownCellEscapesPipesAndNewlines(t *testing.T) {
	assert.Equal(t, `a\|b c`, mdCell("a|b\nc"))
}

// A run's error and names reach table cells escaped, and estimates
// below two observations print n/a.
func TestRenderMarkdownEscapesAndSmallSamples(t *testing.T) {
	in := fixtureInput()
	in.Runs[5].LastError = "pool | failed\nretry"
	rep, err := Build(in)
	require.NoError(t, err)
	rep.Outcomes[0].Points = Estimate{N: 1, Mean: 3}
	var out bytes.Buffer
	require.NoError(t, RenderMarkdown(&out, rep))
	assert.Contains(t, out.String(), "| 5 | 20232024 | 3 | 0 | research | 1 | failed | pool \\| failed retry |\n")
	assert.Contains(t, out.String(), "| default | a | 1 | 3.00 | n/a | n/a | 1.00 | 3.00 |\n")
}

// An arm with no results prints n/a for its mean, mean rank, win share,
// pair differences, cost and calls per run, never a zero result.
func TestRenderMarkdownWithoutResultsPrintsNA(t *testing.T) {
	in := fixtureInput()
	in.Standings = nil
	rep, err := Build(in)
	require.NoError(t, err)
	rep.Contrasts = []Contrast{{Variant: "default", Arm: "b", Against: "a"}}
	rep.Ablations = []Ablation{{Variant: "research", Against: "default", Arms: []Contrast{{Variant: "research", Arm: "a", Against: "default"}}}}
	var out bytes.Buffer
	require.NoError(t, RenderMarkdown(&out, rep))
	s := out.String()
	assert.Contains(t, s, "| default | a | 0 | n/a | n/a | n/a | n/a | n/a |\n")
	assert.Contains(t, s, "| default | b | 0 | n/a | n/a | n/a |\n", "arm contrast")
	assert.Contains(t, s, "| a | 0 | n/a | n/a | n/a |\n", "ablation arm")
	assert.Contains(t, s, "| default | a | 0 | 0 | n/a | 0 | 0 |\n", "tool usage")
	assert.Contains(t, s, "| $0.0000 | n/a | n/a |", "cost per run")
	assert.NotContains(t, s, "0.00 |")
}
