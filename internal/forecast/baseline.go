package forecast

import (
	"github.com/sperano/puckdb/internal/projection"
)

// Baseline names: Pace is each player's season-to-date line per game
// played times his share of club games played; Preseason is the preseason
// projection's line, never updated. Both draw every statistic independently
// (Poisson counts, binomial starts and saves), with no parameter
// uncertainty and no shared game environment.
const (
	BaselinePace      = "pace"
	BaselinePreseason = "preseason"
)

// simpleRates is a baseline's fixed line: a skater's share of club games
// played and counts per game played, or a goalie's share of club starts,
// shots against per 60 minutes (each drawn start lasts regulation, as in
// the joint model, so it is also per start), save percentage and wins and
// shutouts per start.
type simpleRates struct {
	available                                  float64
	shots, goals, assists, powerPlay           float64
	penalties, hits, blocks, faceoffs, foWins  float64
	plusMinus                                  float64
	startShare, shotsAgainst, savePct, winRate float64
	shutoutRate                                float64
}

// paceRates is a player's season-to-date line; a goalie without a shot
// against takes his prior save percentage.
func paceRates(h *history, avail availability, prior goaliePrior) simpleRates {
	// avail is undecayed: every club game since counts the same.
	share := ratio(avail.played, avail.played+avail.missed)
	if h.kind == projection.PlayerKindGoalie {
		g := h.goalie
		sv := prior.savePct
		if g.shotsAgainst > 0 {
			sv = g.saves / g.shotsAgainst
		}
		return simpleRates{startShare: share, shotsAgainst: ratio(g.shotsAgainst*RegulationSeconds, g.toi),
			savePct: sv, winRate: ratio(g.wins, g.starts), shutoutRate: ratio(g.shutouts, g.starts)}
	}
	t := h.skater
	per := func(v float64) float64 { return ratio(v, t.games) }
	return simpleRates{
		available: share, shots: per(t.shots), goals: per(t.goals), assists: per(t.assists),
		powerPlay: per(t.powerPlay), penalties: per(t.penalties), hits: per(t.hits),
		blocks: per(t.blocks), faceoffs: per(t.faceoffsWon + t.faceoffsLost),
		foWins: ratio(t.faceoffsWon, t.faceoffsWon+t.faceoffsLost), plusMinus: per(t.plusMinus),
	}
}

// preseasonSkaterRates and preseasonGoalieRates are a prior's line.
func preseasonSkaterRates(p skaterPrior) simpleRates {
	return simpleRates{
		available: p.available, shots: p.shots, goals: p.shots * p.shooting, assists: p.assists,
		powerPlay: p.powerPlay * (p.shots*p.shooting + p.assists), penalties: p.penalties,
		hits: p.hits, blocks: p.blocks, faceoffs: p.faceoffs, foWins: p.faceoffWins, plusMinus: p.plusMinus,
	}
}

func preseasonGoalieRates(p goaliePrior) simpleRates {
	return simpleRates{startShare: p.startShare, shotsAgainst: p.shotsAgainst, savePct: p.savePct,
		winRate: p.winRate, shutoutRate: p.shutoutRate}
}

// simpleSkaterGames draws a skater's totals over games club games.
func simpleSkaterGames(cfg Config, s sampler, r simpleRates, games int) Line {
	var line Line
	played := s.binomial(games, r.available)
	if played == 0 {
		return line
	}
	n := float64(played)
	faceoffs := s.poisson(r.faceoffs * n)
	won := s.binomial(faceoffs, r.foWins)
	events := cfg.PlusMinusEventsPerGame * n
	plusMinus := r.plusMinus * n
	line[lineGamesPlayed] = int32(played)
	line[lineShotsOnGoal] = int32(s.poisson(r.shots * n))
	line[lineGoals] = int32(s.poisson(r.goals * n))
	line[lineAssists] = int32(s.poisson(r.assists * n))
	line[linePoints] = line[lineGoals] + line[lineAssists]
	line[linePowerPlayPoints] = int32(s.poisson(r.powerPlay * n))
	line[linePenaltyMinutes] = int32(penaltyMinutes * s.poisson(r.penalties*n/penaltyMinutes))
	line[lineHits] = int32(s.poisson(r.hits * n))
	line[lineBlockedShots] = int32(s.poisson(r.blocks * n))
	line[lineFaceoffsWon] = int32(won)
	line[lineFaceoffsLost] = int32(faceoffs - won)
	line[linePlusMinus] = int32(s.poisson(events+max(plusMinus, 0)) - s.poisson(events+max(-plusMinus, 0)))
	return line
}

// simpleGoalieGames draws a goalie's totals over games club games.
func simpleGoalieGames(s sampler, r simpleRates, games int) Line {
	var line Line
	starts := s.binomial(games, clamp01(r.startShare))
	if starts == 0 {
		return line
	}
	shots := s.poisson(r.shotsAgainst * float64(starts))
	saves := s.binomial(shots, r.savePct)
	line[lineGamesPlayed] = int32(starts)
	line[lineGamesStarted] = int32(starts)
	line[lineTOISeconds] = int32(starts * RegulationSeconds)
	line[lineShotsAgainst] = int32(shots)
	line[lineSaves] = int32(saves)
	line[lineGoalsAgainst] = int32(shots - saves)
	line[lineWins] = int32(s.binomial(starts, clamp01(r.winRate)))
	line[lineShutouts] = int32(s.binomial(starts, clamp01(r.shutoutRate)))
	return line
}
