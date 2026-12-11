package matchupodds

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/draft"
)

// percentScale converts a probability to percent.
const percentScale = 100

// RenderMarkdown writes the report as Markdown.
func RenderMarkdown(w io.Writer, r Report) error {
	var b strings.Builder
	r.renderHeader(&b)
	r.renderCategories(&b)
	r.renderGoalies(&b)
	r.renderDistribution(&b)
	r.renderLineups(&b)
	r.renderCoverage(&b)
	renderList(&b, "Warnings", warningLines(r.Warnings))
	renderList(&b, "Rule issues", issueLines(r.Rules))
	renderList(&b, "Assumptions", Assumptions)
	_, err := io.WriteString(w, b.String())
	return err
}

func (r Report) renderHeader(b *strings.Builder) {
	fmt.Fprintf(b, "# Matchup odds: %s vs %s\n\n", r.teamLabel(0), r.teamLabel(1))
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
	fmt.Fprintf(b, "- %d draws, seed %d\n\n", r.Draws, r.Seed)
	o := r.Odds
	fmt.Fprintf(b, "**%s**: win %s, tie %s, loss %s; expected categories won %.2f, lost %.2f.\n\n",
		r.teamLabel(0), pct(o.Win), pct(o.Tie), pct(o.Loss), o.ExpectedWon, o.ExpectedLost)
}

func (r Report) teamLabel(t int) string {
	if r.Teams[t].Name != "" {
		return r.Teams[t].Name
	}
	return fmt.Sprintf("team %d", r.Teams[t].TeamID)
}

func (r Report) renderCategories(b *strings.Builder) {
	b.WriteString("## Categories\n\n")
	fmt.Fprintf(b, "| Category | %s now | %s now | %s final (P10-P90) | %s final (P10-P90) | Win | Tie | Loss | In play |\n",
		r.teamLabel(0), r.teamLabel(1), r.teamLabel(0), r.teamLabel(1))
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---|\n")
	for _, c := range r.Odds.Categories {
		abbr := c.Category.Abbr
		if c.Category.Direction == draft.LowerIsBetter {
			abbr += " (lower wins)"
		}
		if c.MinimumUnknown {
			abbr += " (no stated goalie minimum)"
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s | %s | %s | %s |\n", abbr,
			current(c, 0), current(c, 1), final(c, 0), final(c, 1), pct(c.Win), pct(c.Tie), pct(c.Loss), yesNo(c.Swingable))
	}
	b.WriteString("\n")
}

func current(c CategoryOdds, t int) string {
	if !c.Sides[t].CurrentDefined {
		return "-"
	}
	return c.Category.format(c.Sides[t].Current)
}

func final(c CategoryOdds, t int) string {
	s := c.Sides[t]
	text := fmt.Sprintf("%s (%s-%s)", c.Category.formatMean(s.Final.Mean), c.Category.format(s.Final.P10), c.Category.format(s.Final.P90))
	if s.Undefined > 0 {
		text += fmt.Sprintf(", undefined in %d draws", s.Undefined)
	}
	return text
}

// format shows a value at the category's compared precision.
func (c Category) format(v float64) string {
	return fmt.Sprintf("%.*f", c.Decimals, v)
}

// meanExtraDecimals shows a count's mean with one decimal.
const meanExtraDecimals = 1

func (c Category) formatMean(v float64) string {
	if c.Ratio != RatioNone {
		return c.format(v)
	}
	return fmt.Sprintf("%.*f", meanExtraDecimals, v)
}

func (r Report) renderGoalies(b *strings.Builder) {
	if !r.Rules.HasGoalieCategory() {
		return
	}
	minimum := "not stated"
	if r.Rules.MinGoalieGames.Stated {
		minimum = fmt.Sprint(r.Rules.MinGoalieGames.Value)
	}
	fmt.Fprintf(b, "## Goalie appearances (minimum %s)\n\n", minimum)
	for t, g := range r.Odds.Goalies {
		fmt.Fprintf(b, "- %s: %d so far, %.1f expected by the week's end (P10-P90 %.0f-%.0f), below the minimum in %s of draws\n",
			r.teamLabel(t), g.Current, g.Final.Mean, g.Final.P10, g.Final.P90, pct(g.BelowMinimum))
	}
	b.WriteString("\n")
}

func (r Report) renderDistribution(b *strings.Builder) {
	b.WriteString("## Categories won\n\n| Categories | Won | Lost |\n|---:|---:|---:|\n")
	for k := range r.Odds.CategoriesWon {
		fmt.Fprintf(b, "| %d | %s | %s |\n", k, pct(r.Odds.CategoriesWon[k]), pct(r.Odds.CategoriesLost[k]))
	}
	b.WriteString("\n")
}

func (r Report) renderLineups(b *strings.Builder) {
	if !r.Remaining() {
		return
	}
	b.WriteString("## Lineups for the rest of the week\n\n")
	for t, team := range r.Teams {
		fmt.Fprintf(b, "%s (roster of %s):\n\n", r.teamLabel(t), team.RosterDate.Format(dateLayout))
		for _, day := range team.Lineups {
			names := make([]string, 0, len(day.Started))
			for _, id := range day.Started {
				names = append(names, r.Name(id))
			}
			if len(names) == 0 {
				names = append(names, "no start")
			}
			fmt.Fprintf(b, "- %s: %s\n", day.Date.Format(dateLayout), strings.Join(names, ", "))
		}
		b.WriteString("\n")
	}
}

func (r Report) renderCoverage(b *strings.Builder) {
	b.WriteString("## Coverage\n\n")
	f := r.Forecast
	fmt.Fprintf(b, "- Forecast: %d players (%d from the projection, %d from their position's cohort, %d sparse), %d games played before the cutoff, %d left in the window\n",
		f.Players, f.ProjectionPrior, f.CohortPrior, f.Sparse, f.PlayedGames, f.ScheduledGames)
	for t := range r.Teams {
		c := r.Odds.Coverage[t]
		fmt.Fprintf(b, "- %s: %d starts left, %d without a forecast\n", r.teamLabel(t), c.Starts, len(c.UnforecastStarts))
	}
	b.WriteString("\n")
}

func renderList(b *strings.Builder, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", title)
	for _, line := range lines {
		fmt.Fprintf(b, "- %s\n", line)
	}
	b.WriteString("\n")
}

func warningLines(warnings []Warning) []string {
	lines := make([]string, 0, len(warnings))
	for _, w := range warnings {
		lines = append(lines, fmt.Sprintf("`%s`: %s", w.Code, w.Message))
	}
	return lines
}

func issueLines(rules Rules) []string {
	lines := make([]string, 0, len(rules.Issues))
	for _, issue := range rules.Issues {
		lines = append(lines, issue.String())
	}
	return lines
}

func pct(p float64) string { return fmt.Sprintf("%.1f%%", p*percentScale) }

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
