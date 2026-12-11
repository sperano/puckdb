package rotoodds

import (
	"math"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/matchupodds"
)

// pointsEpsilon is the difference under which two teams' roto point totals
// are equal. Totals are sums of whole and half points, exact in float64;
// the epsilon only guards the comparison.
const pointsEpsilon = 1e-9

// score is a team's comparable value of one category: higher is better,
// and an undefined ratio (no denominator) is below every defined value.
type score struct {
	defined bool
	value   float64
}

// scoreOf reads a team's category value at Yahoo's displayed precision,
// signed so that higher is better.
func scoreOf(c matchupodds.Category, totals matchupodds.Totals) score {
	v, ok := c.Value(totals)
	if !ok {
		return score{}
	}
	v = c.Displayed(v)
	if c.Direction == draft.LowerIsBetter {
		v = -v
	}
	return score{defined: true, value: v}
}

// compare orders two scores: positive when a is better.
func compare(a, b score) int {
	switch {
	case a.defined != b.defined:
		if a.defined {
			return 1
		}
		return -1
	case !a.defined || a.value == b.value:
		return 0
	case a.value > b.value:
		return 1
	}
	return -1
}

// pointsAmong are the roto points of a team scoring s among the others:
// Yahoo gives the best of n teams n points and the worst 1, and teams tied
// share the average of the points of the places they hold, which is one
// point plus one per team below plus half a point per team tied.
func pointsAmong(s score, others []score) float64 {
	points := 1.0
	for _, o := range others {
		switch compare(s, o) {
		case 1:
			points++
		case 0:
			points += 0.5
		}
	}
	return points
}

// CategoryPoints gives each team's roto points in one category.
func CategoryPoints(c matchupodds.Category, totals []matchupodds.Totals) []float64 {
	scores := make([]score, len(totals))
	for t, team := range totals {
		scores[t] = scoreOf(c, team)
	}
	return pointsOf(scores)
}

func pointsOf(scores []score) []float64 {
	points := make([]float64, len(scores))
	others := make([]score, 0, len(scores))
	for t, s := range scores {
		others = append(others[:0], scores[:t]...)
		others = append(others, scores[t+1:]...)
		points[t] = pointsAmong(s, others)
	}
	return points
}

// Place is a team's place in the overall standings: Better teams have more
// roto points and Tied others as many, so it shares places Better+1 through
// Better+1+Tied. Yahoo breaks no tie of a rotisserie season's totals.
type Place struct {
	Better int
	Tied   int
}

// Best is the best place the team shares; Worst the worst.
func (p Place) Best() int  { return p.Better + 1 }
func (p Place) Worst() int { return p.Better + 1 + p.Tied }

// Mean is the average of the places the team shares.
func (p Place) Mean() float64 { return float64(p.Best()+p.Worst()) / 2 }

// share returns the probability mass the place puts on rank r (1-based):
// tied teams split their places evenly.
func (p Place) share(r int) float64 {
	if r < p.Best() || r > p.Worst() {
		return 0
	}
	return 1 / float64(p.Tied+1)
}

// Standing is one team's roto result: its points per category (in the
// rules' order), their total and its place.
type Standing struct {
	Points []float64
	Total  float64
	Place  Place
}

// Standings scores the teams' totals under the rules.
func Standings(rules Rules, totals []matchupodds.Totals) []Standing {
	standings := make([]Standing, len(totals))
	for t := range standings {
		standings[t].Points = make([]float64, len(rules.Categories))
	}
	for k, c := range rules.Categories {
		for t, points := range CategoryPoints(c, totals) {
			standings[t].Points[k] = points
			standings[t].Total += points
		}
	}
	for t := range standings {
		for o := range standings {
			if o == t {
				continue
			}
			switch diff := standings[o].Total - standings[t].Total; {
			case math.Abs(diff) <= pointsEpsilon:
				standings[t].Place.Tied++
			case diff > 0:
				standings[t].Place.Better++
			}
		}
	}
	return standings
}
