package forecast

import (
	"math"

	"github.com/sperano/puckdb/internal/projection"
)

// gammaParam is a gamma posterior of a per-unit rate: the prior rate over
// its weight in units plus the observed count over the observed units.
type gammaParam struct {
	shape float64
	rate  float64
}

func gammaPosterior(priorRate, priorUnits, observed, units float64) gammaParam {
	return gammaParam{shape: priorRate*priorUnits + observed, rate: priorUnits + units}
}

func (g gammaParam) draw(s sampler) float64 {
	if g.shape <= 0 || g.rate <= 0 {
		return 0
	}
	return s.gammaRate(g.shape, g.rate)
}

// betaParam is a beta posterior of a proportion: the prior proportion over
// its weight in trials plus the observed successes and failures.
type betaParam struct {
	a float64
	b float64
}

func betaPosterior(prior, weight, successes, failures float64) betaParam {
	return betaParam{a: prior*weight + successes, b: (1-prior)*weight + failures}
}

func (p betaParam) draw(s sampler) float64 { return s.beta(p.a, p.b) }

// skaterTotals sums a skater's in-season games.
type skaterTotals struct {
	games, toi, goals, assists, plusMinus, penalties, powerPlay float64
	shots, hits, blocks, faceoffsWon, faceoffsLost              float64
}

func (t *skaterTotals) add(g SkaterGame) {
	t.games++
	t.toi += float64(g.TOISeconds)
	t.goals += float64(g.Goals)
	t.assists += float64(g.Assists)
	t.plusMinus += float64(g.PlusMinus)
	t.penalties += float64(g.PenaltyMinutes)
	t.powerPlay += float64(g.PowerPlayPoints)
	t.shots += float64(g.ShotsOnGoal)
	t.hits += float64(g.Hits)
	t.blocks += float64(g.BlockedShots)
	t.faceoffsWon += float64(g.FaceoffsWon)
	t.faceoffsLost += float64(g.FaceoffsLost)
}

// skaterPosterior is a skater's posterior: gamma rates per game played
// (penalties in penalty minutes, faceoffs won plus lost), beta proportions
// (shooting percentage over shots, power-play share over points, faceoff
// win rate over faceoffs, availability over his club's recent games), and
// the posterior means of ice time and plus-minus per game.
type skaterPosterior struct {
	shots, assists, penalties, hits, blocks, faceoffs gammaParam
	shooting, powerPlay, faceoffWins, available       betaParam
	toi, plusMinus                                    float64
}

func newSkaterPosterior(cfg Config, prior skaterPrior, t skaterTotals, avail availability) skaterPosterior {
	k := cfg.RatePriorGames
	if prior.source == PriorCohort {
		k = cfg.CohortPriorGames
	}
	points := t.goals + t.assists
	return skaterPosterior{
		shots:     gammaPosterior(prior.shots, k, t.shots, t.games),
		assists:   gammaPosterior(prior.assists, k, t.assists, t.games),
		penalties: gammaPosterior(prior.penalties, k, t.penalties, t.games),
		hits:      gammaPosterior(prior.hits, k, t.hits, t.games),
		blocks:    gammaPosterior(prior.blocks, k, t.blocks, t.games),
		faceoffs:  gammaPosterior(prior.faceoffs, k, t.faceoffsWon+t.faceoffsLost, t.games),
		shooting: betaPosterior(prior.shooting, cfg.ShootingPriorShots,
			t.goals, math.Max(t.shots-t.goals, 0)),
		powerPlay: betaPosterior(prior.powerPlay, cfg.PowerPlayPriorPoints,
			math.Min(t.powerPlay, points), math.Max(points-t.powerPlay, 0)),
		faceoffWins: betaPosterior(prior.faceoffWins, cfg.FaceoffPriorDraws, t.faceoffsWon, t.faceoffsLost),
		available: betaPosterior(prior.available, cfg.AvailabilityPriorGames,
			avail.played, avail.missed),
		toi:       (prior.toi*k + t.toi) / (k + t.games),
		plusMinus: (prior.plusMinus*k + t.plusMinus) / (k + t.games),
	}
}

// goalieTotals sums a goalie's in-season games.
type goalieTotals struct {
	appearances, starts, toi, shotsAgainst, saves, goalsAgainst float64
	wins, shutouts                                              float64
}

// shutoutMinTOI is the ice time a start without a goal against needs to
// count as a shutout (projection.DefaultGoalieShutoutMinTOI).
const shutoutMinTOI = projection.DefaultGoalieShutoutMinTOI

func (t *goalieTotals) add(g GoalieGame) {
	if g.TOISeconds > 0 {
		t.appearances++
	}
	if g.Started {
		t.starts++
		if g.GoalsAgainst == 0 && g.TOISeconds >= shutoutMinTOI {
			t.shutouts++
		}
	}
	if g.Won {
		t.wins++
	}
	t.toi += float64(g.TOISeconds)
	t.shotsAgainst += float64(g.ShotsAgainst)
	t.saves += float64(g.Saves)
	t.goalsAgainst += float64(g.GoalsAgainst)
}

// goaliePosterior is a goalie's posterior: shots against per regulation
// game of ice time (gamma), save percentage over shots (beta, from saves
// and goals against, never from a ratio) and his share of the club's recent
// starts (beta).
type goaliePosterior struct {
	shotsAgainst gammaParam
	savePct      betaParam
	startShare   betaParam
}

func newGoaliePosterior(cfg Config, prior goaliePrior, t goalieTotals, starts availability) goaliePosterior {
	k := cfg.RatePriorGames
	if prior.source == PriorCohort {
		k = cfg.CohortPriorGames
	}
	return goaliePosterior{
		shotsAgainst: gammaPosterior(prior.shotsAgainst, k, t.shotsAgainst, t.toi/RegulationSeconds),
		savePct:      betaPosterior(prior.savePct, cfg.SavePriorShots, t.saves, t.goalsAgainst),
		startShare: betaPosterior(prior.startShare, cfg.AvailabilityPriorGames,
			starts.played, starts.missed),
	}
}
