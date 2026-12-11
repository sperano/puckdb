package matchupodds

import (
	"math"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
)

// Component indexes the counting totals a team accumulates: every
// category's counting statistic, and the components of the ratio
// categories and of the goalie minimum.
type Component int

// Components. Goalie time on ice and appearances are kept apart from the
// skaters' statistics.
const (
	Goals Component = iota
	Assists
	Points
	PlusMinus
	PenaltyMinutes
	PowerPlayPoints
	ShotsOnGoal
	FaceoffsWon
	FaceoffsLost
	Hits
	BlockedShots
	Wins
	Shutouts
	GoalsAgainst
	ShotsAgainst
	Saves
	GoalieTOISeconds
	GoalieAppearances
	componentCount
)

// secondsPerGame is the 60 minutes goals-against average is counted per.
const secondsPerGame = 3600

// skaterComponents and goalieComponents map each kind's forecast statistics
// to team components.
var (
	skaterComponents = map[projection.Stat]Component{
		projection.StatGoals: Goals, projection.StatAssists: Assists, projection.StatPoints: Points,
		projection.StatPlusMinus: PlusMinus, projection.StatPenaltyMinutes: PenaltyMinutes,
		projection.StatPowerPlayPoints: PowerPlayPoints, projection.StatShotsOnGoal: ShotsOnGoal,
		projection.StatFaceoffsWon: FaceoffsWon, projection.StatFaceoffsLost: FaceoffsLost,
		projection.StatHits: Hits, projection.StatBlockedShots: BlockedShots,
	}
	goalieComponents = map[projection.Stat]Component{
		projection.StatWins: Wins, projection.StatShutouts: Shutouts, projection.StatGoalsAgainst: GoalsAgainst,
		projection.StatShotsAgainst: ShotsAgainst, projection.StatSaves: Saves,
		projection.StatTOISeconds: GoalieTOISeconds, projection.StatGamesPlayed: GoalieAppearances,
	}
)

func componentOf(kind projection.PlayerKind, stat projection.Stat) (Component, bool) {
	if kind == projection.PlayerKindGoalie {
		c, ok := goalieComponents[stat]
		return c, ok
	}
	c, ok := skaterComponents[stat]
	return c, ok
}

// Totals are a team's counting totals by component.
type Totals [componentCount]int64

// Add accumulates other into t.
func (t *Totals) Add(other Totals) {
	for i := range t {
		t[i] += other[i]
	}
}

// TotalsOf converts one player's forecast line into team components: a
// skater's line counts only skater statistics, a goalie's only goalie ones
// (his games played are appearances, his time on ice the GAA denominator).
func TotalsOf(kind projection.PlayerKind, line forecast.Line) Totals {
	var t Totals
	components := skaterComponents
	if kind == projection.PlayerKindGoalie {
		components = goalieComponents
	}
	for stat, c := range components {
		if v, ok := line.Value(stat); ok {
			t[c] = int64(v)
		}
	}
	return t
}

// Value is a category's value for one team, and false for a ratio without
// a denominator (no shots against, no goalie time on ice).
func (c Category) Value(t Totals) (float64, bool) {
	switch c.Ratio {
	case RatioSavePercentage:
		if t[ShotsAgainst] == 0 {
			return 0, false
		}
		return float64(t[Saves]) / float64(t[ShotsAgainst]), true
	case RatioGoalsAgainstAverage:
		if t[GoalieTOISeconds] == 0 {
			return 0, false
		}
		return float64(t[GoalsAgainst]) * secondsPerGame / float64(t[GoalieTOISeconds]), true
	}
	component, _ := componentOf(c.Kind, c.Stat)
	return float64(t[component]), true
}

// displayed rounds a value to the category's compared precision.
func (c Category) displayed(v float64) float64 {
	scale := math.Pow(10, float64(c.Decimals))
	return math.Round(v*scale) / scale
}
