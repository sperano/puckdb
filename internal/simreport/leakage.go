package simreport

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/worker/simulation"
)

// Arm kinds of the leakage report.
const (
	// KindPolicy: a baseline policy, which calls no model.
	KindPolicy = "deterministic_policy"
	// KindLLM: an arm whose turns call a language model.
	KindLLM = "llm"
)

// Reference sources: what the prospective cutoff is.
const (
	// ReferenceBatchCreated: the batch's creation time.
	ReferenceBatchCreated = "batch_created"
	// ReferenceRegistered: the registration time the caller gave, which
	// puckdb does not verify.
	ReferenceRegistered = "registered_claim"
)

// dateLayout prints the reference day.
const dateLayout = "2006-01-02"

// Leakage reports whether the results ran over seasons a model could
// have seen: a result is prospective only when its pool's first simulated
// day comes after the reference day.
type Leakage struct {
	Reference       time.Time `json:"reference"`
	ReferenceSource string    `json:"reference_source"`
	// Retrospective: some LLM arm has a retrospective result.
	Retrospective bool         `json:"retrospective"`
	Statement     string       `json:"statement"`
	Arms          []ArmLeakage `json:"arms"`
}

// ArmLeakage counts one arm's results by exposure.
type ArmLeakage struct {
	Arm                  string  `json:"arm"`
	Provider             string  `json:"provider"`
	Model                string  `json:"model"`
	Kind                 string  `json:"kind"`
	RetrospectiveRuns    int     `json:"retrospective_runs"`
	ProspectiveRuns      int     `json:"prospective_runs"`
	RetrospectiveSeasons []int32 `json:"retrospective_seasons"`
}

// prospective reports whether a pool starting on firstDay (a calendar
// date) started after the reference's UTC day.
func prospective(firstDay, reference time.Time) bool {
	ref := reference.UTC().Format(dateLayout)
	return firstDay.Format(dateLayout) > ref
}

// leakage classifies every arm's results against the reference.
func leakage(in Input, results []result) Leakage {
	l := Leakage{Reference: in.Batch.CreatedAt, ReferenceSource: ReferenceBatchCreated, Arms: []ArmLeakage{}}
	if in.RegisteredAt != nil {
		l.Reference, l.ReferenceSource = *in.RegisteredAt, ReferenceRegistered
	}
	var llmArms int
	for _, arm := range in.Spec.Arms {
		a := ArmLeakage{Arm: arm.Name, Provider: arm.Agent.Provider, Model: arm.Agent.Model, Kind: KindLLM}
		if strings.EqualFold(arm.Agent.Provider, simulation.ProviderBaseline) {
			a.Kind = KindPolicy
		} else {
			llmArms++
		}
		seasons := map[int32]struct{}{}
		for _, r := range results {
			if prospective(r.firstDay, l.Reference) {
				a.ProspectiveRuns++
				continue
			}
			a.RetrospectiveRuns++
			seasons[r.run.Season] = struct{}{}
		}
		a.RetrospectiveSeasons = sortedSeasons(seasons)
		if a.Kind == KindLLM && a.RetrospectiveRuns > 0 {
			l.Retrospective = true
		}
		l.Arms = append(l.Arms, a)
	}
	l.Statement = leakageStatement(l, llmArms, len(results))
	return l
}

func sortedSeasons(m map[int32]struct{}) []int32 {
	out := make([]int32, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// leakageStatement says, in words, what the results can and cannot
// support.
func leakageStatement(l Leakage, llmArms, results int) string {
	ref := l.Reference.UTC().Format(dateLayout)
	source := "the batch's creation"
	if l.ReferenceSource == ReferenceRegistered {
		source = "the registration time given to the report (not verified by puckdb)"
	}
	switch {
	case results == 0:
		return "No results: nothing to assess."
	case llmArms == 0:
		return "No arm calls a model: baseline policies read only their turn input, so no model memory is involved. " +
			"The policies' rules may still encode hindsight about the replayed seasons."
	case l.Retrospective:
		return fmt.Sprintf("Retrospective replay: results ran over seasons that began on or before %s (%s). "+
			"An LLM arm's model may have been trained on those seasons' outcomes (breakouts, injuries, final standings), "+
			"so its results can reflect remembered seasons rather than strategy. They are descriptive only and support "+
			"no causal claim of a gain; use the prospective protocol for that.", ref, source)
	default:
		return fmt.Sprintf("Prospective: every result ran over a season window that began after %s (%s). "+
			"No model released before that day can have seen those outcomes; check each LLM arm's model was fixed by then.", ref, source)
	}
}

// protocol lists the prospective evaluation protocol, with this batch's
// spec identity.
func protocol(in Input) []string {
	return []string{
		fmt.Sprintf("Freeze the spec before the evaluation window starts: record its hash (this batch: %s, spec v%d), "+
			"the puckdb build, every arm's provider and exact model version, the seeds and the reference arm and variant, "+
			"somewhere timestamped outside puckdb (the wiki history).", in.Batch.SpecHash, in.Batch.SpecVersion),
		"Pre-register the primary metric: the paired final roto points difference of each arm against the reference arm, " +
			"and of each variant against the reference variant, with the t-based 95% interval this report computes " +
			"(report version " + fmt.Sprint(ReportVersion) + "); everything else is secondary.",
		"Evaluate only season windows whose first simulated day comes after the freeze and after every LLM arm's model " +
			"release, so no model can have seen their outcomes.",
		"Once the window's data is imported, create the batch with exactly the frozen spec (same hash) and report it with " +
			"the freeze time as the registration time; every result must read prospective.",
		"Report every run: failed, cancelled, paused and budget-skipped runs and their spend stay listed; no run is rerun " +
			"or dropped after seeing its outcome beyond the spec's attempts per run.",
		"Read a gain as causal only when its interval excludes zero on prospective results; retrospective batches only " +
			"motivate hypotheses.",
	}
}

// assumptions lists what the statistics assume.
func assumptions() []string {
	return []string{
		"Results are the complete runs whose pool has final standings; every other run, and every attempt that is not a run's result, is listed apart with its spend.",
		"Final roto points are those of each pool's last standings day (the season window, capped by maxSeasonDays when set).",
		"Intervals are t-based 95% intervals that treat runs as independent. Runs of one season share its player outcomes and the arms of one pool compete in one zero-sum roto table, so the intervals are optimistic. Arm contrasts are paired within a pool; ablations within season, seed and draft rotation.",
		"LLM sampling is not seeded: rerunning the batch reproduces baseline arms exactly, not LLM arms.",
		"Costs are the turns' recorded costs. A turn's cost is unknown when it called a model that recorded none (Ollama's local compute, an unpriced model, a claude-code run reporting no cost); costs with unknown turns are lower bounds.",
		"Ranks: 1 = first, tied arms sharing the mean of their ranks; wins sum shares of first place (1/k for a k-way tie).",
	}
}
