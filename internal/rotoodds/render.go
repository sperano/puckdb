package rotoodds

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/matchupodds"
)

// Rendering: probabilities as percentages with one decimal, roto points
// with one (category leverage with two), and the top places summed in the
// standings table.
const (
	percentScale = 100
	topPlaces    = 3
)

// RenderMarkdown writes the report as Markdown.
func RenderMarkdown(w io.Writer, r Report) error {
	var b strings.Builder
	renderHeader(&b, r)
	renderStandings(&b, r)
	renderRanks(&b, r)
	renderCategories(&b, r)
	renderLeverage(&b, r)
	renderGames(&b, r)
	renderCoverage(&b, r)
	renderList(&b, "Warnings", warningLines(r.Warnings))
	renderList(&b, "Assumptions", Assumptions)
	_, err := io.WriteString(w, b.String())
	return err
}

func renderHeader(b *strings.Builder, r Report) {
	fmt.Fprintf(b, "# Rotisserie odds: %s (%s), season %d-%d\n\n", r.LeagueName, r.LeagueKey, r.Season, r.Season+1)
	fmt.Fprintf(b, "- Clock: %s (fantasy day %s)\n", r.Now.UTC().Format(time.RFC3339), r.Today.Format(dateLayout))
	fmt.Fprintf(b, "- Season: %s to %s\n", r.SeasonStart.Format(dateLayout), r.SeasonEnd.Format(dateLayout))
	if r.CurrentThrough.IsZero() {
		b.WriteString("- Season to date: no day played yet\n")
	} else {
		fmt.Fprintf(b, "- Season to date: through %s\n", r.CurrentThrough.Format(dateLayout))
	}
	switch {
	case !r.Remaining():
		b.WriteString("- Simulation: none, the season is over: these are the final standings\n")
	case r.Odds.Settled:
		b.WriteString("- Simulation: none, no team has a start left (see the warnings): these are the current standings\n")
	default:
		fmt.Fprintf(b, "- Simulation: %d draws, seed %d, from %s\n", r.Odds.Draws, r.Seed, r.windowStart().Format(dateLayout))
	}
	abbrs := make([]string, len(r.Rules.Categories))
	for k, c := range r.Rules.Categories {
		abbrs[k] = c.Abbr
	}
	fmt.Fprintf(b, "- Rules: %d teams; categories %s; games limit %s\n\n", len(r.Teams), strings.Join(abbrs, ", "), limitText(r.Rules))
}

func limitText(rules Rules) string {
	switch {
	case rules.GamesLimit.Source == LimitUnstated:
		return "not stated (none applied)"
	case rules.GamesLimit.PerSlot == 0:
		return fmt.Sprintf("none (%s)", rules.GamesLimit.Source)
	}
	return fmt.Sprintf("%d per starting slot (%s)", rules.GamesLimit.PerSlot, rules.GamesLimit.Source)
}

func renderStandings(b *strings.Builder, r Report) {
	b.WriteString("## Final standings\n\n")
	b.WriteString("| Team | Points now | Place now | Points (P10-P90) | Expected rank | P(1st) | P(top 3) | P(last) | P(tied) |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for t, team := range r.Odds.Teams {
		top := 0.0
		for _, p := range team.Rank[:min(topPlaces, len(team.Rank))] {
			top += p
		}
		fmt.Fprintf(b, "| %s | %.1f | %s | %.1f (%.1f-%.1f) | %.2f | %s | %s | %s | %s |\n", r.Teams[t].Name,
			team.CurrentPoints, placeText(team.CurrentPlace), team.Points.Mean, team.Points.P10, team.Points.P90,
			team.ExpectedRank, pct(team.Rank[0]), pct(top), pct(team.Rank[len(team.Rank)-1]), pct(team.Tied))
	}
	b.WriteString("\n")
}

func placeText(p Place) string {
	if p.Tied == 0 {
		return strconv.Itoa(p.Best())
	}
	return fmt.Sprintf("T%d-%d", p.Best(), p.Worst())
}

func pct(p float64) string { return fmt.Sprintf("%.1f%%", p*percentScale) }

func renderRanks(b *strings.Builder, r Report) {
	b.WriteString("## Rank distribution\n\n| Team |")
	n := len(r.Teams)
	for rank := 1; rank <= n; rank++ {
		fmt.Fprintf(b, " %d |", rank)
	}
	b.WriteString("\n|---|" + strings.Repeat("---:|", n) + "\n")
	for t, team := range r.Odds.Teams {
		fmt.Fprintf(b, "| %s |", r.Teams[t].Name)
		for _, p := range team.Rank {
			fmt.Fprintf(b, " %s |", pct(p))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

// categoryTable writes one row per team and one column per category.
func categoryTable(b *strings.Builder, r Report, title, note string, cell func(CategoryOdds) string) {
	fmt.Fprintf(b, "## %s\n\n%s\n\n| Team |", title, note)
	for _, c := range r.Rules.Categories {
		fmt.Fprintf(b, " %s |", c.Abbr)
	}
	b.WriteString("\n|---|" + strings.Repeat("---:|", len(r.Rules.Categories)) + "\n")
	for t, team := range r.Odds.Teams {
		fmt.Fprintf(b, "| %s |", r.Teams[t].Name)
		for _, c := range team.Categories {
			fmt.Fprintf(b, " %s |", cell(c))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

func renderCategories(b *strings.Builder, r Report) {
	categoryTable(b, r, "Category values", "Season to date, then the final value's mean (P10-P90).", func(c CategoryOdds) string {
		now := "-"
		if c.CurrentDefined {
			now = value(c.Category, c.Current)
		}
		if c.Undefined == r.Odds.Draws {
			return now + " → -"
		}
		return fmt.Sprintf("%s → %s (%s-%s)", now, value(c.Category, c.Final.Mean), value(c.Category, c.Final.P10), value(c.Category, c.Final.P90))
	})
	categoryTable(b, r, "Category points", "Roto points now, then their mean (P10-P90).", func(c CategoryOdds) string {
		return fmt.Sprintf("%.1f → %.1f (%.1f-%.1f)", c.CurrentPoints, c.Points.Mean, c.Points.P10, c.Points.P90)
	})
}

// value formats a category value: ratios at their displayed precision,
// counts with one decimal.
func value(c matchupodds.Category, v float64) string {
	if c.Ratio != matchupodds.RatioNone {
		return strconv.FormatFloat(v, 'f', c.Decimals, 64)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func renderLeverage(b *strings.Builder, r Report) {
	if r.Odds.Settled {
		b.WriteString("## Category leverage\n\nNo start is left: no category can move.\n\n")
		return
	}
	categoryTable(b, r, "Category leverage",
		"Expected roto points gained (+) and lost (-) by finishing one average standings gap better or worse in the category.",
		func(c CategoryOdds) string { return fmt.Sprintf("+%.2f / -%.2f", c.Leverage.Gain, c.Leverage.Loss) })
}

func renderGames(b *strings.Builder, r Report) {
	b.WriteString("## Games by position\n\nGames counted now (of the limit), then the final mean and the share of draws reaching the limit.\n\n| Team |")
	for _, position := range r.Rules.Starting {
		fmt.Fprintf(b, " %s |", position)
	}
	b.WriteString(" Lost so far | Lost (mean, rest) |\n|---|" + strings.Repeat("---:|", len(r.Rules.Starting)+2) + "\n")
	for t, team := range r.Odds.Teams {
		fmt.Fprintf(b, "| %s |", r.Teams[t].Name)
		for _, g := range team.Games {
			if g.Limit == 0 {
				fmt.Fprintf(b, " %d → %.1f |", g.Current, g.Final.Mean)
				continue
			}
			fmt.Fprintf(b, " %d/%d → %.1f (%s) |", g.Current, g.Limit, g.Final.Mean, pct(g.Exhausted))
		}
		fmt.Fprintf(b, " %d | %.1f |\n", r.Teams[t].LostGames, team.LostGames)
	}
	b.WriteString("\n")
}

func renderCoverage(b *strings.Builder, r Report) {
	b.WriteString("## Coverage\n\n")
	if r.Remaining() {
		f := r.Forecast
		fmt.Fprintf(b, "- Forecast: %d players (%d from the projection, %d from their position's cohort, %d sparse, %d skipped without a club); %d games played before the cutoff, %d scheduled\n",
			f.Players, f.ProjectionPrior, f.CohortPrior, f.Sparse, f.SkippedNoClub, f.PlayedGames, f.ScheduledGames)
	}
	for t, team := range r.Teams {
		line := fmt.Sprintf("- %s: %d day(s) without a roster, %d unmatched starting player-day(s)", team.Name, len(team.MissingRosterDays), team.UnmatchedActive)
		if !team.RosterDate.IsZero() {
			line += fmt.Sprintf("; rest of season played with the roster of %s", team.RosterDate.Format(dateLayout))
		}
		if t < len(r.Odds.Teams) && r.Remaining() {
			cov := r.Odds.Teams[t].Coverage
			line += fmt.Sprintf(", %d start(s) left, %d not forecast", cov.Starts, len(cov.UnforecastStarts))
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n")
}

func warningLines(warnings []Warning) []string {
	lines := make([]string, len(warnings))
	for i, w := range warnings {
		lines[i] = fmt.Sprintf("`%s`: %s", w.Code, w.Message)
	}
	return lines
}

func renderList(b *strings.Builder, title string, lines []string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if len(lines) == 0 {
		b.WriteString("None.\n\n")
		return
	}
	for _, line := range lines {
		fmt.Fprintf(b, "- %s\n", line)
	}
	b.WriteString("\n")
}
