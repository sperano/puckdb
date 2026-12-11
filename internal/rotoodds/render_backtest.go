package rotoodds

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

// RenderBacktestMarkdown writes a backtest as Markdown: the final
// standings, the pooled scores beside the baselines, the reliability of the
// "finish k-th or better" events, and each clock's scores.
func RenderBacktestMarkdown(w io.Writer, r BacktestReport) error {
	var b strings.Builder
	f := r.Final
	fmt.Fprintf(&b, "# Rotisserie rank calibration: %s (%s), season %d-%d\n\n", f.LeagueName, f.LeagueKey, f.Season, f.Season+1)
	fmt.Fprintf(&b, "- Final standings: rebuilt through %s, games limit %s\n", f.CurrentThrough.Format(dateLayout), limitText(f.Rules))
	fmt.Fprintf(&b, "- Forecasts: %d clock(s) × %d team(s) = %d\n\n", len(r.Runs), len(f.Teams), r.Calibration.Forecasts)
	b.WriteString("## Final standings\n\n| Team | Points | Place |\n|---|---:|---:|\n")
	for t, team := range f.Odds.Teams {
		fmt.Fprintf(&b, "| %s | %.1f | %s |\n", f.Teams[t].Name, team.CurrentPoints, placeText(team.CurrentPlace))
	}
	b.WriteString("\n")
	renderScores(&b, r.Calibration)
	renderReliability(&b, r.Calibration.Reliability)
	renderRuns(&b, r.Runs)
	renderList(&b, "Final standings warnings", warningLines(f.Warnings))
	_, err := io.WriteString(w, b.String())
	return err
}

func renderScores(b *strings.Builder, c Calibration) {
	b.WriteString("## Scores\n\nRanked probability score (0 = certain and right), mean absolute error of the expected rank, Brier score of finishing first; lower is better.\n\n")
	b.WriteString("| Method | RPS | Expected rank MAE | Brier (1st) |\n|---|---:|---:|---:|\n")
	for _, row := range []struct {
		name  string
		score Score
	}{{"forecast", c.Model}, {"current standings held", c.Current}, {"uniform", c.Uniform}} {
		fmt.Fprintf(b, "| %s | %.4f | %.2f | %.4f |\n", row.name, row.score.RPS, row.score.ExpectedRankMAE, row.score.FirstBrier)
	}
	fmt.Fprintf(b, "\nFinal places inside the forecast's central %.0f%% rank interval: %s; inside the %.0f%% interval: %s.\n\n",
		IntervalNarrow*percentScale, pct(c.CoverageNarrow), IntervalWide*percentScale, pct(c.CoverageWide))
}

func renderReliability(b *strings.Builder, bins []ReliabilityBin) {
	b.WriteString("## Reliability\n\nEvents \"finish k-th or better\" for every k but the last, binned by forecast probability.\n\n")
	b.WriteString("| Forecast | Events | Mean forecast | Observed |\n|---|---:|---:|---:|\n")
	for _, bin := range bins {
		if bin.Count == 0 {
			fmt.Fprintf(b, "| %.1f-%.1f | 0 | - | - |\n", bin.Low, bin.High)
			continue
		}
		fmt.Fprintf(b, "| %.1f-%.1f | %d | %.3f | %.3f |\n", bin.Low, bin.High, bin.Count, bin.Forecast, bin.Observed)
	}
	b.WriteString("\n")
}

func renderRuns(b *strings.Builder, runs []BacktestRun) {
	b.WriteString("## By clock\n\n| Fantasy day | RPS | Current RPS | 50% coverage | 80% coverage | Warnings |\n|---|---:|---:|---:|---:|---|\n")
	for _, run := range runs {
		var codes []string
		for _, w := range run.Warnings {
			if !slices.Contains(codes, w.Code) {
				codes = append(codes, w.Code)
			}
		}
		c := run.Calibration
		fmt.Fprintf(b, "| %s | %.4f | %.4f | %s | %s | %s |\n", run.Today.Format(dateLayout), c.Model.RPS, c.Current.RPS,
			pct(c.CoverageNarrow), pct(c.CoverageWide), strings.Join(codes, ", "))
	}
	b.WriteString("\n")
}
