package usagechange

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/usagefeature"
)

const goalieShotsAgainst = 30

// goalieSeries is 40 home-club games; the goalie starts and plays the full
// game when started(game) holds, else sits.
func goalieSeries(player int64, started func(game int) bool) usagefeature.GoalieSeries {
	g := usagefeature.GoalieSeries{PlayerID: player, TeamID: homeClub}
	for game := 1; game <= 40; game++ {
		cg := usagefeature.GoalieClubGame{GameID: int64(game), Date: day(game), Start: obs(0, 1)}
		if started(game) {
			cg.Appeared = true
			cg.Start = obs(1, 1)
			cg.ShotsAgainst = obs(goalieShotsAgainst, fullGameSeconds)
		}
		g.Games = append(g.Games, cg)
	}
	return g
}

// lostCrease: the starter takes two of every three baseline games, then one
// of the last ten.
func lostCrease(game int) bool {
	if game > 30 {
		return game == 33
	}
	return game%3 != 0
}

func goalieReport(t *testing.T, gs ...usagefeature.GoalieSeries) Report {
	t.Helper()
	s := seriesOf(40, nil)
	s.Skaters = nil
	s.Goalies = gs
	return detect(t, s)
}

func TestDetect_GoalieLosingTheCreaseIsAStartShareChange(t *testing.T) {
	r := goalieReport(t, goalieSeries(starterID, lostCrease))
	start := comparison(t, r, starterID, MetricStartShare)

	assert.Equal(t, RoleGoalie, start.Role)
	assert.Equal(t, CategoryUsage, start.Category)
	assert.Equal(t, StatusChange, start.Status)
	assert.Equal(t, DirectionDown, start.Direction)
	assert.InDelta(t, 20.0/30, start.Baseline.Value, delta)
	assert.InDelta(t, 0.1, start.Recent.Value, delta)
	// Agresti-Caffo: (20+1)/32 over 30 games, (1+1)/12 over 10.
	pb, pr := 21.0/32, 2.0/12
	assert.InDelta(t, math.Sqrt(pb*(1-pb)/32+pr*(1-pr)/12), start.StdErr, delta)
	assert.Equal(t, 9, start.SupportingGames)
	require.Len(t, start.Evidence, 10)
	assert.Equal(t, EvidenceGame{GameID: 33, Date: day(33), TeamID: homeClub, Numerator: 1, Denominator: 1, Value: 1}, start.Evidence[2])
	assert.Equal(t, EvidenceGame{GameID: 34, Date: day(34), TeamID: homeClub, Denominator: 1, Supports: true}, start.Evidence[3])

	// Shots against count only his appearances: one recent game.
	sa := comparison(t, r, starterID, MetricShotsAgainstPer60)
	assert.Equal(t, CategoryProduction, sa.Category)
	assert.Equal(t, StatusInsufficientSample, sa.Status)
	assert.Equal(t, 20, sa.Baseline.Games)
	assert.Equal(t, 1, sa.Recent.Games)
}

func TestDetect_GoalieStableStarterAndKnownWorkload(t *testing.T) {
	r := goalieReport(t, goalieSeries(starterID, func(int) bool { return true }))
	start := comparison(t, r, starterID, MetricStartShare)
	assert.Equal(t, StatusStable, start.Status)
	assert.InDelta(t, 1, start.Recent.Value, delta)
	sa := comparison(t, r, starterID, MetricShotsAgainstPer60)
	assert.Equal(t, StatusStable, sa.Status)
	assert.InDelta(t, goalieShotsAgainst, sa.Recent.Value, delta)
	assert.InDelta(t, resolutionPer60, sa.StdErr, delta)
}

func TestDetect_GoalieUnknownStartersAreMissing(t *testing.T) {
	g := goalieSeries(starterID, lostCrease)
	for i := 37; i < 40; i++ {
		g.Games[i].Start.Covered = false
	}
	start := comparison(t, goalieReport(t, g), starterID, MetricStartShare)
	assert.Equal(t, StatusMissing, start.Status)
	assert.Equal(t, 10, start.Recent.Games)
	assert.Equal(t, 7, start.Recent.CoveredGames)
}
