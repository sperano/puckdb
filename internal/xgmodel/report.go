package xgmodel

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/sperano/puckdb/internal/xgfeature"
)

// RenderMarkdown writes an auditable private evaluation report. It describes
// only fields present in the event feed; it makes no screen or defender claim.
func RenderMarkdown(w io.Writer, report Report) error {
	p := reportPrinter{w: w}
	p.printf("# Event-based expected-goals validation\n\n")
	p.printf("Model `%s`, features `%s`, game type `%s`. Ridge %.6g; %d calibration bins; "+
		"%d game-cluster bootstrap samples with seed %d.\n\n", Version, xgfeature.Version, report.GameType,
		report.Config.Ridge, report.Config.CalibrationBins, report.Config.BootstrapSamples, report.Config.Seed)
	p.printf("The model uses recorded shot geometry, shot type, strength, period, and prior-event context. " +
		"The source has no screen or defender-position features, so this evaluation makes no claims about them.\n")
	p.printf("Missing and unrecognized shot types use a neutral reference encoding and remain in coverage; source missingness is not a goal proxy.\n")
	for _, evaluation := range report.Evaluations {
		p.evaluation(evaluation)
	}
	return p.err
}

type reportPrinter struct {
	w   io.Writer
	err error
}

func (p *reportPrinter) evaluation(e Evaluation) {
	p.printf("\n## Holdout %s\n\n", formatSeason(e.HoldoutSeason))
	p.printf("Training coverage: %d eligible of %d candidates (%d goals). ", e.TrainingCoverage.Eligible,
		e.TrainingCoverage.Candidates, e.TrainingCoverage.Goals)
	p.printf("Holdout coverage: %d eligible of %d candidates (%d goals).\n\n", e.HoldoutCoverage.Eligible,
		e.HoldoutCoverage.Candidates, e.HoldoutCoverage.Goals)
	p.printf("Holdout retained %d eligible rows with missing shot type and %d with an unrecognized shot type.\n\n",
		e.HoldoutCoverage.MissingShotType, e.HoldoutCoverage.OtherShotType)
	if len(e.Models) > 0 {
		p.printf("Training feature sources: `%s`.\n\n", strings.Join(e.Models[0].SourceHashes, "`, `"))
	}
	p.printf("| Model | Training seasons | Training cutoff | Model hash |\n")
	p.printf("|---|---|---|---|\n")
	for _, model := range e.Models {
		p.printf("| %s | %s | %s | `%s` |\n", model.Kind, formatSeasons(model.TrainingSeasons), model.TrainingCutoff, model.Hash)
	}
	p.printf("\n| Model | N | Goals | Brier (95%% CI) | Log loss (95%% CI) | ROC AUC (95%% CI) | ECE | Bootstrap |\n")
	p.printf("|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, metric := range e.Metrics {
		p.printf("| %s | %d | %d | %s | %s | %s | %.5f | %d ok, %d failed |\n",
			metric.Model, metric.N, metric.Goals,
			formatMetricInterval(metric.Brier, metric.BrierCI, metric),
			formatMetricInterval(metric.LogLoss, metric.LogLossCI, metric),
			formatMetricInterval(metric.AUC, metric.AUCCI, metric),
			metric.ECE, metric.BootstrapOK, metric.BootstrapFailed)
	}
	p.coverageExclusions(e.HoldoutCoverage.Exclusions)
	p.calibration(e.Calibration)
	p.sparse(e.Sparse)
}

func formatMetricInterval(point float64, interval Interval, metric Metric) string {
	if metric.BootstrapOK+metric.BootstrapFailed == 0 {
		return fmt.Sprintf("%.5f (n/a)", point)
	}
	return fmt.Sprintf("%.5f (%.5f–%.5f)", point, interval.Low, interval.High)
}

func (p *reportPrinter) coverageExclusions(exclusions map[xgfeature.Exclusion]int) {
	if len(exclusions) == 0 {
		return
	}
	reasons := make([]xgfeature.Exclusion, 0, len(exclusions))
	for reason := range exclusions {
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	p.printf("\n### Holdout exclusions\n\n| Reason | Rows |\n|---|---:|\n")
	for _, reason := range reasons {
		p.printf("| %s | %d |\n", reason, exclusions[reason])
	}
}

func (p *reportPrinter) calibration(bins []CalibrationBin) {
	p.printf("\n### Calibration\n\n| Model | Predicted range | N | Goals | Mean predicted | Observed (95%% Wilson CI) |\n")
	p.printf("|---|---:|---:|---:|---:|---:|\n")
	for _, bin := range bins {
		p.printf("| %s | %.2f–%.2f | %d | %d | %.5f | %.5f (%.5f–%.5f) |\n", bin.Model,
			bin.Lower, bin.Upper, bin.N, bin.Goals, bin.MeanPrediction, bin.ObservedRate,
			bin.ObservedCI.Low, bin.ObservedCI.High)
	}
}

func (p *reportPrinter) sparse(cells []SparseCell) {
	p.printf("\n### Sparse holdout situations\n\n")
	if len(cells) == 0 {
		p.printf("No shot-type/strength cell fell below the configured threshold.\n")
		return
	}
	p.printf("Cells below the configured threshold are descriptive only; they are not separate performance claims.\n\n")
	p.printf("| Shot type | Strength | N | Goals | Mean predicted |\n|---|---|---:|---:|---:|\n")
	for _, cell := range cells {
		p.printf("| %s | %s | %d | %d | %.5f |\n", cell.ShotType, cell.Strength, cell.N, cell.Goals, cell.MeanPrediction)
	}
}

func (p *reportPrinter) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

func formatSeason(season int32) string {
	start := season / 10000
	return fmt.Sprintf("%d-%02d", start, (start+1)%100)
}

func formatSeasons(seasons []int32) string {
	ordered := slices.Clone(seasons)
	slices.SortFunc(ordered, func(a, b int32) int { return cmp.Compare(a, b) })
	result := ""
	for i, season := range ordered {
		if i > 0 {
			result += ", "
		}
		result += formatSeason(season)
	}
	return result
}
