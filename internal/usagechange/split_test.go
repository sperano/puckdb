package usagechange

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/usagefeature"
)

// A skater on the top line for games 1-30 misses games 31-35 and returns
// for games 36..last on the third line.
func injuryReturn(t *testing.T, last int) Report {
	t.Helper()
	return detect(t, seriesOf(last, append(skaterSeries(1, 30, topLine), skaterSeries(36, last, thirdLine)...)))
}

func TestDetect_InjuryReturnComparesOnlyGamesSinceTheReturn(t *testing.T) {
	r := injuryReturn(t, 41)
	toi := comparison(t, r, skaterID, MetricTOIPerGame)

	assert.Equal(t, &Break{
		Kind: BreakAbsence, FirstGameID: 36, FirstGameDate: day(36), MissedGames: 5,
		FromTeamID: homeClub, ToTeamID: homeClub,
	}, toi.Break)
	// Without the break the recent window would mix games 27-30 in.
	assert.Equal(t, 6, toi.Recent.Games)
	assert.Equal(t, day(36), toi.Recent.FirstGameDate)
	assert.Equal(t, 30, toi.Baseline.Games)
	assert.Equal(t, day(30), toi.Baseline.LastGameDate)
	assert.Equal(t, StatusChange, toi.Status)
	assert.Equal(t, DirectionDown, toi.Direction)
	assert.InDelta(t, -4, toi.Delta, delta)
	assert.InDelta(t, alternatingStdErr(toiJitterMinutes, 30, 6), toi.StdErr, delta)
	require.Len(t, toi.Evidence, 6)
	assert.Equal(t, int64(36), toi.Evidence[0].GameID)
	// Every metric of the skater shares the break.
	for _, c := range r.Comparisons {
		assert.Equal(t, toi.Break, c.Break, c.Metric)
	}
}

func TestDetect_ShortReturnIsInsufficientWithItsBreak(t *testing.T) {
	toi := comparison(t, injuryReturn(t, 38), skaterID, MetricTOIPerGame)
	assert.Equal(t, StatusInsufficientSample, toi.Status)
	assert.Equal(t, 3, toi.Recent.Games)
	require.NotNil(t, toi.Break)
	assert.Equal(t, BreakAbsence, toi.Break.Kind)
}

func TestDetect_ReturnWithACoverageGapIsInsufficient(t *testing.T) {
	games := append(skaterSeries(1, 30, topLine), skaterSeries(36, 40, thirdLine)...)
	games[len(games)-1].PowerPlay = obs(0, 0)
	games[len(games)-1].PowerPlay.Covered = false
	r := detect(t, seriesOf(40, games))

	pp := comparison(t, r, skaterID, MetricPowerPlayTOIPerGame)
	assert.Equal(t, 5, pp.Recent.Games)
	assert.Equal(t, 4, pp.Recent.CoveredGames, "80 % covered, but under the minimum sample")
	assert.Equal(t, StatusInsufficientSample, pp.Status)
	assert.Equal(t, StatusChange, comparison(t, r, skaterID, MetricTOIPerGame).Status)
}

func TestDetect_ShortAbsenceIsNoBreak(t *testing.T) {
	missed := DefaultAbsenceGames - 1
	games := append(skaterSeries(1, 30, thirdLine), skaterSeries(31+missed, 40, thirdLine)...)
	toi := comparison(t, detect(t, seriesOf(40, games)), skaterID, MetricTOIPerGame)
	assert.Nil(t, toi.Break)
	assert.Equal(t, testRecentGames, toi.Recent.Games)
	assert.Equal(t, 38-testRecentGames, toi.Baseline.Games)
}

func TestDetect_AbsenceOfExactlyTheThresholdIsABreak(t *testing.T) {
	first := 31 + DefaultAbsenceGames // games 31-33 missed
	games := append(skaterSeries(1, 30, thirdLine), skaterSeries(first, 40, thirdLine)...)
	toi := comparison(t, detect(t, seriesOf(40, games)), skaterID, MetricTOIPerGame)
	assert.Equal(t, &Break{
		Kind: BreakAbsence, FirstGameID: int64(first), FirstGameDate: day(first), MissedGames: DefaultAbsenceGames,
		FromTeamID: homeClub, ToTeamID: homeClub,
	}, toi.Break)
	assert.Equal(t, 40-first+1, toi.Recent.Games)
	assert.Equal(t, day(first), toi.Recent.FirstGameDate)
}

func TestGoalieKeptGames_LeavesOutAbsencesFromTheThreshold(t *testing.T) {
	// dressed: D D N N D N N N D N
	dressed := []bool{true, true, false, false, true, false, false, false, true, false}
	games := make([]usagefeature.GoalieClubGame, len(dressed))
	for i, d := range dressed {
		games[i].Lineup, games[i].Dressed = true, d
	}
	d := goalieKeptGames(games, DefaultConfig())
	assert.Equal(t, []int{0, 1, 2, 3, 4, 8, 9}, d.kept, "two games not dressed stay, three do not")
	assert.Equal(t, []int{0, 0, 0, 0, 0, DefaultAbsenceGames, 0}, d.missed)
}

func TestGoalieKeptGames_GameWithoutLineupEndsARun(t *testing.T) {
	// N N ? N N D: the game without a box score is kept and splits the run.
	games := make([]usagefeature.GoalieClubGame, 6)
	for i := range games {
		games[i].Lineup = i != 2
	}
	games[5].Dressed = true
	d := goalieKeptGames(games, DefaultConfig())
	assert.Equal(t, []int{0, 1, 2, 3, 4, 5}, d.kept)
	assert.Equal(t, []int{0, 0, 0, 0, 0, 0}, d.missed)
}

func TestGoalieKeptGames_AbsenceEndingAtGameWithoutLineup(t *testing.T) {
	// N…N ? N D: an absence run of DefaultAbsenceGames ended by a game
	// without a box score is left out, and the game keeps its length.
	cfg := DefaultConfig()
	run := cfg.AbsenceGames
	games := make([]usagefeature.GoalieClubGame, run+3)
	for i := range games {
		games[i].Lineup = i != run
	}
	games[run+2].Dressed = true
	d := goalieKeptGames(games, cfg)
	assert.Equal(t, []int{run, run + 1, run + 2}, d.kept)
	assert.Equal(t, []int{DefaultAbsenceGames, 0, 0}, d.missed)
}

func TestDetect_ClubChangeStartsTheRecentWindow(t *testing.T) {
	games := append(skaterSeries(1, 35, thirdLine), skaterSeries(36, 40, topLine)...)
	s := seriesOf(40, games)
	for i := 35; i < 40; i++ {
		games[i].TeamID = thirdClub
		s.Games[i].HomeTeamID = thirdClub
	}
	r := detect(t, s)
	toi := comparison(t, r, skaterID, MetricTOIPerGame)

	assert.Equal(t, &Break{
		Kind: BreakClubChange, FirstGameID: 36, FirstGameDate: day(36),
		FromTeamID: homeClub, ToTeamID: thirdClub,
	}, toi.Break)
	assert.Equal(t, int64(thirdClub), toi.TeamID)
	assert.Equal(t, DefaultMinRecentGames, toi.Recent.Games)
	assert.Equal(t, DefaultBaselineGames, toi.Baseline.Games)
	assert.Equal(t, StatusChange, toi.Status)
	assert.Equal(t, int64(thirdClub), toi.Evidence[0].TeamID)
}

func TestDetect_ClubChangeCutsTheBaseline(t *testing.T) {
	games := skaterSeries(1, 40, thirdLine)
	s := seriesOf(40, games)
	for i := 0; i < 5; i++ { // games 1-5 for the away club
		games[i].TeamID = awayClub
	}
	toi := comparison(t, detect(t, s), skaterID, MetricTOIPerGame)
	assert.Nil(t, toi.Break)
	assert.Equal(t, 25, toi.Baseline.Games)
	assert.Equal(t, day(6), toi.Baseline.FirstGameDate)
}

func TestDetect_BaselineIsCappedToTheGamesBeforeTheRecentWindow(t *testing.T) {
	n := testRecentGames + DefaultBaselineGames + 15
	toi := comparison(t, detect(t, seriesOf(n, skaterSeries(1, n, thirdLine))), skaterID, MetricTOIPerGame)
	assert.Equal(t, DefaultBaselineGames, toi.Baseline.Games)
	assert.Equal(t, day(16), toi.Baseline.FirstGameDate)
}

func TestClubSchedule_GamesBetweenIsExclusive(t *testing.T) {
	s := newClubSchedule(schedule(10))
	assert.Equal(t, 4, s.gamesBetween(homeClub, day(2), day(7)))
	assert.Equal(t, 0, s.gamesBetween(homeClub, day(2), day(3)))
	assert.Equal(t, 4, s.gamesBetween(awayClub, day(2), day(7)))
	assert.Equal(t, 0, s.gamesBetween(thirdClub, day(2), day(7)))
	assert.Equal(t, 9, s.gamesBetween(homeClub, day(0), day(10)))
}
