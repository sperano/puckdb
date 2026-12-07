package forecast

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

const fxDependenceDraws = 4000

// fxCorrelation is the Pearson correlation of two series.
func fxCorrelation(x, y []float64) float64 {
	n := float64(len(x))
	var mx, my float64
	for i := range x {
		mx += x[i]
		my += y[i]
	}
	mx, my = mx/n, my/n
	var sxy, sxx, syy float64
	for i := range x {
		sxy += (x[i] - mx) * (y[i] - my)
		sxx += (x[i] - mx) * (x[i] - mx)
		syy += (y[i] - my) * (y[i] - my)
	}
	return sxy / math.Sqrt(sxx*syy)
}

func fxSeries(t *testing.T, r Result, id int64, stat lineStat) []float64 {
	t.Helper()
	i, _ := fxForecast(t, r, id)
	values := make([]float64, len(r.Lines[i]))
	for d, l := range r.Lines[i] {
		values[d] = float64(l[stat])
	}
	return values
}

func fxClubGoals(t *testing.T, r Result, ids ...int64) []float64 {
	t.Helper()
	total := make([]float64, len(r.Lines[0]))
	for _, id := range ids {
		for d, v := range fxSeries(t, r, id, lineGoals) {
			total[d] += v
		}
	}
	return total
}

func fxShape(team, player float64) Config {
	cfg := fxConfig(fxDependenceDraws)
	cfg.TeamGameShape, cfg.PlayerGameShape = team, player
	return cfg
}

func TestSimulateTeammatesShotsCorrelateThroughTheClubEnvironment(t *testing.T) {
	f := fxSeasonOf(false)
	shots := func(cfg Config) float64 {
		r := fxSimulate(t, cfg, f)
		return fxCorrelation(fxSeries(t, r, fxA1, lineShotsOnGoal), fxSeries(t, r, fxA2, lineShotsOnGoal))
	}
	shared := shots(fxShape(5, 0))
	independent := shots(fxShape(0, 0))
	require.Greater(t, shared, 0.15, "a noisy club environment moves teammates' shots together")
	require.Less(t, math.Abs(independent), 0.06, "without a club factor teammates' shots are independent")
}

func TestSimulateGoalieWinsFollowHisClubsGoals(t *testing.T) {
	r := fxSimulate(t, fxConfig(fxDependenceDraws), fxSeasonOf(false))
	goals := fxClubGoals(t, r, fxA1, fxA2, fxA3, fxA4)
	wins := fxSeries(t, r, fxGoalieA, lineWins)
	require.Greater(t, fxCorrelation(wins, goals), 0.3)

	// Another club's goals say nothing about his wins beyond chance.
	other := fxClubGoals(t, r, fxC1, fxC2)
	require.Less(t, math.Abs(fxCorrelation(wins, other)), 0.06)
}
