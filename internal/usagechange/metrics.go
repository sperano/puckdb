package usagechange

import "github.com/sperano/puckdb/internal/usagefeature"

const (
	secondsPerMinute = 60
	secondsPerHour   = 3600
	perMinute        = 1.0 / secondsPerMinute
	perGame          = 1
	perShare         = 1
)

// Minimum effects: the smallest |Delta| (metric unit) a change needs, a
// difference a manager would act on. Reasons on the wiki page.
const (
	MinEffectTOIMinutes             = 2.0  // all-situations minutes per game
	MinEffectEvenTOIMinutes         = 1.5  // even-strength minutes per game
	MinEffectPowerPlayTOIMinutes    = 0.75 // power-play minutes per game
	MinEffectShortHandedTOIMinutes  = 0.5  // short-handed minutes per game
	MinEffectSpecialTeamsShare      = 0.15 // of the club's power-play / short-handed time
	MinEffectShotsPer60             = 2.0
	MinEffectShotAttemptsPer60      = 4.0
	MinEffectPowerPlayPointsPerGame = 0.3
	MinEffectStartShare             = 0.25
	MinEffectShotsAgainstPer60      = 5.0
)

// Resolutions floor a comparison's standard error (metric unit), so a
// window of identical games does not read as infinitely certain.
const (
	resolutionMinutes = 0.1
	resolutionShare   = 0.02
	resolutionPer60   = 0.5
	resolutionPerGame = 0.05
)

// metricDef describes one compared metric. Exactly one of skater and
// goalie is set.
type metricDef struct {
	name       MetricName
	category   Category
	scale      float64 // raw ratio -> metric unit
	minEffect  float64
	resolution float64
	binary     bool // a 0/1 observation per game (Agresti-Caffo error)
	skater     func(usagefeature.SkaterGameUsage) usagefeature.Observation
	goalie     func(usagefeature.GoalieClubGame) (usagefeature.Observation, bool)
}

// skaterMetrics are compared for every skater, in this order.
var skaterMetrics = []metricDef{
	{name: MetricTOIPerGame, category: CategoryUsage, scale: perMinute, minEffect: MinEffectTOIMinutes,
		resolution: resolutionMinutes, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.TOI }},
	{name: MetricEvenTOIPerGame, category: CategoryUsage, scale: perMinute, minEffect: MinEffectEvenTOIMinutes,
		resolution: resolutionMinutes, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.Even }},
	{name: MetricPowerPlayTOIPerGame, category: CategoryUsage, scale: perMinute, minEffect: MinEffectPowerPlayTOIMinutes,
		resolution: resolutionMinutes, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.PowerPlay }},
	{name: MetricShortHandedTOIPerGame, category: CategoryUsage, scale: perMinute, minEffect: MinEffectShortHandedTOIMinutes,
		resolution: resolutionMinutes, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.ShortHanded }},
	{name: MetricPowerPlayShare, category: CategoryUsage, scale: perShare, minEffect: MinEffectSpecialTeamsShare,
		resolution: resolutionShare, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.PowerPlayShare }},
	{name: MetricShortHandedShare, category: CategoryUsage, scale: perShare, minEffect: MinEffectSpecialTeamsShare,
		resolution: resolutionShare, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.ShortHandedShare }},
	{name: MetricShotsPer60, category: CategoryProduction, scale: secondsPerHour, minEffect: MinEffectShotsPer60,
		resolution: resolutionPer60, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.Shots }},
	{name: MetricShotAttemptsPer60, category: CategoryProduction, scale: secondsPerHour, minEffect: MinEffectShotAttemptsPer60,
		resolution: resolutionPer60, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.ShotAttempts }},
	{name: MetricPowerPlayPointsPerGame, category: CategoryProduction, scale: perGame, minEffect: MinEffectPowerPlayPointsPerGame,
		resolution: resolutionPerGame, skater: func(g usagefeature.SkaterGameUsage) usagefeature.Observation { return g.PowerPlayPoints }},
}

// goalieMetrics are compared for every goalie, in this order. The second
// result says whether the club game counts in the window at all: every
// club game for the start share, only his appearances for shots against.
var goalieMetrics = []metricDef{
	{name: MetricStartShare, category: CategoryUsage, scale: perShare, minEffect: MinEffectStartShare,
		resolution: resolutionShare, binary: true,
		goalie: func(g usagefeature.GoalieClubGame) (usagefeature.Observation, bool) { return g.Start, true }},
	{name: MetricShotsAgainstPer60, category: CategoryProduction, scale: secondsPerHour, minEffect: MinEffectShotsAgainstPer60,
		resolution: resolutionPer60,
		goalie: func(g usagefeature.GoalieClubGame) (usagefeature.Observation, bool) {
			return g.ShotsAgainst, g.Appeared
		}},
}
