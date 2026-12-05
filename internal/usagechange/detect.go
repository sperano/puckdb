package usagechange

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/usagefeature"
)

// Detect compares each player's recent usage with his baseline in one
// season's per-game series (usagefeature.ExtractSeries). Every metric of
// every goalie, and of every skater with a game played, gets a Comparison,
// whatever its Status.
func Detect(series usagefeature.Series, cfg Config) (Report, error) {
	if err := cfg.Validate(); err != nil {
		return Report{}, fmt.Errorf("usage change config: %w", err)
	}
	sched := newClubSchedule(series.Games)
	r := Report{
		Season: series.Season, Cutoff: series.Cutoff, CalculationVersion: series.CalculationVersion,
		DetectionVersion: DetectionVersion, Config: cfg,
	}
	for _, s := range series.Skaters {
		r.Comparisons = append(r.Comparisons, skaterComparisons(s, sched, cfg)...)
	}
	for _, g := range series.Goalies {
		r.Comparisons = append(r.Comparisons, goalieComparisons(g, cfg)...)
	}
	slices.SortStableFunc(r.Comparisons, func(a, b Comparison) int {
		return cmp.Or(cmp.Compare(a.PlayerID, b.PlayerID), cmp.Compare(a.Role, b.Role))
	})
	return r, nil
}

func skaterComparisons(s usagefeature.SkaterSeries, sched clubSchedule, cfg Config) []Comparison {
	if len(s.Games) == 0 {
		return nil
	}
	sp := skaterSplit(s.Games, sched, cfg)
	out := make([]Comparison, 0, len(skaterMetrics))
	for _, def := range skaterMetrics {
		samples := make([]sample, len(s.Games))
		for i, g := range s.Games {
			samples[i] = sample{gameID: g.GameID, teamID: g.TeamID, date: g.Date, obs: def.skater(g)}
		}
		c := compare(def, samples[sp.lo:sp.mid], samples[sp.mid:], cfg)
		c.PlayerID, c.Role, c.TeamID, c.Break = s.PlayerID, RoleSkater, s.Games[len(s.Games)-1].TeamID, sp.brk
		out = append(out, c)
	}
	return out
}

func goalieComparisons(g usagefeature.GoalieSeries, cfg Config) []Comparison {
	days := goalieKeptGames(g.Games, cfg)
	sp := goalieSplit(g, days, cfg)
	out := make([]Comparison, 0, len(goalieMetrics))
	for _, def := range goalieMetrics {
		var base, recent []sample
		for k := sp.lo; k < len(days.kept); k++ {
			game := g.Games[days.kept[k]]
			obs, counts := def.goalie(game)
			if !counts {
				continue
			}
			s := sample{gameID: game.GameID, teamID: g.TeamID, date: game.Date, obs: obs}
			if k < sp.mid {
				base = append(base, s)
			} else {
				recent = append(recent, s)
			}
		}
		c := compare(def, base, recent, cfg)
		c.PlayerID, c.Role, c.TeamID, c.Break = g.PlayerID, RoleGoalie, g.TeamID, sp.brk
		out = append(out, c)
	}
	return out
}

// compare applies the sample, coverage and change rules to one metric.
func compare(def metricDef, base, recent []sample, cfg Config) Comparison {
	c := Comparison{
		Metric: def.name, Category: def.category, Direction: DirectionNone,
		Baseline: window(base), Recent: window(recent),
	}
	baseCovered, recentCovered := coveredSamples(base), coveredSamples(recent)
	c.Status = sampleStatus(c.Baseline, c.Recent, cfg)
	if c.Status != "" {
		return c
	}
	estimator := ratioEstimate
	if def.binary {
		estimator = binaryEstimate
	}
	b, r := estimator(baseCovered), estimator(recentCovered)
	c.Baseline.Value, c.Recent.Value = b.ratio*def.scale, r.ratio*def.scale
	c.Delta, c.StdErr, c.Z = difference(def, b, r)
	c.CILow, c.CIHigh = c.Delta-ConfidenceZ*c.StdErr, c.Delta+ConfidenceZ*c.StdErr
	c.Direction = direction(c.Delta)
	c.SupportingGames, c.GamesWithValue = support(def, recentCovered, c.Baseline.Value, c.Direction)
	c.Status = StatusStable
	if isChange(def, c, cfg) {
		c.Status = StatusChange
		c.Evidence = evidence(def, recentCovered, c.Baseline.Value, c.Direction)
	}
	return c
}

// window sums a window's covered games.
func window(samples []sample) Window {
	w := Window{Games: len(samples)}
	if len(samples) > 0 {
		w.FirstGameDate, w.LastGameDate = samples[0].date, samples[len(samples)-1].date
	}
	covered := coveredSamples(samples)
	w.CoveredGames = len(covered)
	w.Numerator, w.Denominator = sums(covered)
	return w
}

// sampleStatus returns the status of a comparison that cannot be read, or
// "" when both windows are readable: too few games, then too little
// coverage, then too few covered games, then a zero denominator.
func sampleStatus(base, recent Window, cfg Config) Status {
	switch {
	case base.Games < cfg.MinBaselineGames || recent.Games < cfg.MinRecentGames:
		return StatusInsufficientSample
	case !enoughCoverage(base) || !enoughCoverage(recent):
		return StatusMissing
	case base.CoveredGames < cfg.MinBaselineGames || recent.CoveredGames < cfg.MinRecentGames:
		return StatusInsufficientSample
	case base.Denominator == 0 || recent.Denominator == 0:
		return StatusNotApplicable
	}
	return ""
}

func enoughCoverage(w Window) bool {
	return float64(w.CoveredGames) >= usagefeature.MinCoverageShare*float64(w.Games)
}

func direction(delta float64) Direction {
	switch {
	case delta > 0:
		return DirectionUp
	case delta < 0:
		return DirectionDown
	}
	return DirectionNone
}

// gameValue is one game's value in metric units; false without a
// denominator.
func gameValue(def metricDef, s sample) (float64, bool) {
	if s.obs.Denominator == 0 {
		return 0, false
	}
	return s.obs.Numerator / s.obs.Denominator * def.scale, true
}

func supports(value, baseline float64, d Direction) bool {
	return (d == DirectionUp && value > baseline) || (d == DirectionDown && value < baseline)
}

// support counts the recent games with a value, and those beyond the
// baseline value in direction d.
func support(def metricDef, recent []sample, baseline float64, d Direction) (supporting, withValue int) {
	for _, s := range recent {
		if v, ok := gameValue(def, s); ok {
			withValue++
			if supports(v, baseline, d) {
				supporting++
			}
		}
	}
	return supporting, withValue
}

// isChange: a large enough effect, beyond the uncertainty, sustained over
// the recent games.
func isChange(def metricDef, c Comparison, cfg Config) bool {
	return math.Abs(c.Delta) >= def.minEffect &&
		math.Abs(c.Z) >= cfg.MinZ &&
		c.GamesWithValue > 0 &&
		float64(c.SupportingGames) >= cfg.SustainedShare*float64(c.GamesWithValue)
}

func evidence(def metricDef, recent []sample, baseline float64, d Direction) []EvidenceGame {
	out := make([]EvidenceGame, len(recent))
	for i, s := range recent {
		v, ok := gameValue(def, s)
		out[i] = EvidenceGame{
			GameID: s.gameID, Date: s.date, TeamID: s.teamID,
			Numerator: s.obs.Numerator, Denominator: s.obs.Denominator, Value: v,
			Supports: ok && supports(v, baseline, d),
		}
	}
	return out
}
