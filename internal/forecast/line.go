package forecast

import "github.com/sperano/puckdb/internal/projection"

// lineStat indexes the counting statistics a Line holds.
type lineStat int

// Line statistic indexes: the skater statistics, then the goalie ones.
const (
	lineGamesPlayed lineStat = iota
	lineTOISeconds
	lineGoals
	lineAssists
	linePoints
	linePlusMinus
	linePenaltyMinutes
	linePowerPlayPoints
	lineShotsOnGoal
	lineHits
	lineBlockedShots
	lineFaceoffsWon
	lineFaceoffsLost
	lineGamesStarted
	lineWins
	lineShutouts
	lineShotsAgainst
	lineSaves
	lineGoalsAgainst
	lineStatCount
)

// lineStats maps each Line index to its projection statistic.
var lineStats = [lineStatCount]projection.Stat{
	lineGamesPlayed:     projection.StatGamesPlayed,
	lineTOISeconds:      projection.StatTOISeconds,
	lineGoals:           projection.StatGoals,
	lineAssists:         projection.StatAssists,
	linePoints:          projection.StatPoints,
	linePlusMinus:       projection.StatPlusMinus,
	linePenaltyMinutes:  projection.StatPenaltyMinutes,
	linePowerPlayPoints: projection.StatPowerPlayPoints,
	lineShotsOnGoal:     projection.StatShotsOnGoal,
	lineHits:            projection.StatHits,
	lineBlockedShots:    projection.StatBlockedShots,
	lineFaceoffsWon:     projection.StatFaceoffsWon,
	lineFaceoffsLost:    projection.StatFaceoffsLost,
	lineGamesStarted:    projection.StatGamesStarted,
	lineWins:            projection.StatWins,
	lineShutouts:        projection.StatShutouts,
	lineShotsAgainst:    projection.StatShotsAgainst,
	lineSaves:           projection.StatSaves,
	lineGoalsAgainst:    projection.StatGoalsAgainst,
}

// skaterLineStats and goalieLineStats are the statistics each kind's
// forecast reports.
var (
	skaterLineStats = []lineStat{
		lineGamesPlayed, lineTOISeconds, lineGoals, lineAssists, linePoints,
		linePlusMinus, linePenaltyMinutes, linePowerPlayPoints, lineShotsOnGoal,
		lineHits, lineBlockedShots, lineFaceoffsWon, lineFaceoffsLost,
	}
	goalieLineStats = []lineStat{
		lineGamesPlayed, lineGamesStarted, lineTOISeconds, lineWins, lineShutouts,
		lineShotsAgainst, lineSaves, lineGoalsAgainst,
	}
)

// Line is one player's counting totals in one draw (or one game of it).
type Line [lineStatCount]int32

// Value returns the line's total of stat, and false for a statistic a Line
// does not count (ratios: save percentage, goals-against average).
func (l Line) Value(stat projection.Stat) (int32, bool) {
	for i, s := range lineStats {
		if s == stat {
			return l[i], true
		}
	}
	return 0, false
}

// add accumulates other into l.
func (l *Line) add(other Line) {
	for i := range l {
		l[i] += other[i]
	}
}

// SavePercentage returns saves over shots against, and false without shots.
func (l Line) SavePercentage() (float64, bool) {
	if l[lineShotsAgainst] == 0 {
		return 0, false
	}
	return float64(l[lineSaves]) / float64(l[lineShotsAgainst]), true
}

// GoalsAgainstAverage returns goals against per regulation game of time on
// ice, and false without time on ice.
func (l Line) GoalsAgainstAverage() (float64, bool) {
	if l[lineTOISeconds] == 0 {
		return 0, false
	}
	return float64(l[lineGoalsAgainst]) * RegulationSeconds / float64(l[lineTOISeconds]), true
}

// Add accumulates other into l.
func (l *Line) Add(other Line) { l.add(other) }

// Set sets the line's total of stat, and returns false (leaving the line
// unchanged) for a statistic a Line does not count.
func (l *Line) Set(stat projection.Stat, value int32) bool {
	for i, s := range lineStats {
		if s == stat {
			l[i] = value
			return true
		}
	}
	return false
}
