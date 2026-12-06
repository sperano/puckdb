package graph

import (
	"fmt"
	"strings"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/worker/simulation"
)

// experimentPoolPrefix prefixes the fields of a batch's pool section.
const experimentPoolPrefix = "pool."

// experimentPool checks the shared pool settings as createSimPool checks
// its own, under `pool.`. modesOK reports whether lineupMode and
// turnCadence parsed, so the variants can be resolved against them; their
// combination is checked per variant.
func (v *simPoolValidator) experimentPool(p *model.SimExperimentPoolInput) (pool simulation.ExperimentPool, modesOK bool) {
	if p == nil {
		v.failf("pool", "required")
		return simulation.ExperimentPool{}, false
	}
	v.prefix = experimentPoolPrefix
	defer func() { v.prefix = "" }()

	if err := simulation.ValidateCategories(p.Categories); err != nil {
		v.fail("categories", err)
	}
	rosters, rostersOK := v.rosterPositions(p.RosterPositions)
	v.int32Field("waiverDays", p.WaiverDays, 0)
	v.draftRounds(p.DraftRounds, rosters, rostersOK)
	stop, err := simulation.ParseStopAfter(derefString(p.StopAfter))
	if err != nil {
		v.fail("stopAfter", err)
	}
	v.int32Field("maxSeasonDays", derefInt(p.MaxSeasonDays), 0)
	lineupMode, lineupErr := simulation.ParseLineupMode(derefString(p.LineupMode))
	if lineupErr != nil {
		v.fail("lineupMode", lineupErr)
	}
	cadence, cadenceErr := simulation.ParseTurnCadence(derefString(p.TurnCadence))
	if cadenceErr != nil {
		v.fail("turnCadence", cadenceErr)
	}
	return simulation.ExperimentPool{
		Categories:      append([]string(nil), p.Categories...),
		RosterPositions: rosters,
		WaiverDays:      p.WaiverDays,
		DraftRounds:     p.DraftRounds,
		StopAfter:       stop,
		MaxSeasonDays:   derefInt(p.MaxSeasonDays),
		LineupMode:      lineupMode,
		TurnCadence:     cadence,
		ResearchTools:   derefBool(p.ResearchTools),
	}, lineupErr == nil && cadenceErr == nil
}

// experimentVariants resolves each variant against the pool: an omitted
// override keeps the pool's value. Without variants the batch has one,
// simulation.DefaultExperimentVariant, with the pool's settings. Each
// resolved variant's turn cadence must suit its lineup mode.
func (v *simPoolValidator) experimentVariants(variants []*model.SimExperimentVariantInput, pool simulation.ExperimentPool, poolOK bool) []simulation.ExperimentVariant {
	if len(variants) == 0 {
		def := simulation.ExperimentVariant{
			Name:          simulation.DefaultExperimentVariant,
			LineupMode:    pool.LineupMode,
			TurnCadence:   pool.TurnCadence,
			ResearchTools: pool.ResearchTools,
		}
		if poolOK {
			if err := simulation.ValidateTurnCadence(def.TurnCadence, def.LineupMode); err != nil {
				v.fail(experimentPoolPrefix+"turnCadence", err)
			}
		}
		return []simulation.ExperimentVariant{def}
	}
	if len(variants) > simulation.MaxExperimentVariants {
		v.failf("variants", "%d variants, more than %d", len(variants), simulation.MaxExperimentVariants)
	}
	out := make([]simulation.ExperimentVariant, 0, len(variants))
	seen := map[string]bool{}
	for i, in := range variants {
		field := fmt.Sprintf("variants[%d]", i)
		if in == nil {
			v.failf(field, "required")
			continue
		}
		name := strings.TrimSpace(in.Name)
		switch {
		case name == "":
			v.failf(field+".name", "required")
		case seen[name]:
			v.failf(field+".name", "variant %q listed twice", name)
		}
		seen[name] = true
		out = append(out, v.experimentVariant(field, name, in, pool, poolOK))
	}
	return out
}

// experimentVariant resolves one variant's overrides.
func (v *simPoolValidator) experimentVariant(field, name string, in *model.SimExperimentVariantInput, pool simulation.ExperimentPool, poolOK bool) simulation.ExperimentVariant {
	out := simulation.ExperimentVariant{
		Name: name, LineupMode: pool.LineupMode, TurnCadence: pool.TurnCadence, ResearchTools: pool.ResearchTools,
	}
	ok := poolOK
	if in.LineupMode != nil {
		mode, err := simulation.ParseLineupMode(*in.LineupMode)
		if err != nil {
			v.fail(field+".lineupMode", err)
			ok = false
		}
		out.LineupMode = mode
	}
	if in.TurnCadence != nil {
		cadence, err := simulation.ParseTurnCadence(*in.TurnCadence)
		if err != nil {
			v.fail(field+".turnCadence", err)
			ok = false
		}
		out.TurnCadence = cadence
	}
	if in.ResearchTools != nil {
		out.ResearchTools = *in.ResearchTools
	}
	if ok {
		if err := simulation.ValidateTurnCadence(out.TurnCadence, out.LineupMode); err != nil {
			v.fail(field+".turnCadence", err)
		}
	}
	return out
}
