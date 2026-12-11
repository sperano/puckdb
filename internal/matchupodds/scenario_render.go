package matchupodds

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/draft"
)

// ScenarioAssumptions are stated by every scenario report, besides the
// baseline's Assumptions.
var ScenarioAssumptions = []string{
	"an added player joins the bench on his first day (by default the day a waiver claim made now processes: the pool does not tell free agents from players on waivers), and his drop leaves that day",
	"a benched player sits on the listed days unless a started game already locked him in; a forced start seats the player ahead of everyone when he has a playable game, a playing status and a free eligible seat; every other choice of the lineups is set by forecast value as in the baseline",
	"a forced goalie start counts only in the draws where his NHL club starts him",
	"the opponent plays the baseline's lineups in every scenario",
}

// Interpretation tells how to read a scenario's change.
var Interpretation = []string{
	"every scenario plays the baseline's draws: a change is the moves' effect on the same simulated games, not different luck",
	fmt.Sprintf("± is the Monte Carlo standard error of the paired change; a change within %g of them is marked `noise` and could vanish with more draws", NoiseZ),
	fmt.Sprintf("the standard error leaves out the forecast's own error: a change beyond noise but under %.0f percentage point is marked `negligible`; neither a `noise` nor a `negligible` change is called better or worse, and every probability is an estimate whose calibration was checked on few weeks", MinMaterialChange*percentScale),
	"the verdict reads the change of matchup points: P(win) plus half P(tie)",
}

// RenderScenariosMarkdown writes the scenario report as Markdown.
func RenderScenariosMarkdown(w io.Writer, r ScenarioReport) error {
	var b strings.Builder
	r.renderScenarioHeader(&b)
	r.renderBaselineCategories(&b)
	r.renderGoalies(&b)
	r.renderLineups(&b)
	for i, s := range r.Scenarios {
		r.renderScenario(&b, i, s)
	}
	r.renderCoverage(&b)
	renderList(&b, "Warnings", warningLines(r.Warnings))
	renderList(&b, "Interpretation", Interpretation)
	renderList(&b, "Rule issues", issueLines(r.Rules))
	renderList(&b, "Assumptions", append(append([]string(nil), Assumptions...), ScenarioAssumptions...))
	_, err := io.WriteString(w, b.String())
	return err
}

func (r ScenarioReport) renderScenarioHeader(b *strings.Builder) {
	fmt.Fprintf(b, "# Matchup scenarios: %s vs %s\n\n", r.teamLabel(0), r.teamLabel(1))
	week := fmt.Sprintf("%s to %s (%s)", r.WeekStart.Format(dateLayout), r.WeekEnd.Format(dateLayout), r.WeekSource)
	if r.Week > 0 {
		week = fmt.Sprintf("week %d, %s", r.Week, week)
	}
	fmt.Fprintf(b, "- League %s (season %d), %s\n", r.LeagueKey, r.Season, week)
	fmt.Fprintf(b, "- Clock %s; forecast cutoff %s\n", r.Now.UTC().Format(time.RFC3339), r.Today.Format(dateLayout))
	if r.CurrentThrough.IsZero() {
		b.WriteString("- Week-to-date totals: none (the week starts today or later)\n")
	} else {
		fmt.Fprintf(b, "- Week-to-date totals through %s\n", r.CurrentThrough.Format(dateLayout))
	}
	fmt.Fprintf(b, "- %d draws, seed %d; the same request gives the same numbers\n\n", r.Draws, r.Seed)
	o := r.Odds
	fmt.Fprintf(b, "**Baseline, %s**: win %s, tie %s, loss %s; matchup points %s (± %s pts); expected categories won %.2f, lost %.2f.\n\n",
		r.teamLabel(0), pct(o.Win), pct(o.Tie), pct(o.Loss), pct(o.Points()), points1(r.PointsStdErr), o.ExpectedWon, o.ExpectedLost)
}

func (r ScenarioReport) renderBaselineCategories(b *strings.Builder) {
	b.WriteString("## Baseline categories\n\n")
	fmt.Fprintf(b, "| Category | %s now | %s now | Win | Tie | Loss | In play |\n", r.teamLabel(0), r.teamLabel(1))
	b.WriteString("|---|---:|---:|---:|---:|---:|---|\n")
	for _, c := range r.Odds.Categories {
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s | %s |\n", categoryLabel(c.Category),
			current(c, 0), current(c, 1), pct(c.Win), pct(c.Tie), pct(c.Loss), yesNo(c.Swingable))
	}
	b.WriteString("\n")
}

func categoryLabel(c Category) string {
	if c.Direction == draft.LowerIsBetter {
		return c.Abbr + " (lower wins)"
	}
	return c.Abbr
}

func (r ScenarioReport) renderScenario(b *strings.Builder, i int, s ScenarioResult) {
	fmt.Fprintf(b, "## Scenario %d: %s\n\n", i+1, scenarioName(i, s.Scenario))
	renderLines(b, "Moves", r.moveLines(s.Scenario))
	if !s.Simulated() {
		renderLines(b, "Not simulated", s.Problems)
		return
	}
	ch, o := s.Change, s.Odds
	fmt.Fprintf(b, "**Verdict: %s.** Matchup points %s → %s (%s); win %s → %s (%s), tie %s → %s (%s), loss %s → %s (%s); "+
		"expected categories won %.2f → %.2f (%s); the matchup result changes in %s of draws.\n\n",
		s.Verdict, pct(r.Odds.Points()), pct(o.Points()), formatChange(ch.Points),
		pct(r.Odds.Win), pct(o.Win), formatChange(ch.Win), pct(r.Odds.Tie), pct(o.Tie), formatChange(ch.Tie),
		pct(r.Odds.Loss), pct(o.Loss), formatChange(ch.Loss),
		r.Odds.ExpectedWon, o.ExpectedWon, formatCount(ch.ExpectedWon), pct(ch.ChangedDraws))
	b.WriteString("| Category | Win | Loss | Points change |\n|---|---:|---:|---:|\n")
	for c, cc := range ch.Categories {
		base, scen := r.Odds.Categories[c], o.Categories[c]
		fmt.Fprintf(b, "| %s | %s → %s | %s → %s | %s |\n", categoryLabel(cc.Category),
			pct(base.Win), pct(scen.Win), pct(base.Loss), pct(scen.Loss), formatChange(cc.Points))
	}
	b.WriteString("\n")
	g := o.Goalies[0]
	if r.Rules.HasGoalieCategory() {
		fmt.Fprintf(b, "Goalie appearances of %s: %.1f expected (baseline %.1f), below the minimum in %s of draws (baseline %s).\n\n",
			r.teamLabel(0), g.Final.Mean, r.Odds.Goalies[0].Final.Mean, pct(g.BelowMinimum), pct(r.Odds.Goalies[0].BelowMinimum))
	}
	renderLines(b, "Notes", s.Notes)
	renderLines(b, fmt.Sprintf("Lineups of %s", r.teamLabel(0)), r.lineupLines(s.Lineups))
}

func scenarioName(i int, s Scenario) string {
	if s.Name != "" {
		return s.Name
	}
	return fmt.Sprintf("scenario %d", i+1)
}

func (r ScenarioReport) moveLines(s Scenario) []string {
	var lines []string
	for _, p := range s.Pickups {
		line := "add " + r.Name(p.AddYahooPlayerID)
		if p.DropYahooPlayerID != 0 {
			line += ", drop " + r.Name(p.DropYahooPlayerID)
		}
		if !p.From.IsZero() {
			line += " from " + p.From.Format(dateLayout)
		}
		lines = append(lines, line)
	}
	for _, c := range s.Bench {
		lines = append(lines, "bench "+r.Name(c.YahooPlayerID)+" "+changeDays(c))
	}
	for _, c := range s.Start {
		lines = append(lines, "start "+r.Name(c.YahooPlayerID)+" "+changeDays(c))
	}
	return lines
}

func changeDays(c LineupChange) string {
	if len(c.Dates) == 0 {
		return "every day left"
	}
	days := make([]string, 0, len(c.Dates))
	for _, d := range c.Dates {
		days = append(days, d.Format(dateLayout))
	}
	return "on " + strings.Join(days, ", ")
}

func (r ScenarioReport) lineupLines(lineups []Lineup) []string {
	lines := make([]string, 0, len(lineups))
	for _, day := range lineups {
		names := make([]string, 0, len(day.Started))
		for _, id := range day.Started {
			names = append(names, r.Name(id))
		}
		if len(names) == 0 {
			names = append(names, "no start")
		}
		lines = append(lines, fmt.Sprintf("%s: %s", day.Date.Format(dateLayout), strings.Join(names, ", ")))
	}
	return lines
}

// renderLines writes a bold-titled list inside a scenario's section.
func renderLines(b *strings.Builder, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n\n", title)
	for _, line := range lines {
		fmt.Fprintf(b, "- %s\n", line)
	}
	b.WriteString("\n")
}

// formatChange shows a probability change in percentage points with its
// standard error and, unless it is material, why not.
func formatChange(c Change) string {
	text := fmt.Sprintf("%+.1f ± %s pts", c.Delta*percentScale, points1(c.StdErr))
	return text + changeLabel(c)
}

// formatCount shows a change of a count with its standard error.
func formatCount(c Change) string {
	return fmt.Sprintf("%+.2f ± %.2f", c.Delta, c.StdErr) + changeLabel(c)
}

func changeLabel(c Change) string {
	switch {
	case c.Delta == 0 && c.StdErr == 0:
		return ""
	case !c.BeyondNoise():
		return ", noise"
	case !c.Material():
		return ", negligible"
	}
	return ""
}

// points1 shows a probability's standard error in percentage points.
func points1(stdErr float64) string {
	return fmt.Sprintf("%.1f", stdErr*percentScale)
}
