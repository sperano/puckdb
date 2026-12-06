package planner

import (
	"fmt"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
)

const secondsPerHour = 3600

// statComponents lists the projected stats a scoring category is computed
// from: the stat itself for a counting category, numerator and denominator
// for the two ratio categories.
func statComponents(stat projection.Stat) []projection.Stat {
	switch stat {
	case projection.StatSavePercentage:
		return []projection.Stat{projection.StatSaves, projection.StatShotsAgainst}
	case projection.StatGoalsAgainstAvg:
		return []projection.Stat{projection.StatGoalsAgainst, projection.StatTOISeconds}
	default:
		return []projection.Stat{stat}
	}
}

// RatioReferences are the pool's save percentage and goals-against average
// a goalie's ratio contribution is measured against: a start is worth the
// saves he makes above the reference rate on his shots against, and the
// goals he allows below the reference average over his minutes.
type RatioReferences struct {
	SavePercentage      float64
	GoalsAgainstAverage float64
	// SavePercentageKnown is false when no projected goalie of the pool
	// faces a shot, GoalsAgainstAverageKnown when none plays a minute; the
	// ratio category without a reference then contributes nothing to a
	// value. Each is set on its own, so a league scoring only one ratio
	// (whose lines carry only that ratio's components) still values it.
	SavePercentageKnown      bool
	GoalsAgainstAverageKnown bool
}

// playerLine is one player's expected stats per game of his club.
type playerLine struct {
	kind    projection.PlayerKind
	perGame map[projection.Stat]float64
}

// scoringStat pairs a league category with its projected stat.
type scoringStat struct {
	draft.ScoringStat
	kind projection.PlayerKind
	stat projection.Stat
}

func scoringStats(c Constraints) []scoringStat {
	stats := make([]scoringStat, 0, len(c.Scoring.Stats))
	for _, stat := range c.Scoring.Stats {
		kind, projected, _ := projection.YahooCategoryStat(stat.StatID)
		stats = append(stats, scoringStat{ScoringStat: stat, kind: kind, stat: projected})
	}
	return stats
}

// validSeasonGames reports whether seasonGames can divide a season total:
// the club games the projections' totals spread over
// (projection.Config.SeasonGames of their snapshot).
func validSeasonGames(seasonGames float64) error {
	if seasonGames <= 0 || math.IsNaN(seasonGames) || math.IsInf(seasonGames, 0) {
		return fmt.Errorf("%w: season games %v is not a positive number", ErrInvalidPlanInput, seasonGames)
	}
	return nil
}

// lineFor reads a player's per-game line for the league's categories: his
// projected season total divided by seasonGames, the club games the
// projection spreads it over, so a skater's projected missed games and a
// goalie's start share both lower his per-game line. It fails when the projection lacks a stat a category of the player's kind
// needs or holds a non-finite value: such a player is unprojected, never a
// player projected at zero.
func lineFor(stats []scoringStat, p projection.PlayerProjection, seasonGames float64) (playerLine, error) {
	line := playerLine{kind: p.Kind, perGame: make(map[projection.Stat]float64)}
	for _, stat := range stats {
		if stat.kind != p.Kind {
			continue
		}
		for _, component := range statComponents(stat.stat) {
			estimate, ok := p.Values[component]
			if !ok || math.IsNaN(estimate.Mean) || math.IsInf(estimate.Mean, 0) {
				return playerLine{}, fmt.Errorf("no finite %s projection", component)
			}
			line.perGame[component] = estimate.Mean / seasonGames
		}
	}
	return line, nil
}

// referencesOf sums the goalie lines into the pool's reference ratios.
func referencesOf(lines []playerLine) RatioReferences {
	var saves, shots, goals, seconds float64
	for _, line := range lines {
		if line.kind != projection.PlayerKindGoalie {
			continue
		}
		saves += line.perGame[projection.StatSaves]
		shots += line.perGame[projection.StatShotsAgainst]
		goals += line.perGame[projection.StatGoalsAgainst]
		seconds += line.perGame[projection.StatTOISeconds]
	}
	var refs RatioReferences
	if shots > 0 {
		refs.SavePercentage, refs.SavePercentageKnown = saves/shots, true
	}
	if seconds > 0 {
		refs.GoalsAgainstAverage, refs.GoalsAgainstAverageKnown = goals*secondsPerHour/seconds, true
	}
	return refs
}

// contribution is a line's additive worth in one category, signed so that
// more is better: the stat itself (negated when lower is better), or for a
// ratio category the saves above, or the goals below, the reference rate.
func contribution(stat scoringStat, line playerLine, refs RatioReferences) float64 {
	if stat.kind != line.kind {
		return 0
	}
	var raw float64
	switch stat.stat {
	case projection.StatSavePercentage:
		if !refs.SavePercentageKnown {
			return 0
		}
		raw = line.perGame[projection.StatSaves] - refs.SavePercentage*line.perGame[projection.StatShotsAgainst]
	case projection.StatGoalsAgainstAvg:
		if !refs.GoalsAgainstAverageKnown {
			return 0
		}
		raw = line.perGame[projection.StatGoalsAgainst] - refs.GoalsAgainstAverage*line.perGame[projection.StatTOISeconds]/secondsPerHour
	default:
		raw = line.perGame[stat.stat]
	}
	if stat.Direction == draft.LowerIsBetter {
		return -raw
	}
	return raw
}

// PoolWeights returns, for each scoring category of the league, the inverse
// of the spread (population standard deviation) of the per-game
// contributions of the projected players of the category's kind, so one
// standard deviation of every category is worth the same. A category whose
// contributions do not vary (fewer than two such players, or identical
// lines) gets weight 0 and is named in the returned notes. Unusable
// projections are left out, as Optimize leaves them out. seasonGames is the
// club games the projections' season totals spread over, as in
// OptimizeInput.SeasonGames.
func PoolWeights(c Constraints, projections map[int]projection.PlayerProjection, seasonGames float64) (map[int]float64, []string, error) {
	if err := c.Err(); err != nil {
		return nil, nil, err
	}
	if err := validSeasonGames(seasonGames); err != nil {
		return nil, nil, err
	}
	stats := scoringStats(c)
	lines := usableLines(stats, projections, seasonGames)
	refs := referencesOf(lines)
	weights := make(map[int]float64, len(stats))
	var notes []string
	for _, stat := range stats {
		var values []float64
		for _, line := range lines {
			if line.kind == stat.kind {
				values = append(values, contribution(stat, line, refs))
			}
		}
		spread := standardDeviation(values)
		if spread <= 0 {
			weights[stat.StatID] = 0
			notes = append(notes, fmt.Sprintf("category %s (stat %d) does not vary over the pool: weight 0", stat.Abbr, stat.StatID))
			continue
		}
		weights[stat.StatID] = 1 / spread
	}
	return weights, notes, nil
}

func usableLines(stats []scoringStat, projections map[int]projection.PlayerProjection, seasonGames float64) []playerLine {
	ids := make([]int, 0, len(projections))
	for id := range projections {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	lines := make([]playerLine, 0, len(ids))
	for _, id := range ids {
		if line, err := lineFor(stats, projections[id], seasonGames); err == nil {
			lines = append(lines, line)
		}
	}
	return lines
}

func standardDeviation(values []float64) float64 {
	if len(values) < 2 {
		return 0
	}
	var sum, squares float64
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))
	for _, v := range values {
		squares += (v - mean) * (v - mean)
	}
	return math.Sqrt(squares / float64(len(values)))
}

// validateWeights requires a finite, non-negative weight for every scoring
// category: the planner never invents one.
func validateWeights(stats []scoringStat, weights map[int]float64) error {
	for _, stat := range stats {
		w, ok := weights[stat.StatID]
		if !ok {
			return fmt.Errorf("%w: no weight for category %s (stat %d)", ErrInvalidPlanInput, stat.Abbr, stat.StatID)
		}
		if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
			return fmt.Errorf("%w: weight %v of category %s is not a finite non-negative number", ErrInvalidPlanInput, w, stat.Abbr)
		}
	}
	return nil
}

// lineValue is the weighted sum of a line's contributions.
func lineValue(stats []scoringStat, weights map[int]float64, line playerLine, refs RatioReferences) float64 {
	var value float64
	for _, stat := range stats {
		value += weights[stat.StatID] * contribution(stat, line, refs)
	}
	return value
}
