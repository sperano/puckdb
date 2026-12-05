package usagefeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
)

const delta = 1e-9

func extractSkater(t *testing.T, in Input, w playerfeature.Window) SkaterUsage {
	t.Helper()
	f, err := Extract(in)
	require.NoError(t, err)
	u, ok := findSkater(f, s1, w)
	require.True(t, ok)
	return u
}

func TestExtract_SkaterMetricsFromEveryInput(t *testing.T) {
	u := extractSkater(t, skaterInput(3), playerfeature.WindowSeason)

	assert.Equal(t, playerfeature.Span{
		Window: playerfeature.WindowSeason, TeamID: homeClub, GamesPlayed: 3, FirstGameDate: day(1), LastGameDate: day(3),
	}, u.Span)
	assert.Equal(t, Metric{Status: StatusOK, Value: 20, Numerator: 3 * s1TOI, Denominator: 3, CoveredGames: 3, Games: 3}, u.TOIPerGame)
	assert.Equal(t, Metric{Status: StatusOK, Value: 15, Numerator: 3 * s1Even, Denominator: 3, CoveredGames: 3, Games: 3}, u.EvenTOIPerGame)
	assert.Equal(t, Metric{Status: StatusOK, Value: 4, Numerator: 3 * s1PowerPlay, Denominator: 3, CoveredGames: 3, Games: 3}, u.PowerPlayTOIPerGame)
	assert.Equal(t, Metric{Status: StatusOK, Value: 0.5, Numerator: 3 * s1ShortHanded, Denominator: 3, CoveredGames: 3, Games: 3}, u.ShortHandedTOIPerGame)
	assert.Equal(t, Metric{Status: StatusOK, Value: 0.8, Numerator: 3 * s1PowerPlay, Denominator: 3 * clubPP, CoveredGames: 3, Games: 3}, u.PowerPlayShare)
	assert.Equal(t, Metric{Status: StatusOK, Value: 0.5, Numerator: 3 * s1ShortHanded, Denominator: 3 * clubSH, CoveredGames: 3, Games: 3}, u.ShortHandedShare)
	assert.Equal(t, Metric{Status: StatusOK, Value: 9, Numerator: 3 * s1Shots, Denominator: 3 * s1TOI, CoveredGames: 3, Games: 3}, u.ShotsPer60)
	assert.Equal(t, Metric{Status: StatusOK, Value: 15, Numerator: 3 * s1Attempts, Denominator: 3 * s1TOI, CoveredGames: 3, Games: 3}, u.ShotAttemptsPer60)
	assert.Equal(t, Metric{Status: StatusOK, Value: 1, Numerator: 3 * s1PPP, Denominator: 3, CoveredGames: 3, Games: 3}, u.PowerPlayPointsPerGame)

	assert.Equal(t, StatusOK, u.Linemates.Status)
	assert.Equal(t, 3, u.Linemates.CoveredGames)
	require.Len(t, u.Linemates.Top, 2)
	assert.Equal(t, Linemate{TeammateID: s2, SharedSeconds: 3 * s1WithS2, GamesTogether: 3}, withoutShare(u.Linemates.Top[0]))
	assert.InDelta(t, 2.0/3, u.Linemates.Top[0].Share, delta)
	assert.Equal(t, Linemate{TeammateID: s3, SharedSeconds: 3 * s1WithS3, GamesTogether: 3}, withoutShare(u.Linemates.Top[1]))
	assert.InDelta(t, 1.0/3, u.Linemates.Top[1].Share, delta)
}

func withoutShare(l Linemate) Linemate {
	l.Share = 0
	return l
}

func TestExtract_SkaterWindowsAreLatestGamesPlayed(t *testing.T) {
	in := skaterInput(7)
	in.Skaters[6].TeamID = thirdClub // traded before game 7
	in.Skaters[6].TOISeconds = 1800

	f, err := Extract(in)
	require.NoError(t, err)
	var windows []playerfeature.Window
	for _, u := range f.Skaters {
		windows = append(windows, u.Window)
	}
	assert.Equal(t, playerfeature.Windows(), windows, "one line per window, in window order")

	last5, _ := findSkater(f, s1, playerfeature.WindowLast5)
	assert.Equal(t, playerfeature.Span{
		Window: playerfeature.WindowLast5, TeamID: thirdClub, GamesPlayed: 5, FirstGameDate: day(3), LastGameDate: day(7),
	}, last5.Span)
	assert.Equal(t, float64(4*s1TOI+1800), last5.TOIPerGame.Numerator)
	last20, _ := findSkater(f, s1, playerfeature.WindowLast20)
	assert.Equal(t, 7, last20.GamesPlayed, "a window longer than the games played takes them all")
}

func TestExtract_MissingInputsAreNeverZero(t *testing.T) {
	in := skaterInput(5)
	in.Games[0].ShiftChart = false // game 1
	in.Games[1].PlayByPlay = false // game 2
	in.Games[2].Logs = LogsMissing // game 3
	in.Games[3].Logs = LogsUnverifiable

	u := extractSkater(t, in, playerfeature.WindowSeason)

	assert.Equal(t, Metric{Status: StatusPartial, Value: 15, Numerator: 4 * s1Even, Denominator: 4, CoveredGames: 4, Games: 5},
		u.EvenTOIPerGame, "four of five games is enough, over those four")
	assert.Equal(t, StatusPartial, u.PowerPlayShare.Status)
	assert.Equal(t, StatusPartial, u.Linemates.Status)
	assert.Equal(t, 4*s1WithS2, u.Linemates.Top[0].SharedSeconds)
	assert.Equal(t, Metric{Status: StatusPartial, Value: 15, Numerator: 4 * s1Attempts, Denominator: 4 * s1TOI, CoveredGames: 4, Games: 5},
		u.ShotAttemptsPer60, "a game without play by play is not zero attempts")
	assert.Equal(t, Metric{Status: StatusMissing, Numerator: 3 * s1PPP, Denominator: 3, CoveredGames: 3, Games: 5},
		u.PowerPlayPointsPerGame, "missing and unverifiable game logs leave three of five games")
	assert.Equal(t, StatusOK, u.TOIPerGame.Status, "the box score is always there")
	assert.Equal(t, StatusOK, u.ShotsPer60.Status)
}

func TestExtract_TooFewShiftChartsIsMissing(t *testing.T) {
	in := skaterInput(5)
	in.Games[0].ShiftChart = false
	in.Games[4].ShiftChart = false

	u := extractSkater(t, in, playerfeature.WindowSeason)

	for name, m := range map[string]Metric{
		"even": u.EvenTOIPerGame, "power play": u.PowerPlayTOIPerGame, "short-handed": u.ShortHandedTOIPerGame,
		"pp share": u.PowerPlayShare, "sh share": u.ShortHandedShare,
	} {
		assert.Equal(t, StatusMissing, m.Status, name)
		assert.Zero(t, m.Value, name)
		assert.Equal(t, 3, m.CoveredGames, name)
	}
	assert.Equal(t, Linemates{Status: StatusMissing, CoveredGames: 3, Games: 5}, u.Linemates)
}

func TestExtract_ShiftChartWithoutTheSkatersLineIsNotCovered(t *testing.T) {
	in := skaterInput(5)
	in.SkaterStrength = in.SkaterStrength[1:] // game 1 has a shift chart, s1 is not in it

	u := extractSkater(t, in, playerfeature.WindowSeason)

	assert.Equal(t, 4, u.EvenTOIPerGame.CoveredGames)
	assert.Equal(t, StatusPartial, u.EvenTOIPerGame.Status)
	assert.Equal(t, 4, u.Linemates.Top[0].GamesTogether, "game 1's pairs do not count without its line")
}

func TestExtract_NoClubPowerPlayIsNotApplicable(t *testing.T) {
	in := skaterInput(2)
	for i := range in.ClubStrength {
		in.ClubStrength[i].PowerPlay = 0
		in.SkaterStrength[i].PowerPlay = 0
	}
	in.ShotAttempts = nil // play by play without an attempt by s1: zero, not missing

	u := extractSkater(t, in, playerfeature.WindowSeason)

	assert.Equal(t, Metric{Status: StatusNotApplicable, CoveredGames: 2, Games: 2}, u.PowerPlayShare)
	assert.Equal(t, Metric{Status: StatusOK, Value: 0, Numerator: 0, Denominator: 2, CoveredGames: 2, Games: 2}, u.PowerPlayTOIPerGame)
	assert.Equal(t, Metric{Status: StatusOK, Numerator: 0, Denominator: 2 * s1TOI, CoveredGames: 2, Games: 2}, u.ShotAttemptsPer60)
}

func TestExtract_NoEvenStrengthTimeHasNoLinemates(t *testing.T) {
	in := skaterInput(2)
	for i := range in.SkaterStrength {
		in.SkaterStrength[i].Even = 0
	}
	in.Pairs = nil

	u := extractSkater(t, in, playerfeature.WindowSeason)

	assert.Equal(t, Linemates{Status: StatusNotApplicable, CoveredGames: 2, Games: 2}, u.Linemates)
}

func TestExtract_LinematesKeepTheTopByTimeThenID(t *testing.T) {
	in := skaterInput(1)
	in.Pairs = []Pair{
		{GameID: 1, PlayerID: s1, TeammateID: 110, SharedSeconds: 100},
		{GameID: 1, PlayerID: s1, TeammateID: 109, SharedSeconds: 300},
		{GameID: 1, PlayerID: s1, TeammateID: 108, SharedSeconds: 300},
		{GameID: 1, PlayerID: s1, TeammateID: 107, SharedSeconds: 200},
	}

	u := extractSkater(t, in, playerfeature.WindowSeason)

	var ids []int64
	for _, l := range u.Linemates.Top {
		ids = append(ids, l.TeammateID)
	}
	assert.Equal(t, []int64{108, 109, 107}, ids)
}
