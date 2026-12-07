package forecast

import (
	"fmt"
	"io"
)

// RenderMarkdown writes the report as Markdown: the configuration, one row
// per holdout, then the player and club metrics grouped by statistic so the
// models of one statistic sit together.
func RenderMarkdown(w io.Writer, title string, r Report) error {
	p := &printer{w: w}
	p.printf("# %s\n\n", title)
	c := r.Config
	p.printf("Draws %d, seed %d, players active within %d days of the cutoff. ", c.Draws, c.Seed, r.ActiveDays)
	p.printf("Priors: rates %g games (cohort %g), availability %g games with a %g-game half-life, "+
		"shooting %g shots, saves %g shots, faceoffs %g, power play %g points. "+
		"Game shapes: club %g, player %g.\n\n",
		c.RatePriorGames, c.CohortPriorGames, c.AvailabilityPriorGames, c.AvailabilityHalfLifeGames,
		c.ShootingPriorShots, c.SavePriorShots, c.FaceoffPriorDraws, c.PowerPlayPriorPoints,
		c.TeamGameShape, c.PlayerGameShape)
	p.printf("## Holdouts\n\n")
	p.printf("| Cutoff | Window | Forecast | Projection prior | Cohort prior | Sparse | No club | Evaluated | Clubs |\n")
	p.printf("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, h := range r.Cases {
		p.printf("| %s | %s – %s | %d | %d | %d | %d | %d | %d | %d |\n", day(h.Cutoff), day(h.From), day(h.Through),
			h.Coverage.Players, h.Coverage.ProjectionPrior, h.Coverage.CohortPrior, h.Coverage.Sparse,
			h.Coverage.SkippedNoClub, h.Evaluated, h.Clubs)
	}
	for _, scope := range []string{ScopePlayer, ScopeClub} {
		p.printf("\n## Metrics: %s totals\n\n", scope)
		p.printf("| Stat | Model | N | MAE | CRPS | Cov 50%% | Cov 80%% | PIT max dev | Mean forecast | Mean outcome |\n")
		p.printf("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, m := range metricsByStat(r.Metrics, scope) {
			p.printf("| %s | %s | %d | %.4f | %.4f | %.3f | %.3f | %.3f | %.4f | %.4f |\n", m.Stat, m.Model, m.N,
				m.MAE, m.CRPS, m.Coverage50, m.Coverage80, m.PITDeviation(), m.MeanFcst, m.MeanOutcome)
		}
	}
	return p.err
}

// metricsByStat returns scope's metrics grouped by statistic in their
// first-appearance order, models in report order within each.
func metricsByStat(metrics []Metric, scope string) []Metric {
	var order []string
	byStat := map[string][]Metric{}
	for _, m := range metrics {
		if m.Scope != scope {
			continue
		}
		if _, ok := byStat[m.Stat]; !ok {
			order = append(order, m.Stat)
		}
		byStat[m.Stat] = append(byStat[m.Stat], m)
	}
	var result []Metric
	for _, stat := range order {
		result = append(result, byStat[stat]...)
	}
	return result
}

type printer struct {
	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}
