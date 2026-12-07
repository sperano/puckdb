package forecast

import (
	"slices"

	"github.com/sperano/puckdb/internal/projection"
)

// cohortMinGames is the projected games played a projection line needs to
// enter its cohort's median prior, so fringe players do not drag it down.
const cohortMinGames = 20

// neutralFaceoffWinRate is the faceoff win rate of a prior with no faceoffs.
const neutralFaceoffWinRate = 0.5

// cohort groups players for the median prior of a player without a
// projection.
type cohort string

// Cohorts: forwards, defensemen, goalies.
const (
	cohortForward cohort = "F"
	cohortDefense cohort = "D"
	cohortGoalie  cohort = "G"
)

func cohortOf(kind projection.PlayerKind, position string) cohort {
	switch {
	case kind == projection.PlayerKindGoalie || position == "G":
		return cohortGoalie
	case position == "D":
		return cohortDefense
	default:
		return cohortForward
	}
}

// skaterPrior is a skater's prior line: the share of club games he plays
// and, per game played, his ice time and rates (penalties are penalty
// minutes, faceoffs won plus lost), with shooting percentage, the share of
// his points scored on the power play and his faceoff win rate.
type skaterPrior struct {
	source      PriorSource
	available   float64
	toi         float64
	shots       float64
	assists     float64
	penalties   float64
	hits        float64
	blocks      float64
	faceoffs    float64
	plusMinus   float64
	shooting    float64
	powerPlay   float64
	faceoffWins float64
}

// goaliePrior is a goalie's prior: his share of club games started, shots
// against per regulation game of ice time and save percentage; wins and
// shutouts per start feed only the preseason baseline (the model draws
// decisions from its simulated games).
type goaliePrior struct {
	source       PriorSource
	startShare   float64
	shotsAgainst float64
	savePct      float64
	winRate      float64
	shutoutRate  float64
}

func ratio(numerator, denominator float64) float64 {
	if denominator <= 0 {
		return 0
	}
	return numerator / denominator
}

func clamp01(v float64) float64 {
	return min(max(v, 0), 1)
}

// skaterPriorFrom reads a projection line, false when it projects no games.
func skaterPriorFrom(p projection.PlayerProjection, seasonGames float64) (skaterPrior, bool) {
	mean := func(s projection.Stat) float64 { return p.Value(s).Mean }
	games := mean(projection.StatGamesPlayed)
	if games <= 0 {
		return skaterPrior{}, false
	}
	goals, assists := mean(projection.StatGoals), mean(projection.StatAssists)
	won, lost := mean(projection.StatFaceoffsWon), mean(projection.StatFaceoffsLost)
	faceoffWins := neutralFaceoffWinRate
	if won+lost > 0 {
		faceoffWins = won / (won + lost)
	}
	return skaterPrior{
		source:      PriorProjection,
		available:   clamp01(ratio(games, seasonGames)),
		toi:         mean(projection.StatTOISeconds) / games,
		shots:       mean(projection.StatShotsOnGoal) / games,
		assists:     assists / games,
		penalties:   mean(projection.StatPenaltyMinutes) / games,
		hits:        mean(projection.StatHits) / games,
		blocks:      mean(projection.StatBlockedShots) / games,
		faceoffs:    (won + lost) / games,
		plusMinus:   mean(projection.StatPlusMinus) / games,
		shooting:    clamp01(ratio(goals, mean(projection.StatShotsOnGoal))),
		powerPlay:   clamp01(ratio(mean(projection.StatPowerPlayPoints), goals+assists)),
		faceoffWins: faceoffWins,
	}, true
}

// goaliePriorFrom reads a projection line, false when it projects no time
// on ice.
func goaliePriorFrom(p projection.PlayerProjection, seasonGames float64) (goaliePrior, bool) {
	mean := func(s projection.Stat) float64 { return p.Value(s).Mean }
	toi := mean(projection.StatTOISeconds)
	if toi <= 0 {
		return goaliePrior{}, false
	}
	return goaliePrior{
		source:       PriorProjection,
		startShare:   clamp01(ratio(mean(projection.StatGamesStarted), seasonGames)),
		shotsAgainst: mean(projection.StatShotsAgainst) * RegulationSeconds / toi,
		savePct:      clamp01(ratio(mean(projection.StatSaves), mean(projection.StatShotsAgainst))),
		winRate:      clamp01(ratio(mean(projection.StatWins), mean(projection.StatGamesStarted))),
		shutoutRate:  clamp01(ratio(mean(projection.StatShutouts), mean(projection.StatGamesStarted))),
	}, true
}

// cohortPriors holds each cohort's median prior.
type cohortPriors struct {
	skaters map[cohort]skaterPrior
	goalie  goaliePrior
}

// buildCohortPriors takes, field by field, the median of the projection
// lines of each cohort projecting at least cohortMinGames games.
func buildCohortPriors(snapshot projection.Snapshot) cohortPriors {
	seasonGames := snapshot.Config.SeasonGames()
	skaters := map[cohort][]skaterPrior{}
	var goalies []goaliePrior
	for _, p := range snapshot.Players {
		if p.Value(projection.StatGamesPlayed).Mean < cohortMinGames {
			continue
		}
		if p.Kind == projection.PlayerKindGoalie {
			if prior, ok := goaliePriorFrom(p, seasonGames); ok {
				goalies = append(goalies, prior)
			}
			continue
		}
		if prior, ok := skaterPriorFrom(p, seasonGames); ok {
			group := cohortOf(p.Kind, p.Position)
			skaters[group] = append(skaters[group], prior)
		}
	}
	result := cohortPriors{skaters: map[cohort]skaterPrior{}, goalie: medianGoalie(goalies)}
	for _, group := range []cohort{cohortForward, cohortDefense} {
		result.skaters[group] = medianSkater(skaters[group])
	}
	return result
}

func median[T any](rows []T, field func(T) float64) float64 {
	if len(rows) == 0 {
		return 0
	}
	values := make([]float64, len(rows))
	for i, row := range rows {
		values[i] = field(row)
	}
	slices.Sort(values)
	mid := len(values) / 2
	if len(values)%2 == 1 {
		return values[mid]
	}
	return (values[mid-1] + values[mid]) / 2
}

func medianSkater(rows []skaterPrior) skaterPrior {
	m := func(f func(skaterPrior) float64) float64 { return median(rows, f) }
	prior := skaterPrior{
		source:      PriorCohort,
		available:   m(func(p skaterPrior) float64 { return p.available }),
		toi:         m(func(p skaterPrior) float64 { return p.toi }),
		shots:       m(func(p skaterPrior) float64 { return p.shots }),
		assists:     m(func(p skaterPrior) float64 { return p.assists }),
		penalties:   m(func(p skaterPrior) float64 { return p.penalties }),
		hits:        m(func(p skaterPrior) float64 { return p.hits }),
		blocks:      m(func(p skaterPrior) float64 { return p.blocks }),
		faceoffs:    m(func(p skaterPrior) float64 { return p.faceoffs }),
		plusMinus:   m(func(p skaterPrior) float64 { return p.plusMinus }),
		shooting:    m(func(p skaterPrior) float64 { return p.shooting }),
		powerPlay:   m(func(p skaterPrior) float64 { return p.powerPlay }),
		faceoffWins: m(func(p skaterPrior) float64 { return p.faceoffWins }),
	}
	if len(rows) == 0 {
		prior.faceoffWins = neutralFaceoffWinRate
	}
	return prior
}

func medianGoalie(rows []goaliePrior) goaliePrior {
	return goaliePrior{
		source:       PriorCohort,
		startShare:   median(rows, func(p goaliePrior) float64 { return p.startShare }),
		shotsAgainst: median(rows, func(p goaliePrior) float64 { return p.shotsAgainst }),
		savePct:      median(rows, func(p goaliePrior) float64 { return p.savePct }),
		winRate:      median(rows, func(p goaliePrior) float64 { return p.winRate }),
		shutoutRate:  median(rows, func(p goaliePrior) float64 { return p.shutoutRate }),
	}
}
