package rotoodds

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sperano/puckdb/internal/matchupodds"
)

func TestCategoryPointsSplitsTiedPlaces(t *testing.T) {
	rules := testRules(t, 0)
	_, g := category(t, rules, statGoals)

	got := CategoryPoints(g, []matchupodds.Totals{goals(10), goals(30), goals(10), goals(5), goals(30)})

	// Two tied for first share 5 and 4, two tied for third share 3 and 2.
	assert.Equal(t, []float64{2.5, 4.5, 2.5, 1, 4.5}, got)
}

func TestCategoryPointsComparesRatiosAtTheirDisplayedPrecision(t *testing.T) {
	rules := testRules(t, 0)
	_, gaa := category(t, rules, statGAA)
	_, svp := category(t, rules, statSavePct)
	totals := []matchupodds.Totals{
		goalie(1, 0, 0, 0, 2, 3600),         // GAA 2.00
		goalie(1, 0, 0, 0, 2001, 3600*1000), // GAA 2.001: shown 2.00, tied
		goalie(1, 0, 0, 0, 3, 3600),         // GAA 3.00: worst defined
		{},                                  // no goalie time: undefined
	}

	assert.Equal(t, []float64{3.5, 3.5, 2, 1}, CategoryPoints(gaa, totals), "lower is better; undefined ranks last")

	saves := []matchupodds.Totals{goalie(1, 0, 9105, 10000, 0, 0), goalie(1, 0, 9114, 10000, 0, 0), {}, {}}
	assert.Equal(t, []float64{3.5, 3.5, 1.5, 1.5}, CategoryPoints(svp, saves), ".9105 and .9114 both show .911; two undefined tie")
}

func TestStandingsTotalsPointsAndSharesTiedPlaces(t *testing.T) {
	rules := testRules(t, 0)
	rules.Categories = rules.Categories[:2] // goals and wins
	totals := []matchupodds.Totals{
		plus(goals(30), goalie(1, 1, 0, 0, 0, 0)), // 3 + 1 = 4
		plus(goals(20), goalie(1, 3, 0, 0, 0, 0)), // 2 + 3 = 5
		plus(goals(10), goalie(1, 2, 0, 0, 0, 0)), // 1 + 2 = 3
	}

	got := Standings(rules, totals)

	assert.Equal(t, []float64{3, 1}, got[0].Points)
	assert.Equal(t, []float64{4, 5, 3}, []float64{got[0].Total, got[1].Total, got[2].Total})
	assert.Equal(t, []Place{{Better: 1}, {}, {Better: 2}}, []Place{got[0].Place, got[1].Place, got[2].Place})

	totals[2] = plus(goals(10), goalie(1, 3, 0, 0, 0, 0)) // wins tie at 3: 1 + 2.5 = 3.5; team 2 has 2 + 2.5 = 4.5
	got = Standings(rules, totals)
	assert.Equal(t, []float64{4, 4.5, 3.5}, []float64{got[0].Total, got[1].Total, got[2].Total})

	totals[0] = plus(goals(20), goalie(1, 3, 0, 0, 0, 0)) // identical to team 2
	got = Standings(rules, totals)
	assert.Equal(t, Place{Tied: 1}, got[0].Place)
	assert.Equal(t, Place{Tied: 1}, got[1].Place)
	assert.Equal(t, Place{Better: 2}, got[2].Place)
	assert.Equal(t, 1, got[0].Place.Best())
	assert.Equal(t, 2, got[0].Place.Worst())
	assert.Equal(t, 1.5, got[0].Place.Mean())
}

func TestPlaceShareSplitsTiedPlacesEvenly(t *testing.T) {
	p := Place{Better: 1, Tied: 2}

	assert.Equal(t, []float64{0, 1.0 / 3, 1.0 / 3, 1.0 / 3, 0}, []float64{p.share(1), p.share(2), p.share(3), p.share(4), p.share(5)})
}
