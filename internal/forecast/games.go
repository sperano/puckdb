package forecast

import "slices"

// GameDraws are the per-game draws SimulateGames keeps: Players maps a kept
// player's NHL ID to his club's window games and his line in each of them
// in every draw (a zero line when he did not play it).
type GameDraws struct {
	Draws   int
	Players map[int64]PlayerGameDraws
}

// PlayerGameDraws are one player's lines per club game: Lines[g][d] is his
// line in game GameIDs[g] of draw d. Draw d is the same draw as
// Result.Lines' d, so his lines over his games sum to Result.Lines[i][d].
type PlayerGameDraws struct {
	GameIDs []int64
	Lines   [][]Line
}

// Game returns the player's lines over the draws in game id, and false when
// the game is not one of his club's window games.
func (p PlayerGameDraws) Game(id int64) ([]Line, bool) {
	g := slices.Index(p.GameIDs, id)
	if g < 0 {
		return nil, false
	}
	return p.Lines[g], true
}

// keep allocates the per-game draws of the listed players the plan
// forecasts, draws draws of them from draw a.first on; nil keep keeps none.
func (a *dateAccumulator) keep(draws int, plan *drawPlan, keep []int64) GameDraws {
	if keep == nil {
		return GameDraws{}
	}
	result := GameDraws{Draws: draws, Players: make(map[int64]PlayerGameDraws, len(keep))}
	a.kept = make(map[int][][]Line, len(keep))
	for i, p := range plan.players {
		if !slices.Contains(keep, p.id) {
			continue
		}
		games := PlayerGameDraws{GameIDs: make([]int64, len(plan.sides[i])), Lines: make([][]Line, len(plan.sides[i]))}
		for k, sd := range plan.sides[i] {
			games.GameIDs[k] = plan.games[sd.game].ID
			games.Lines[k] = make([]Line, draws)
		}
		a.kept[i] = games.Lines
		result.Players[p.id] = games
	}
	return result
}

// Summarize returns the mean, standard deviation and 10th, 50th and 90th
// percentiles of values (sorting them in place); zero for no values.
func Summarize(values []float64) Distribution {
	return distributionOf(values)
}
