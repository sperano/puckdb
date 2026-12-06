package simreport

import (
	"fmt"
	"sort"
	"time"
)

// reasonNoStandings excludes a complete run whose pool recorded no
// standings (it stopped before the season: stopAfter team_name or draft).
const reasonNoStandings = "no final standings"

// result is one complete run with its pool's final roto points per arm.
type result struct {
	run     Run
	attempt Attempt
	// points maps each arm name to its final roto points.
	points map[string]float64
	// arms maps the pool's agent IDs to their arm names.
	arms map[int32]string
	// firstDay is the pool's first simulated day (draft or standings).
	firstDay time.Time
}

// poolData indexes the per-pool rows of an Input.
type poolData struct {
	agents    map[int32][]Agent
	standings map[int32][]Standing
	turnDays  map[int32]time.Time
}

func indexPools(in Input) poolData {
	d := poolData{
		agents:    map[int32][]Agent{},
		standings: map[int32][]Standing{},
		turnDays:  map[int32]time.Time{},
	}
	for _, a := range in.Agents {
		d.agents[a.PoolID] = append(d.agents[a.PoolID], a)
	}
	for _, s := range in.Standings {
		d.standings[s.PoolID] = append(d.standings[s.PoolID], s)
	}
	for _, t := range in.Turns {
		if t.FirstDay.IsZero() {
			continue
		}
		if cur, ok := d.turnDays[t.PoolID]; !ok || t.FirstDay.Before(cur) {
			d.turnDays[t.PoolID] = t.FirstDay
		}
	}
	return d
}

// resultAttempt is the attempt a complete run's result comes from: its
// last complete attempt (a complete run is never retried).
func resultAttempt(r Run) (Attempt, bool) {
	if r.Status != statusComplete {
		return Attempt{}, false
	}
	for i := len(r.Attempts) - 1; i >= 0; i-- {
		if r.Attempts[i].Status == statusComplete {
			return r.Attempts[i], true
		}
	}
	return Attempt{}, false
}

// collectResults splits the runs into results and the excluded runs.
func collectResults(in Input, d poolData) ([]result, RunAccounting, error) {
	acc := RunAccounting{Planned: len(in.Runs), ByStatus: map[string]int{}, Excluded: []ExcludedRun{}}
	var results []result
	for _, r := range in.Runs {
		if err := checkRunInSpec(in, r); err != nil {
			return nil, acc, err
		}
		acc.ByStatus[r.Status]++
		attempt, ok := resultAttempt(r)
		reason := r.Status
		if ok && len(d.standings[attempt.PoolID]) == 0 {
			ok, reason = false, reasonNoStandings
		}
		if !ok {
			acc.Excluded = append(acc.Excluded, excludedRun(r, reason))
			continue
		}
		res, err := buildResult(r, attempt, d)
		if err != nil {
			return nil, acc, err
		}
		results = append(results, res)
	}
	acc.Results = len(results)
	return results, acc, nil
}

// checkRunInSpec refuses a run whose variant or arms the spec does not
// list: every statistic is keyed by the spec's names.
func checkRunInSpec(in Input, r Run) error {
	if _, err := in.Spec.Variant(r.Variant); err != nil {
		return fmt.Errorf("simreport: run %d: variant %q not in the spec", r.Index, r.Variant)
	}
	for _, arm := range r.ArmOrder {
		if _, err := in.Spec.Arm(arm); err != nil {
			return fmt.Errorf("simreport: run %d: arm %q not in the spec", r.Index, arm)
		}
	}
	return nil
}

func excludedRun(r Run, reason string) ExcludedRun {
	return ExcludedRun{
		Index: r.Index, Season: r.Season, Seed: r.Seed, Rotation: r.Rotation,
		Variant: r.Variant, Status: r.Status, Attempts: len(r.Attempts),
		Reason: reason, LastError: r.LastError,
	}
}

// buildResult maps the pool's agents to arms by draft position and reads
// each arm's final points; a pool whose agents or standings do not cover
// the run's arms exactly is inconsistent data, an error.
func buildResult(r Run, a Attempt, d poolData) (result, error) {
	res := result{run: r, attempt: a, points: map[string]float64{}, arms: map[int32]string{}}
	for _, ag := range d.agents[a.PoolID] {
		if ag.DraftPosition < 1 || ag.DraftPosition > len(r.ArmOrder) {
			return res, fmt.Errorf("simreport: pool %d agent %d: draft position %d outside run %d's %d arms",
				a.PoolID, ag.AgentID, ag.DraftPosition, r.Index, len(r.ArmOrder))
		}
		res.arms[ag.AgentID] = r.ArmOrder[ag.DraftPosition-1]
	}
	for _, s := range d.standings[a.PoolID] {
		arm, ok := res.arms[s.AgentID]
		if !ok {
			return res, fmt.Errorf("simreport: pool %d: standings of agent %d, not an arm of run %d", a.PoolID, s.AgentID, r.Index)
		}
		res.points[arm] = s.RotoPoints
		if res.firstDay.IsZero() || s.FirstDay.Before(res.firstDay) {
			res.firstDay = s.FirstDay
		}
	}
	if len(res.points) != len(r.ArmOrder) {
		return res, fmt.Errorf("simreport: pool %d: final standings cover %d of run %d's %d arms",
			a.PoolID, len(res.points), r.Index, len(r.ArmOrder))
	}
	if day, ok := d.turnDays[a.PoolID]; ok && day.Before(res.firstDay) {
		res.firstDay = day
	}
	return res, nil
}

// armValues lists r's points in arm order, for ranks and wins.
func (r result) armValues(arms []string) []float64 {
	values := make([]float64, len(arms))
	for i, arm := range arms {
		values[i] = r.points[arm]
	}
	return values
}

// outcomes summarizes every arm under every variant, in spec order.
func outcomes(results []result, variants, arms []string) []ArmOutcome {
	out := make([]ArmOutcome, 0, len(variants)*len(arms))
	for _, v := range variants {
		points := make([][]float64, len(arms))
		rankSums, wins := make([]float64, len(arms)), make([]float64, len(arms))
		for _, r := range results {
			if r.run.Variant != v {
				continue
			}
			values := r.armValues(arms)
			rk, ws := ranks(values), winShares(values)
			for i := range arms {
				points[i] = append(points[i], values[i])
				rankSums[i] += rk[i]
				wins[i] += ws[i]
			}
		}
		for i, arm := range arms {
			o := ArmOutcome{Variant: v, Arm: arm, Points: estimate(points[i]), Wins: wins[i]}
			if n := len(points[i]); n > 0 {
				o.MeanRank = rankSums[i] / float64(n)
			}
			out = append(out, o)
		}
	}
	return out
}

// armContrasts pairs every other arm with the reference arm inside each
// result pool of each variant.
func armContrasts(results []result, variants, arms []string) []Contrast {
	if len(arms) < 2 {
		return []Contrast{}
	}
	ref := arms[0]
	out := make([]Contrast, 0, len(variants)*(len(arms)-1))
	for _, v := range variants {
		for _, arm := range arms[1:] {
			var diffs []float64
			for _, r := range results {
				if r.run.Variant == v {
					diffs = append(diffs, r.points[arm]-r.points[ref])
				}
			}
			out = append(out, Contrast{Variant: v, Arm: arm, Against: ref, Estimate: estimate(diffs)})
		}
	}
	return out
}

// sortedKeys returns m's keys sorted.
func sortedKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
