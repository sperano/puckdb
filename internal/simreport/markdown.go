package simreport

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// notAvailable is printed for a statistic a sample cannot give (an SD or
// interval below two observations; a mean, rank or win share of none).
const notAvailable = "n/a"

// RenderMarkdown writes the report as Markdown.
func RenderMarkdown(w io.Writer, r Report) error {
	var b strings.Builder
	writeHeader(&b, r)
	writeLeakage(&b, r.Leakage)
	writeRuns(&b, r.Runs)
	writeOutcomes(&b, r.Outcomes)
	writeContrasts(&b, r.Batch.ReferenceArm, r.Contrasts)
	writeAblations(&b, r.Ablations)
	writeCosts(&b, r.Costs)
	writeTools(&b, r.Tools)
	writeList(&b, "Prospective evaluation protocol", r.Protocol, true)
	writeList(&b, "Assumptions", r.Assumptions, false)
	_, err := io.WriteString(w, b.String())
	return err
}

// mdCell escapes a value for a Markdown table mdCell.
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.ReplaceAll(s, "\n", " ")
}

func row(b *strings.Builder, cells ...string) {
	b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
}

func header(b *strings.Builder, cells ...string) {
	row(b, cells...)
	seps := make([]string, len(cells))
	for i := range seps {
		seps[i] = "---"
	}
	row(b, seps...)
}

func num(f float64) string { return fmt.Sprintf("%.2f", f) }

func usd(f float64) string { return fmt.Sprintf("$%.4f", f) }

func optNum(f *float64) string {
	if f == nil {
		return notAvailable
	}
	return num(*f)
}

func interval(e Estimate) string { return intervalWith(e, num) }

// mean prints e's mean, n/a over no observations.
func mean(e Estimate) string { return meanWith(e, num) }

func meanWith(e Estimate, format func(float64) string) string {
	if e.N == 0 {
		return notAvailable
	}
	return format(e.Mean)
}

// sampled prints f when the sample has observations, n/a otherwise (a
// mean rank or win share over no results).
func sampled(e Estimate, f float64) string {
	if e.N == 0 {
		return notAvailable
	}
	return num(f)
}

func intervalWith(e Estimate, format func(float64) string) string {
	if e.CILow == nil || e.CIHigh == nil {
		return notAvailable
	}
	return fmt.Sprintf("[%s, %s]", format(*e.CILow), format(*e.CIHigh))
}

func writeHeader(b *strings.Builder, r Report) {
	s := r.Batch
	fmt.Fprintf(b, "# Strategy lab report: batch %d %q\n\n", s.ID, s.Name)
	fmt.Fprintf(b, "- Status: %s; created %s\n", s.Status, s.CreatedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(b, "- Spec: v%d %s (API build %s)\n", s.SpecVersion, s.SpecHash, s.BuildVersion)
	builds := notAvailable
	if len(s.ResultBuilds) > 0 {
		builds = strings.Join(s.ResultBuilds, ", ")
	}
	fmt.Fprintf(b, "- Result worker builds: %s\n", builds)
	fmt.Fprintf(b, "- Reference arm %q, reference variant %q; report version %d\n\n", s.ReferenceArm, s.ReferenceVariant, r.Version)
}

func writeLeakage(b *strings.Builder, l Leakage) {
	b.WriteString("## Historical memory leakage\n\n")
	b.WriteString(l.Statement + "\n\n")
	header(b, "Arm", "Kind", "Provider/model", "Retrospective runs", "Prospective runs", "Retrospective seasons")
	for _, a := range l.Arms {
		seasons := make([]string, len(a.RetrospectiveSeasons))
		for i, s := range a.RetrospectiveSeasons {
			seasons[i] = fmt.Sprint(s)
		}
		row(b, mdCell(a.Arm), a.Kind, mdCell(a.Provider+"/"+a.Model), fmt.Sprint(a.RetrospectiveRuns),
			fmt.Sprint(a.ProspectiveRuns), strings.Join(seasons, ", "))
	}
	b.WriteString("\n")
}

func writeRuns(b *strings.Builder, acc RunAccounting) {
	b.WriteString("## Runs\n\n")
	statuses := make([]string, 0, len(acc.ByStatus))
	for s := range acc.ByStatus {
		statuses = append(statuses, s)
	}
	sort.Strings(statuses)
	parts := make([]string, len(statuses))
	for i, s := range statuses {
		parts[i] = fmt.Sprintf("%s %d", s, acc.ByStatus[s])
	}
	fmt.Fprintf(b, "%d planned, %d results. By status: %s.\n\n", acc.Planned, acc.Results, strings.Join(parts, ", "))
	if len(acc.Excluded) == 0 {
		return
	}
	b.WriteString("Excluded from every statistic below:\n\n")
	header(b, "Run", "Season", "Seed", "Rotation", "Variant", "Attempts", "Reason", "Last error")
	for _, e := range acc.Excluded {
		row(b, fmt.Sprint(e.Index), fmt.Sprint(e.Season), fmt.Sprint(e.Seed), fmt.Sprint(e.Rotation),
			mdCell(e.Variant), fmt.Sprint(e.Attempts), e.Reason, mdCell(e.LastError))
	}
	b.WriteString("\n")
}

func writeOutcomes(b *strings.Builder, outs []ArmOutcome) {
	b.WriteString("## Outcomes (final roto points)\n\n")
	header(b, "Variant", "Arm", "Runs", "Mean", "SD", "95% CI", "Mean rank", "Wins")
	for _, o := range outs {
		row(b, mdCell(o.Variant), mdCell(o.Arm), fmt.Sprint(o.Points.N), mean(o.Points), optNum(o.Points.SD),
			interval(o.Points), sampled(o.Points, o.MeanRank), sampled(o.Points, o.Wins))
	}
	b.WriteString("\n")
}

func writeContrasts(b *strings.Builder, ref string, cs []Contrast) {
	if len(cs) == 0 {
		return
	}
	fmt.Fprintf(b, "## Arm contrasts against %q (paired within each pool)\n\n", ref)
	header(b, "Variant", "Arm", "Pairs", "Mean difference", "SD", "95% CI")
	for _, c := range cs {
		row(b, mdCell(c.Variant), mdCell(c.Arm), fmt.Sprint(c.Estimate.N), mean(c.Estimate), optNum(c.Estimate.SD), interval(c.Estimate))
	}
	b.WriteString("\n")
}

func writeAblations(b *strings.Builder, as []Ablation) {
	if len(as) == 0 {
		return
	}
	b.WriteString("## Variant ablations (paired by season, seed and draft rotation)\n\n")
	for _, a := range as {
		kind := ""
		if a.ToolAblation {
			kind = " (research tool ablation)"
		}
		changes := "no pool setting differs"
		if len(a.Changes) > 0 {
			changes = strings.Join(a.Changes, "; ")
		}
		fmt.Fprintf(b, "### %s against %s%s\n\n%s\n\n", mdCell(a.Variant), mdCell(a.Against), kind, changes)
		header(b, "Arm", "Pairs", "Mean difference", "SD", "95% CI")
		for _, c := range a.Arms {
			row(b, mdCell(c.Arm), fmt.Sprint(c.Estimate.N), mean(c.Estimate), optNum(c.Estimate.SD), interval(c.Estimate))
		}
		b.WriteString("\n")
	}
}

func writeCosts(b *strings.Builder, c CostReport) {
	b.WriteString("## Inference cost\n\n")
	fmt.Fprintf(b, "- Spent %s of the %s budget: %s on results, %s on excluded attempts", usd(c.TotalSpendUSD), usd(c.BudgetUSD),
		usd(c.ResultSpendUSD), usd(c.ExcludedSpendUSD))
	if c.ExcludedUnknownCostTurns > 0 {
		fmt.Fprintf(b, " (at least: %d excluded turns have no known cost)", c.ExcludedUnknownCostTurns)
	}
	b.WriteString(".\n\n")
	header(b, "Variant", "Arm", "Provider/model", "Runs", "Turns", "Errored", "Skipped", "Unknown-cost turns",
		"Known cost", "Cost per run", "95% CI", "Input/output tokens", "Mean latency (ms)")
	for _, a := range c.Arms {
		perRun := meanWith(a.CostPerRun, usd)
		if a.UnknownCostTurns > 0 && a.CostPerRun.N > 0 {
			perRun = "≥ " + perRun
		}
		row(b, mdCell(a.Variant), mdCell(a.Arm), mdCell(a.Provider+"/"+a.Model), fmt.Sprint(a.Runs), fmt.Sprint(a.Turns),
			fmt.Sprint(a.Errored), fmt.Sprint(a.Skipped), fmt.Sprint(a.UnknownCostTurns), usd(a.KnownCostUSD), perRun,
			intervalWith(a.CostPerRun, usd), fmt.Sprintf("%d/%d", a.PromptTokens+a.CacheCreationTokens+a.CacheReadTokens, a.CompletionTokens),
			fmt.Sprintf("%.0f", a.MeanLatencyMs))
	}
	b.WriteString("\n")
}

func writeTools(b *strings.Builder, ts []ArmTools) {
	b.WriteString("## Tool usage\n\n")
	header(b, "Variant", "Arm", "Runs", "Calls", "Calls per run", "Accepted", "Research calls")
	for _, t := range ts {
		row(b, mdCell(t.Variant), mdCell(t.Arm), fmt.Sprint(t.Runs), fmt.Sprint(t.Calls), mean(t.CallsPerRun),
			fmt.Sprint(t.Accepted), fmt.Sprint(t.ResearchCalls))
	}
	b.WriteString("\n")
	var detail strings.Builder
	for _, t := range ts {
		for _, tc := range t.Tools {
			research := "no"
			if tc.Research {
				research = "yes"
			}
			row(&detail, mdCell(t.Variant), mdCell(t.Arm), mdCell(tc.Tool), research, fmt.Sprint(tc.Calls), outcomeList(tc.Outcomes))
		}
	}
	if detail.Len() == 0 {
		return
	}
	header(b, "Variant", "Arm", "Tool", "Research", "Calls", "Outcomes")
	b.WriteString(detail.String() + "\n")
}

// outcomeList prints a tool's outcome counts sorted by outcome.
func outcomeList(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", mdCell(k), m[k])
	}
	return strings.Join(parts, ", ")
}

func writeList(b *strings.Builder, title string, items []string, numbered bool) {
	fmt.Fprintf(b, "## %s\n\n", title)
	for i, it := range items {
		if numbered {
			fmt.Fprintf(b, "%d. %s\n", i+1, it)
		} else {
			b.WriteString("- " + it + "\n")
		}
	}
	b.WriteString("\n")
}
