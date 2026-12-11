package rotoodds

import (
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
)

// Leverage is what one standings gap of a category is worth to a team: the
// expected roto points it would gain if its final value were Step better,
// and lose if it were Step worse, Step being the draw's average gap between
// adjacent teams ((best - worst) / (teams - 1) over the defined values).
// High leverage marks a category where teams are bunched around the team.
type Leverage struct {
	Gain float64
	Loss float64
}

// CategoryOdds is one team's view of one category.
type CategoryOdds struct {
	Category matchupodds.Category
	// Current is the season-to-date value, CurrentPoints its roto points.
	Current        float64
	CurrentDefined bool
	CurrentPoints  float64
	// Final is the distribution of the final value over the draws where it
	// is defined; Undefined counts the others (a ratio without denominator).
	Final     forecast.Distribution
	Undefined int
	Points    forecast.Distribution
	Leverage  Leverage
}

// PositionGames is a team's games at one starting position.
type PositionGames struct {
	Position string
	// Limit is the position's games limit; 0 without one.
	Limit   int64
	Current int64
	Final   forecast.Distribution
	// Exhausted is the share of draws ending at or past the limit.
	Exhausted float64
}

// TeamCoverage counts a team's starts and the starts the forecast has no
// draws for (an unmatched or unforecast player, or a game his forecast club
// does not play), which count as nothing.
type TeamCoverage struct {
	Starts           int
	UnforecastStarts []Start
}

// TeamOdds is one team's simulated season.
type TeamOdds struct {
	TeamID        int
	CurrentPoints float64
	CurrentPlace  Place
	Points        forecast.Distribution
	// Rank[r-1] is the probability of finishing r-th, tied teams sharing
	// their places evenly.
	Rank         []float64
	ExpectedRank float64
	// Tied is the share of draws the team ends tied with another.
	Tied       float64
	Categories []CategoryOdds
	Games      []PositionGames
	// LostGames is the mean number of games played at positions whose limit
	// was already reached, which count nothing.
	LostGames float64
	Coverage  TeamCoverage
}

// Odds are the simulated final standings, the teams in the input's order.
// Settled is true when no team has a start left (the season is over, or no
// game is known past the cutoff): every draw is the current standings, and
// no leverage is computed.
type Odds struct {
	Draws   int
	Settled bool
	Teams   []TeamOdds
}

// teamAcc accumulates one team's draws.
type teamAcc struct {
	points    []float64
	rank      []float64
	tied      int
	catPoints [][]float64
	values    [][]float64
	undefined []int
	gain      []float64
	loss      []float64
	used      [][]float64
	exhausted []int
	lost      int64
}

type accumulator struct {
	teams    []teamAcc
	leverage bool
	limits   []int64
}

func newAccumulator(in Input) *accumulator {
	acc := &accumulator{teams: make([]teamAcc, len(in.Teams)), leverage: in.remaining(), limits: in.Rules.positionLimits()}
	categories, positions := len(in.Rules.Categories), len(in.Rules.Starting)
	for t := range acc.teams {
		acc.teams[t] = teamAcc{
			rank: make([]float64, len(in.Teams)), catPoints: make([][]float64, categories), values: make([][]float64, categories),
			undefined: make([]int, categories), gain: make([]float64, categories), loss: make([]float64, categories),
			used: make([][]float64, positions), exhausted: make([]int, positions),
		}
	}
	return acc
}

func (a *accumulator) add(rules Rules, result drawResult) {
	standings := Standings(rules, result.totals)
	for t, s := range standings {
		team := &a.teams[t]
		team.points = append(team.points, s.Total)
		for r := s.Place.Best(); r <= s.Place.Worst(); r++ {
			team.rank[r-1] += s.Place.share(r)
		}
		if s.Place.Tied > 0 {
			team.tied++
		}
		for k, c := range rules.Categories {
			team.catPoints[k] = append(team.catPoints[k], s.Points[k])
			if v, ok := c.Value(result.totals[t]); ok {
				team.values[k] = append(team.values[k], v)
			} else {
				team.undefined[k]++
			}
		}
		for p, games := range result.used[t] {
			team.used[p] = append(team.used[p], float64(games))
			if a.limits[p] != noLimit && games >= a.limits[p] {
				team.exhausted[p]++
			}
		}
		team.lost += result.lost[t]
	}
	if a.leverage {
		a.addLeverage(rules, result.totals)
	}
}

// addLeverage adds each team's gain and loss of one standings gap in each
// category of one draw.
func (a *accumulator) addLeverage(rules Rules, totals []matchupodds.Totals) {
	scores := make([]score, len(totals))
	others := make([]score, 0, len(totals))
	for k, c := range rules.Categories {
		for t := range totals {
			scores[t] = scoreOf(c, totals[t])
		}
		step := averageGap(scores)
		if step == 0 {
			continue
		}
		for t, s := range scores {
			if !s.defined {
				continue
			}
			others = append(others[:0], scores[:t]...)
			others = append(others, scores[t+1:]...)
			base := pointsAmong(s, others)
			a.teams[t].gain[k] += pointsAmong(score{defined: true, value: s.value + step}, others) - base
			a.teams[t].loss[k] += base - pointsAmong(score{defined: true, value: s.value - step}, others)
		}
	}
}

// averageGap is the average gap between adjacent defined scores, zero with
// fewer than two.
func averageGap(scores []score) float64 {
	n := 0
	var lo, hi float64
	for _, s := range scores {
		if !s.defined {
			continue
		}
		if n == 0 || s.value < lo {
			lo = s.value
		}
		if n == 0 || s.value > hi {
			hi = s.value
		}
		n++
	}
	if n < 2 {
		return 0
	}
	return (hi - lo) / float64(n-1)
}

func (a *accumulator) finish(in Input) Odds {
	odds := Odds{Draws: in.Draws, Settled: !a.leverage, Teams: make([]TeamOdds, len(in.Teams))}
	current := make([]matchupodds.Totals, len(in.Teams))
	for t, team := range in.Teams {
		current[t] = team.Current
	}
	now := Standings(in.Rules, current)
	draws := float64(in.Draws)
	for t, team := range in.Teams {
		acc := a.teams[t]
		out := TeamOdds{TeamID: team.TeamID, CurrentPoints: now[t].Total, CurrentPlace: now[t].Place,
			Points: forecast.Summarize(acc.points), Rank: make([]float64, len(acc.rank)), Tied: float64(acc.tied) / draws,
			LostGames: float64(acc.lost) / draws}
		for r, mass := range acc.rank {
			out.Rank[r] = mass / draws
			out.ExpectedRank += float64(r+1) * out.Rank[r]
		}
		for k, c := range in.Rules.Categories {
			v, ok := c.Value(team.Current)
			out.Categories = append(out.Categories, CategoryOdds{
				Category: c, Current: v, CurrentDefined: ok, CurrentPoints: now[t].Points[k],
				Final: forecast.Summarize(acc.values[k]), Undefined: acc.undefined[k], Points: forecast.Summarize(acc.catPoints[k]),
				Leverage: Leverage{Gain: acc.gain[k] / draws, Loss: acc.loss[k] / draws},
			})
		}
		for p, position := range in.Rules.Starting {
			games := PositionGames{Position: position, Current: team.Used[position], Final: forecast.Summarize(acc.used[p]),
				Exhausted: float64(acc.exhausted[p]) / draws}
			if a.limits[p] != noLimit {
				games.Limit = a.limits[p]
			}
			out.Games = append(out.Games, games)
		}
		odds.Teams[t] = out
	}
	return odds
}
