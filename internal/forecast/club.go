package forecast

import "math"

// maxAssistsPerGoal is the most assists a goal can carry.
const maxAssistsPerGoal = 2

// member is one forecast player's place in a club game: his index and the
// index of the game among his sides.
type member struct {
	player int
	side   int
}

// dressedSkater is a skater dressed for one simulated club game.
type dressedSkater struct {
	member
	line    Line
	assists float64 // assist weight: assist rate times involvement
	goals   float64 // expected goals: shot rate times shooting percentage times involvement
}

// simulateClubGame draws one club's skaters in one game. Each dressed
// skater's shots, made shots, faceoffs, hits, blocks, penalties, ice time
// and plus-minus come from his own rates (simulateSkaterLine); each goal
// then draws up to two assists among his dressed teammates, weighted by
// their assist rates, so a club's goals, assists and points move together
// as on the ice. Returns the club's lines and its goals.
func simulateClubGame(cfg Config, s sampler, plan *drawPlan, params []drawParams, members []member, own, opp float64) ([]dressedSkater, int) {
	var dressed []dressedSkater
	for _, m := range members {
		pl, d := plan.players[m.player], params[m.player].skater
		if !s.bernoulli(d.available) {
			continue
		}
		w := s.meanOneGamma(cfg.PlayerGameShape)
		dressed = append(dressed, dressedSkater{
			member: m, line: simulateSkaterLine(cfg, s, pl.skater, d, w, own, opp),
			assists: d.assists * w, goals: d.shots * d.shooting * w,
		})
	}
	goals := 0
	slot := assistSlotProbability(dressed)
	for i := range dressed {
		for range dressed[i].line[lineGoals] {
			goals++
			first := pickAssister(s, dressed, slot, i, -1)
			if first >= 0 {
				dressed[first].line[lineAssists]++
				if second := pickAssister(s, dressed, slot, i, first); second >= 0 {
					dressed[second].line[lineAssists]++
				}
			}
		}
	}
	for i := range dressed {
		line := &dressed[i].line
		line[linePoints] = line[lineGoals] + line[lineAssists]
		line[linePowerPlayPoints] = int32(s.binomial(int(line[linePoints]), params[dressed[i].player].skater.powerPlay))
	}
	return dressed, goals
}

// assistSlotProbability is the chance r that each of a goal's two assist
// slots is filled (the second only after the first), chosen so a goal's
// expected assists r(1+r) equal the lineup's expected assists per goal,
// capped at maxAssistsPerGoal (both slots always filled).
func assistSlotProbability(dressed []dressedSkater) float64 {
	assists, goals := 0.0, 0.0
	for _, d := range dressed {
		assists += d.assists
		goals += d.goals
	}
	perGoal := min(ratio(assists, goals), maxAssistsPerGoal)
	return (math.Sqrt(1+4*perGoal) - 1) / 2
}

// pickAssister fills an assist slot with probability slot, picking among
// the dressed skaters other than scorer and first by assist weight; -1
// when the slot stays empty or no teammate can take it.
func pickAssister(s sampler, dressed []dressedSkater, slot float64, scorer, first int) int {
	if !s.bernoulli(slot) {
		return -1
	}
	total := 0.0
	for j, d := range dressed {
		if j != scorer && j != first {
			total += d.assists
		}
	}
	if total <= 0 {
		return -1
	}
	u := s.uniform() * total
	for j, d := range dressed {
		if j == scorer || j == first {
			continue
		}
		if u -= d.assists; u < 0 {
			return j
		}
	}
	return -1
}
