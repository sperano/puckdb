package forecast

import (
	"math"

	"github.com/sperano/puckdb/internal/projection"
)

// overtimeWinShare is a goalie's chance to win a game tied after
// regulation (overtime and shootout as a coin flip).
const overtimeWinShare = 0.5

// penaltyMinutes is the minutes of one penalty: penalty minutes are drawn
// as a count of minor penalties.
const penaltyMinutes = 2

// skaterDraw is a skater's parameters in one draw.
type skaterDraw struct {
	available, shots, shooting, assists, powerPlay float64
	penalties, hits, blocks, faceoffs, faceoffWins float64
}

// goalieDraw is a goalie's parameters in one draw.
type goalieDraw struct {
	startShare, shotsAgainst, savePct float64
}

type drawParams struct {
	skater skaterDraw
	goalie goalieDraw
}

// drawPlayerParams draws a player's rates and proportions for one draw: the
// same for every game of the draw, so a player's games share his parameter
// uncertainty.
func drawPlayerParams(s sampler, p player) drawParams {
	if p.kind == projection.PlayerKindGoalie {
		return drawParams{goalie: goalieDraw{
			startShare:   p.goalie.startShare.draw(s),
			shotsAgainst: p.goalie.shotsAgainst.draw(s),
			savePct:      p.goalie.savePct.draw(s),
		}}
	}
	post := p.skater
	return drawParams{skater: skaterDraw{
		available:   post.available.draw(s),
		shots:       post.shots.draw(s),
		shooting:    post.shooting.draw(s),
		assists:     post.assists.draw(s),
		powerPlay:   post.powerPlay.draw(s),
		penalties:   post.penalties.draw(s),
		hits:        post.hits.draw(s),
		blocks:      post.blocks.draw(s),
		faceoffs:    post.faceoffs.draw(s),
		faceoffWins: post.faceoffWins.draw(s),
	}}
}

// simulateSkaterLine draws a dressed skater's own counts in one game
// with involvement w: ice time, shots scaled by his club's environment,
// goals as made shots, blocks scaled by the opponent's environment,
// faceoffs, hits, penalties, and plus-minus as on-ice goals for minus
// against around his posterior mean. Assists, points and power-play points
// come from the club game (simulateClubGame).
func simulateSkaterLine(cfg Config, s sampler, post skaterPosterior, d skaterDraw, w, own, opp float64) Line {
	var line Line
	shots := s.poisson(d.shots * own * w)
	faceoffs := s.poisson(d.faceoffs * w)
	won := s.binomial(faceoffs, d.faceoffWins)
	events := cfg.PlusMinusEventsPerGame * w
	onFor := s.poisson(events*own + math.Max(post.plusMinus, 0))
	onAgainst := s.poisson(events*opp + math.Max(-post.plusMinus, 0))
	line[lineGamesPlayed] = 1
	line[lineTOISeconds] = int32(math.Round(post.toi * w))
	line[lineShotsOnGoal] = int32(shots)
	line[lineGoals] = int32(s.binomial(shots, d.shooting))
	line[linePenaltyMinutes] = int32(penaltyMinutes * s.poisson(d.penalties*w/penaltyMinutes))
	line[lineHits] = int32(s.poisson(d.hits * w))
	line[lineBlockedShots] = int32(s.poisson(d.blocks * w * opp))
	line[lineFaceoffsWon] = int32(won)
	line[lineFaceoffsLost] = int32(faceoffs - won)
	line[linePlusMinus] = int32(onFor - onAgainst)
	return line
}

// simulateStart draws one start: shots against scaled by the opponent's
// environment, saves among them, goals against as the rest, and a shutout
// when no shot went in; the decision compares goals against with goalsFor,
// his club's goals in the same simulated game. A start is a full
// regulation game.
func simulateStart(s sampler, d goalieDraw, goalsFor int, opp float64) Line {
	var line Line
	shots := s.poisson(d.shotsAgainst * opp)
	saves := s.binomial(shots, d.savePct)
	against := shots - saves
	won := goalsFor > against || (goalsFor == against && s.bernoulli(overtimeWinShare))
	line[lineGamesPlayed] = 1
	line[lineGamesStarted] = 1
	line[lineTOISeconds] = RegulationSeconds
	line[lineShotsAgainst] = int32(shots)
	line[lineSaves] = int32(saves)
	line[lineGoalsAgainst] = int32(against)
	if won {
		line[lineWins] = 1
	}
	if against == 0 {
		line[lineShutouts] = 1
	}
	return line
}
