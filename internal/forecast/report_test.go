package forecast

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func fxReport() Report {
	pit := [PITBins]int{10}
	return Report{
		Config:     DefaultConfig(),
		ActiveDays: 14,
		Cases: []CaseSummary{{
			Cutoff: fxCutoff, From: fxCutoff, Through: fxThrough,
			Coverage:  Coverage{Players: 11, ProjectionPrior: 9, CohortPrior: 2, Sparse: 3, SkippedNoClub: 1},
			Evaluated: 10, Clubs: 3,
		}},
		// Model-major, as Evaluate emits them.
		Metrics: []Metric{
			{Model: ModelJoint, Scope: ScopePlayer, Stat: "goals", N: 10, MAE: 0.51234, CRPS: 0.4, Coverage50: 0.5, Coverage80: 0.8,
				PIT: pit, MeanFcst: 0.25, MeanOutcome: 0.3},
			{Model: ModelJoint, Scope: ScopePlayer, Stat: "assists", N: 10},
			{Model: ModelJoint, Scope: ScopeClub, Stat: "goals", N: 3, MAE: 1},
			{Model: ModelNoClubFactor, Scope: ScopePlayer, Stat: "goals", N: 10},
			{Model: ModelNoClubFactor, Scope: ScopePlayer, Stat: "assists", N: 10},
		},
	}
}

func fxRender(t *testing.T) []string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, RenderMarkdown(&b, "Forecast 2024-2025", fxReport()))
	return strings.Split(b.String(), "\n")
}

func TestRenderMarkdownWritesTitleConfigAndHoldoutRows(t *testing.T) {
	lines := fxRender(t)
	require.Equal(t, "# Forecast 2024-2025", lines[0])
	require.Equal(t, "Draws 1000, seed 1, players active within 14 days of the cutoff. "+
		"Priors: rates 20 games (cohort 5), availability 2 games with a 4-game half-life, "+
		"shooting 300 shots, saves 1000 shots, faceoffs 200, power play 50 points. "+
		"Game shapes: club 60, player 25.", lines[2])
	require.Equal(t, "## Holdouts", lines[4])
	require.Equal(t, "| Cutoff | Window | Forecast | Projection prior | Cohort prior | Sparse | No club | Evaluated | Clubs |", lines[6])
	require.Equal(t, "| 2024-11-01 | 2024-11-01 – 2024-11-07 | 11 | 9 | 2 | 3 | 1 | 10 | 3 |", lines[8])
}

func TestRenderMarkdownFormatsMetricRowsGroupedByStat(t *testing.T) {
	lines := fxRender(t)
	player := []string{
		"| goals | joint | 10 | 0.5123 | 0.4000 | 0.500 | 0.800 | 0.900 | 0.2500 | 0.3000 |",
		"| goals | no-club-factor | 10 | 0.0000 | 0.0000 | 0.000 | 0.000 | 0.100 | 0.0000 | 0.0000 |",
		"| assists | joint | 10 | 0.0000 | 0.0000 | 0.000 | 0.000 | 0.100 | 0.0000 | 0.0000 |",
		"| assists | no-club-factor | 10 | 0.0000 | 0.0000 | 0.000 | 0.000 | 0.100 | 0.0000 | 0.0000 |",
	}
	start := indexOf(t, lines, "## Metrics: player totals")
	require.Equal(t, "| Stat | Model | N | MAE | CRPS | Cov 50% | Cov 80% | PIT max dev | Mean forecast | Mean outcome |", lines[start+2])
	require.Equal(t, player, lines[start+4:start+8])
	require.Empty(t, lines[start+8])

	club := indexOf(t, lines, "## Metrics: club totals")
	require.Equal(t, "| goals | joint | 3 | 1.0000 | 0.0000 | 0.000 | 0.000 | 0.100 | 0.0000 | 0.0000 |", lines[club+4])
	require.Equal(t, "", lines[club+5])
}

func indexOf(t *testing.T, lines []string, want string) int {
	t.Helper()
	for i, l := range lines {
		if l == want {
			return i
		}
	}
	require.Failf(t, "line not rendered", "%q", want)
	return -1
}

// fxFailingWriter fails every write from the failAfter-th on.
type fxFailingWriter struct {
	failAfter int
	writes    int
	err       error
}

func (w *fxFailingWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes > w.failAfter {
		return 0, w.err
	}
	return len(p), nil
}

func TestRenderMarkdownReturnsTheWritersErrorAndStopsWriting(t *testing.T) {
	boom := errors.New("disk full")
	for _, failAfter := range []int{0, 1, 5} {
		w := &fxFailingWriter{failAfter: failAfter, err: boom}
		err := RenderMarkdown(w, "T", fxReport())
		require.ErrorIs(t, err, boom, "failing after %d writes", failAfter)
		require.Equal(t, failAfter+1, w.writes, "no write after the first failure")
	}
}
