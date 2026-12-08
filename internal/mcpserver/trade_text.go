package mcpserver

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/trade"
	"github.com/sperano/puckdb/internal/tradecompare"
	"github.com/sperano/puckdb/internal/tradeeval"
)

// tradeStatusBlocked is the status of a league whose rules block planning.
const tradeStatusBlocked = "blocked"

// percent converts a share to a percentage.
const percent = 100

// tradeText renders a trade comparison for Maurice; names are the two
// teams' names.
func tradeText(r tradecompare.Report, names [2]string) string {
	var b strings.Builder
	b.WriteString(tradeHeader(r, names).String() + "\n")
	if len(r.Blocking) > 0 {
		writeRuleIssues(&b, "blocking_rules", r.Blocking)
		writeRuleIssues(&b, "rule_issues", r.Issues)
		return b.String()
	}
	lines := make([]string, 0, len(r.Warnings))
	for _, w := range r.Warnings {
		lines = append(lines, w.Code+": "+w.Message)
	}
	writeList(&b, "warnings", lines)
	writeTradeMoves(&b, r, names)
	writeList(&b, "problems", problemLines(r, names))
	if r.Evaluation == nil {
		b.WriteString("not evaluated: " + r.NotEvaluable + "\n")
		writeRuleIssues(&b, "rule_issues", r.Issues)
		return b.String()
	}
	for i, team := range r.Evaluation.Teams {
		writeTeamOutcome(&b, r, names[i], team)
	}
	writeSensitivity(&b, r, names)
	writeList(&b, "assumptions", append(append([]string{}, r.Evaluation.Assumptions...), r.WeightNotes...))
	writeRuleIssues(&b, "rule_issues", r.Issues)
	return b.String()
}

func tradeHeader(r tradecompare.Report, names [2]string) metadataHeader {
	var h metadataHeader
	h.add("league_id", r.LeagueID)
	h.add("league_key", r.LeagueKey)
	h.add("season", r.Season)
	h.add("team_id", r.Teams[0].TeamID)
	h.add("team", names[0])
	h.add(otherTeamIDParam.name, r.Teams[1].TeamID)
	h.add("other_team", names[1])
	h.add(horizonDaysParam.name, r.HorizonDays)
	h.add("now", timeCell(r.Now))
	h.add("submits", "nothing (recommendations only)")
	if len(r.Blocking) > 0 {
		h.add("status", tradeStatusBlocked)
		return h
	}
	h.add("status", string(r.Scenario.Status))
	h.add("from", dateCell(r.Scenario.Horizon.From))
	h.add("to", dateCell(r.Scenario.Horizon.To))
	h.add("process_day", dateCell(r.Scenario.ProcessDay))
	h.add("roster_dates", dateCell(r.RosterDates[0])+","+dateCell(r.RosterDates[1]))
	h.add("league_roster_date", dateCell(r.PoolRosterDate))
	h.add("schedule_fetched_at", timeCell(r.Schedule.FetchedAt))
	h.add("clubs_without_schedule", len(r.Schedule.MissingClubs))
	if r.Evaluation != nil {
		h.add("draws", r.Evaluation.Draws)
		h.add("latest_game", dateCell(r.LatestGame))
		h.add("projection_as_of", dateCell(r.Projection.AsOf))
		h.add("forecast_players", r.Forecast.Players)
	}
	return h
}

func writeTradeMoves(b *strings.Builder, r tradecompare.Report, names [2]string) {
	b.WriteString(sectionPrefix + "trade\n")
	for i, team := range r.Teams {
		line := fmt.Sprintf("%s%s sends %s", listPrefix, names[i], tradePlayers(r, team.Sends))
		if len(team.Drops) > 0 {
			line += "; drops " + tradePlayers(r, team.Drops)
		}
		b.WriteString(line + "\n")
	}
}

func tradePlayers(r tradecompare.Report, ids []int) string {
	if len(ids) == 0 {
		return "nobody"
	}
	labels := make([]string, len(ids))
	for i, id := range ids {
		labels[i] = tradePlayer(r, id)
	}
	return strings.Join(labels, ", ")
}

// tradePlayer names a player with his Yahoo ID, positions and club.
func tradePlayer(r tradecompare.Report, id int) string {
	p, ok := r.Players[id]
	if !ok || p.Name == "" {
		return fmt.Sprintf("Yahoo %d", id)
	}
	details := []string{fmt.Sprintf("Yahoo %d", id)}
	if len(p.Positions) > 0 {
		details = append(details, strings.Join(p.Positions, "/"))
	}
	if p.Team != "" {
		details = append(details, p.Team)
	}
	return fmt.Sprintf("%s [%s]", p.Name, strings.Join(details, "; "))
}

func problemLines(r tradecompare.Report, names [2]string) []string {
	var lines []string
	for _, group := range []struct {
		kind     string
		problems []trade.Problem
	}{{"infeasible", r.Scenario.Infeasible}, {"unknown", r.Scenario.Unknown}} {
		for _, p := range group.problems {
			line := fmt.Sprintf("%s %s", group.kind, p.Code)
			for i, team := range r.Teams {
				if p.TeamID != 0 && p.TeamID == team.TeamID {
					line += " (" + names[i] + ")"
				}
			}
			lines = append(lines, line+": "+p.Detail)
		}
	}
	return lines
}

func writeTeamOutcome(b *strings.Builder, r tradecompare.Report, name string, team tradeeval.TeamEvaluation) {
	fmt.Fprintf(b, "%s%s (team %d)\n", sectionPrefix, name, team.TeamID)
	b.WriteString("value change: " + valueLine(team.Value) + "\n")
	b.WriteString("categories (before -> after mean, change mean [P10, P90], share of draws better/worse):\n")
	for _, c := range team.Categories {
		b.WriteString(listPrefix + categoryLine(c) + "\n")
	}
	if len(team.Replacements) > 0 {
		b.WriteString("replacements added:\n")
		for _, rep := range team.Replacements {
			fmt.Fprintf(b, "%s%s from %s, expected gain %s\n", listPrefix, tradePlayer(r, rep.Player.YahooPlayerID),
				dateCell(rep.JoinDay), signed(rep.ExpectedGain, weekPlanValueDecimals))
		}
	}
	b.WriteString("players (starts before -> after, expected games before -> after):\n")
	for _, p := range team.Players {
		note := ""
		if !p.Forecast {
			note = ", no forecast"
		}
		fmt.Fprintf(b, "%s%s %s: %d -> %d, %s -> %s%s\n", listPrefix, tradePlayer(r, p.YahooPlayerID), p.Change,
			p.StartsBefore, p.StartsAfter, formatValue(p.GamesBefore), formatValue(p.GamesAfter), note)
	}
}

// valueLine prints the weighted value change's distribution and the share
// of draws it rises in.
func valueLine(v tradeeval.ValueOutcome) string {
	return fmt.Sprintf("mean %s (P10 %s, P50 %s, P90 %s), rises in %s of draws", signed(v.Delta.Mean, weekPlanValueDecimals),
		signed(v.Delta.P10, weekPlanValueDecimals), signed(v.Delta.P50, weekPlanValueDecimals),
		signed(v.Delta.P90, weekPlanValueDecimals), share(v.Gain))
}

func categoryLine(c tradeeval.CategoryOutcome) string {
	if !c.Defined {
		return c.Abbr + " n/a (no draw defines it)"
	}
	decimals := weekPlanValueDecimals
	if c.Ratio {
		decimals = weekPlanRatioDecimals
	}
	line := fmt.Sprintf("%s %s -> %s, %s [%s, %s], better %s, worse %s", c.Abbr,
		strconv.FormatFloat(c.Before.Mean, 'f', decimals, 64), strconv.FormatFloat(c.After.Mean, 'f', decimals, 64),
		signed(c.Delta.Mean, decimals), signed(c.Delta.P10, decimals), signed(c.Delta.P90, decimals),
		share(c.Better), share(c.Worse))
	if c.Direction == draft.LowerIsBetter {
		line += " (lower is better)"
	}
	if c.Undefined > 0 {
		line += fmt.Sprintf(" (%d draws undefined)", c.Undefined)
	}
	return line
}

func share(s float64) string {
	return strconv.FormatFloat(s*percent, 'f', 0, 64) + "%"
}

func writeSensitivity(b *strings.Builder, r tradecompare.Report, names [2]string) {
	b.WriteString(sectionPrefix + "sensitivity (value change mean, rises in share of draws; category change means)\n")
	if len(r.Sensitivity) == 0 {
		b.WriteString(listPrefix + "none\n")
	}
	for _, v := range r.Sensitivity {
		label := fmt.Sprintf("%d days", v.HorizonDays)
		if !v.Replacements {
			label += " without replacements"
		}
		if v.Err != "" {
			fmt.Fprintf(b, "%s%s: not evaluated: %s\n", listPrefix, label, v.Err)
			continue
		}
		fmt.Fprintf(b, "%s%s (%s):\n", listPrefix, label, v.Status)
		for i, team := range v.Teams {
			fmt.Fprintf(b, "  %s%s: %s, %s, %d replacement(s); %s\n", listPrefix, names[i], signed(team.Value.Delta.Mean, weekPlanValueDecimals),
				share(team.Value.Gain), team.Replacements, categoryMeans(team.Categories))
		}
	}
	if !hasNoReplacementVariant(r.Sensitivity) {
		fmt.Fprintf(b, "no replacement was added over the requested %d days, so no variant without replacements\n", r.HorizonDays)
	}
}

func hasNoReplacementVariant(variants []tradecompare.Variant) bool {
	for _, v := range variants {
		if !v.Replacements {
			return true
		}
	}
	return false
}

func categoryMeans(categories []tradeeval.CategoryOutcome) string {
	parts := make([]string, 0, len(categories))
	for _, c := range categories {
		if !c.Defined {
			parts = append(parts, c.Abbr+" n/a")
			continue
		}
		decimals := weekPlanValueDecimals
		if c.Ratio {
			decimals = weekPlanRatioDecimals
		}
		parts = append(parts, c.Abbr+" "+signed(c.Delta.Mean, decimals))
	}
	return strings.Join(parts, ", ")
}
