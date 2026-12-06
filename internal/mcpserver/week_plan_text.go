package mcpserver

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/weekplan"
)

// Statuses of a weekly plan result.
const (
	weekPlanStatusBlocked  = "blocked"
	weekPlanStatusPlans    = "plans"
	weekPlanStatusBaseline = "baseline_best"
	// weekPlanValueDecimals prints values and counting totals (12.35);
	// weekPlanRatioDecimals prints ratio categories (2.714, 0.912).
	weekPlanValueDecimals = 2
	weekPlanRatioDecimals = 3
	sectionPrefix         = "## "
	listPrefix            = "- "
)

// isRatioCategory reports whether a Yahoo stat is a ratio category (GAA,
// SV%), printed with more decimals.
func isRatioCategory(statID int) bool {
	_, stat, ok := projection.YahooCategoryStat(statID)
	_, ratio := ratioStats[stat]
	return ok && ratio
}

// weekPlanText renders a report for Maurice.
func weekPlanText(r weekplan.Report, teamName string) string {
	var b strings.Builder
	b.WriteString(weekPlanHeader(r, teamName).String() + "\n")
	if len(r.Blocking) > 0 {
		writeRuleIssues(&b, "blocking_rules", r.Blocking)
		writeRuleIssues(&b, "rule_issues", r.Issues)
		return b.String()
	}
	writeList(&b, "warnings", warningLines(r.Warnings))
	b.WriteString(sectionPrefix + "baseline (no move)\n")
	writePlanBody(&b, r, r.Baseline)
	for _, plan := range r.Plans {
		fmt.Fprintf(&b, "%splan %d: %d add(s), value %s (gain %s over the baseline)\n", sectionPrefix, plan.Rank,
			len(plan.Moves), formatValue(plan.Value), signed(plan.Gain, weekPlanValueDecimals))
		writeMoves(&b, r, plan.Moves)
		b.WriteString("category deltas: " + deltaLine(plan.Deltas) + "\n")
		writePlanBody(&b, r, plan.Plan)
		writeSubList(&b, "projection notes", plan.ProjectionNotes)
	}
	writeList(&b, "assumptions", append(append([]string{}, r.Assumptions...), r.WeightNotes...))
	writeRuleIssues(&b, "rule_issues", r.Issues)
	return b.String()
}

func weekPlanHeader(r weekplan.Report, teamName string) metadataHeader {
	var h metadataHeader
	h.add("league_id", r.LeagueID)
	h.add("league_key", r.LeagueKey)
	h.add("season", r.Season)
	h.add("team_id", r.TeamID)
	h.add("team", teamName)
	h.add(weekPlanFromArg, dateCell(r.From))
	h.add(weekPlanToArg, dateCell(r.To))
	h.add("now", timeCell(r.Now))
	h.add("submits", "nothing (recommendations only)")
	h.add("status", weekPlanStatus(r))
	if len(r.Blocking) > 0 {
		return h
	}
	h.add("roster_date", dateCell(r.RosterDate))
	h.add("season_adds", r.SeasonAdds)
	h.add("week_adds", r.WeekAdds)
	h.add("adds_remaining", addsRemaining(r.Budget))
	h.add(maxAddsParam.name, r.MaxAdds)
	h.add(carryGamesArg, strconv.FormatFloat(r.CarryGames, 'g', -1, 64))
	h.add("projection", r.Projection.SnapshotID)
	h.add("projection_model", r.Projection.ModelVersion)
	h.add("projection_as_of", timeCell(r.Projection.AsOf))
	h.add("projection_data_through", dateCell(r.Projection.DataThrough))
	h.add("ranking_snapshot", r.RankingSnapshot)
	h.add("schedule_fetched_at", timeCell(r.Schedule.FetchedAt))
	h.add("clubs_without_schedule", len(r.Schedule.MissingClubs))
	h.add("imported_games_through", dateCell(r.ScheduledThrough))
	h.add("candidates", r.Candidates)
	h.add("not_offered", r.NotOffered)
	return h
}

func weekPlanStatus(r weekplan.Report) string {
	switch {
	case len(r.Blocking) > 0:
		return weekPlanStatusBlocked
	case len(r.Plans) > 0:
		return weekPlanStatusPlans
	}
	return weekPlanStatusBaseline
}

// addsRemaining is the budget's count, "unlimited" when no limit is
// stated, and marked as an upper bound while a limit is unstated.
func addsRemaining(b planner.AddBudget) string {
	if !b.Limited {
		return "unlimited"
	}
	if len(b.Unstated) > 0 {
		return fmt.Sprintf("at most %d", b.Remaining)
	}
	return strconv.Itoa(b.Remaining)
}

func warningLines(warnings []weekplan.Warning) []string {
	lines := make([]string, 0, len(warnings))
	for _, w := range warnings {
		lines = append(lines, w.Code+": "+w.Message)
	}
	return lines
}

// writeList writes a titled list; an empty list says none.
func writeList(b *strings.Builder, title string, lines []string) {
	b.WriteString(sectionPrefix + title + "\n")
	if len(lines) == 0 {
		b.WriteString(listPrefix + "none\n")
	}
	for _, line := range lines {
		b.WriteString(listPrefix + line + "\n")
	}
}

// writeSubList writes a titled list inside a section; nothing when empty.
func writeSubList(b *strings.Builder, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	b.WriteString(title + ":\n")
	for _, line := range lines {
		b.WriteString(listPrefix + line + "\n")
	}
}

func writeRuleIssues(b *strings.Builder, title string, issues []planner.RuleIssue) {
	lines := make([]string, 0, len(issues))
	for _, issue := range issues {
		lines = append(lines, issue.String())
	}
	writeList(b, title, lines)
}

// writePlanBody writes a plan's totals and its daily lineups.
func writePlanBody(b *strings.Builder, r weekplan.Report, plan planner.Plan) {
	fmt.Fprintf(b, "value %s, starts %d, goalie starts %d\n", formatValue(plan.Value), plan.Starts, plan.GoalieStarts)
	b.WriteString("totals: " + totalsLine(plan.Totals) + "\n")
	b.WriteString("lineups:\n")
	for _, d := range plan.Days {
		slots := make([]string, 0, len(d.Assignments))
		for _, a := range d.Assignments {
			slots = append(slots, a.Slot+" "+r.Name(a.YahooPlayerID))
		}
		lineup := strings.Join(slots, ", ")
		if lineup == "" {
			lineup = "no start"
		}
		fmt.Fprintf(b, "%s%s (value %s): %s\n", listPrefix, dateCell(d.Date), formatValue(d.Value), lineup)
	}
}

// writeMoves writes each move with the added player's line and the drop's
// cost.
func writeMoves(b *strings.Builder, r weekplan.Report, moves []planner.PlannedMove) {
	b.WriteString("moves:\n")
	for _, m := range moves {
		line := fmt.Sprintf("%s%s add %s", listPrefix, dateCell(m.Day), playerLabel(r, m.AddYahooPlayerID))
		if m.DropYahooPlayerID != 0 {
			line += " and drop " + playerLabel(r, m.DropYahooPlayerID)
		}
		line += fmt.Sprintf(": the add starts %d (%s)", m.AddedStarts, totalsLine(m.AddedTotals))
		if m.DropYahooPlayerID != 0 {
			line += fmt.Sprintf("; the drop gives up %d start(s) (%s), window value %s, carry value %s",
				m.DropCost.Starts, totalsLine(m.DropCost.Totals), formatValue(m.DropCost.WindowValue), formatValue(m.DropCost.CarryValue))
		}
		b.WriteString(line + "\n")
	}
}

// playerLabel names a player with his positions, club, status and the
// projection's uncertainty.
func playerLabel(r weekplan.Report, id int) string {
	p := r.Players[id]
	details := []string{strings.Join(p.EligiblePositions, "/")}
	if p.Team != "" {
		details = append(details, p.Team)
	}
	details = append(details, string(p.Availability))
	if p.Projected {
		details = append(details, "uncertainty "+strconv.FormatFloat(p.Uncertainty, 'f', weekPlanValueDecimals, 64))
	} else {
		details = append(details, "no projection")
	}
	return fmt.Sprintf("%s [Yahoo %d; %s]", r.Name(id), id, strings.Join(details, "; "))
}

func totalsLine(totals []planner.CategoryTotal) string {
	parts := make([]string, 0, len(totals))
	for _, t := range totals {
		value := "n/a"
		if t.Defined {
			value = categoryValue(t.StatID, t.Value)
		}
		parts = append(parts, t.Abbr+" "+value)
	}
	return strings.Join(parts, ", ")
}

// deltaLine prints each category's change, marked better or worse by the
// category's direction; a change that prints as zero carries neither.
func deltaLine(deltas []planner.CategoryDelta) string {
	parts := make([]string, 0, len(deltas))
	for _, d := range deltas {
		if !d.Defined {
			parts = append(parts, d.Abbr+" n/a")
			continue
		}
		decimals := weekPlanValueDecimals
		if isRatioCategory(d.StatID) {
			decimals = weekPlanRatioDecimals
		}
		if roundsToZero(d.Delta, decimals) {
			parts = append(parts, d.Abbr+" "+signed(0, decimals))
			continue
		}
		part := d.Abbr + " " + signed(d.Delta, decimals)
		if d.Delta > 0 == (d.Direction != draft.LowerIsBetter) {
			part += " (better)"
		} else {
			part += " (worse)"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func categoryValue(statID int, value float64) string {
	if isRatioCategory(statID) {
		return strconv.FormatFloat(value, 'f', weekPlanRatioDecimals, 64)
	}
	return formatValue(value)
}

func formatValue(value float64) string {
	return strconv.FormatFloat(value, 'f', weekPlanValueDecimals, 64)
}

func signed(value float64, decimals int) string {
	text := strconv.FormatFloat(value, 'f', decimals, 64)
	if value > 0 {
		return "+" + text
	}
	return text
}

// roundsToZero reports whether value prints as zero at decimals, so a
// change too small to show carries no better or worse marker.
func roundsToZero(value float64, decimals int) bool {
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(value, 'f', decimals, 64), 64)
	return err == nil && rounded == 0
}

// dateCell prints a fantasy day, "" when unknown.
func dateCell(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.DateOnly)
}
