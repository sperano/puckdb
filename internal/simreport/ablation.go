package simreport

import (
	"fmt"

	"github.com/sperano/puckdb/internal/worker/simulation"
)

// cell identifies the runs a variant ablation pairs: same season, seed
// and draft rotation, so same seed and draft order.
type cell struct {
	season   int32
	seed     int64
	rotation int
}

func cellOf(r Run) cell { return cell{season: r.Season, seed: r.Seed, rotation: r.Rotation} }

// variantChanges names the pool settings v changes from ref.
func variantChanges(ref, v simulation.ExperimentVariant) []string {
	changes := []string{}
	if ref.LineupMode != v.LineupMode {
		changes = append(changes, fmt.Sprintf("lineupMode: %s → %s", ref.LineupMode, v.LineupMode))
	}
	if ref.TurnCadence != v.TurnCadence {
		changes = append(changes, fmt.Sprintf("turnCadence: %s → %s", ref.TurnCadence, v.TurnCadence))
	}
	if ref.ResearchTools != v.ResearchTools {
		changes = append(changes, fmt.Sprintf("researchTools: %t → %t", ref.ResearchTools, v.ResearchTools))
	}
	return changes
}

// ablations compares each variant after the first with the first, per
// arm, over the cells where both variants have a result.
func ablations(results []result, variants []simulation.ExperimentVariant, arms []string) []Ablation {
	out := []Ablation{}
	if len(variants) < 2 {
		return out
	}
	ref := variants[0]
	byCell := map[string]map[cell]result{}
	for _, r := range results {
		if byCell[r.run.Variant] == nil {
			byCell[r.run.Variant] = map[cell]result{}
		}
		byCell[r.run.Variant][cellOf(r.run)] = r
	}
	for _, v := range variants[1:] {
		a := Ablation{
			Variant: v.Name, Against: ref.Name,
			Changes:      variantChanges(ref, v),
			ToolAblation: ref.ResearchTools != v.ResearchTools,
			Arms:         make([]Contrast, 0, len(arms)),
		}
		for _, arm := range arms {
			var diffs []float64
			// Results are in run index order, so the pairs are too.
			for _, r := range results {
				if r.run.Variant != v.Name {
					continue
				}
				if base, ok := byCell[ref.Name][cellOf(r.run)]; ok {
					diffs = append(diffs, r.points[arm]-base.points[arm])
				}
			}
			a.Arms = append(a.Arms, Contrast{Variant: v.Name, Arm: arm, Against: ref.Name, Estimate: estimate(diffs)})
		}
		out = append(out, a)
	}
	return out
}
