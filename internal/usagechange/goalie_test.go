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
// game when started(game) holds, else sits dressed.
func goalieSeries(player int64, started func(game int) bool) usagefeature.GoalieSeries {
	g := usagefeature.GoalieSeries{PlayerID: player, TeamID: homeClub}
	for game := 1; game <= 40; game++ {
		cg := usagefeature.GoalieClubGame{GameID: int64(game), Date: day(game), Lineup: true, Dressed: true, Start: obs(0, 1)}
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

// notDressed takes games first..last (inclusive) of g out of the lineup.
func notDressed(g usagefeature.GoalieSeries, first, last int) usagefeature.GoalieSeries {
	for i := first - 1; i < last; i++ {
		g.Games[i] = usagefeature.GoalieClubGame{GameID: int64(i + 1), Date: day(i + 1), Lineup: true, Start: obs(0, 1)}
	}
	return g
}

func TestDetect_GoalieInjuryReturnIsNoStartShareChange(t *testing.T) {
	g := notDressed(goalieSeries(starterID, func(int) bool { return true }), 26, 30)
	start := comparison(t, goalieReport(t, g), starterID, MetricStartShare)

	assert.Equal(t, &Break{
		Kind: BreakAbsence, FirstGameID: 31, FirstGameDate: day(31), MissedGames: 5,
		FromTeamID: homeClub, ToTeamID: homeClub,
	}, start.Break)
	assert.Equal(t, 25, start.Baseline.Games, "the games he missed are no zero starts")
	assert.InDelta(t, 1, start.Baseline.Value, delta)
	assert.Equal(t, testRecentGames, start.Recent.Games)
	assert.Equal(t, StatusStable, start.Status)
}

func TestDetect_GoalieAbsenceInsideTheRecentWindowStartsIt(t *testing.T) {
	g := notDressed(goalieSeries(starterID, func(int) bool { return true }), 33, 35)
	start := comparison(t, goalieReport(t, g), starterID, MetricStartShare)

	assert.Equal(t, &Break{
		Kind: BreakAbsence, FirstGameID: 36, FirstGameDate: day(36), MissedGames: 3,
		FromTeamID: homeClub, ToTeamID: homeClub,
	}, start.Break)
	assert.Equal(t, 5, start.Recent.Games)
	assert.Equal(t, day(36), start.Recent.FirstGameDate)
	assert.Equal(t, day(32), start.Baseline.LastGameDate, "the games he missed are in neither window")
}

// noBoxScore makes games first..last (inclusive) of g club games whose box
// score lists no goalie: whether he dressed is unknown.
func noBoxScore(g usagefeature.GoalieSeries, first, last int) usagefeature.GoalieSeries {
	for i := first - 1; i < last; i++ {
		g.Games[i] = usagefeature.GoalieClubGame{GameID: int64(i + 1), Date: day(i + 1)}
	}
	return g
}

func TestDetect_GoalieGamesWithoutBoxScoreAreNoAbsence(t *testing.T) {
	g := noBoxScore(goalieSeries(starterID, func(int) bool { return true }), 33, 35)
	start := comparison(t, goalieReport(t, g), starterID, MetricStartShare)

	assert.Nil(t, start.Break)
	assert.Equal(t, testRecentGames, start.Recent.Games, "kept, uncovered")
	assert.Equal(t, day(31), start.Recent.FirstGameDate)
}

func TestDetect_GoalieCurrentlyOutIsJudgedOnHisLastGames(t *testing.T) {
	g := notDressed(goalieSeries(starterID, func(int) bool { return true }), 36, 40)
	start := comparison(t, goalieReport(t, g), starterID, MetricStartShare)

	assert.Nil(t, start.Break)
	assert.Equal(t, day(26), start.Recent.FirstGameDate)
	assert.Equal(t, day(35), start.Recent.LastGameDate)
	assert.InDelta(t, 1, start.Recent.Value, delta)
	assert.Equal(t, StatusStable, start.Status)
}

func TestDetect_GoalieShortlyOutStillCountsAsNotStarting(t *testing.T) {
	g := notDressed(goalieSeries(starterID, func(int) bool { return true }), 39, 40)
	start := comparison(t, goalieReport(t, g), starterID, MetricStartShare)

	assert.Nil(t, start.Break)
	assert.Equal(t, testRecentGames, start.Recent.Games)
	assert.Equal(t, day(40), start.Recent.LastGameDate)
	assert.InDelta(t, 0.8, start.Recent.Value, delta)
}
