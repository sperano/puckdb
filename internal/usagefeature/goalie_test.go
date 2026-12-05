package usagefeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
)

func extractGoalies(t *testing.T) Features {
	t.Helper()
	f, err := Extract(goalieInput())
	require.NoError(t, err)
	return f
}

func TestExtract_GoalieStartShareCountsTheClubsGames(t *testing.T) {
	f := extractGoalies(t)

	season, ok := findGoalie(f, g1, playerfeature.WindowSeason)
	require.True(t, ok)
	assert.Equal(t, GoalieUsage{
		PlayerID: g1, Window: playerfeature.WindowSeason, TeamID: homeClub, ClubGames: 6,
		FirstGameDate: day(1), LastGameDate: day(6), Appearances: 4, Starts: 4,
		StartShare: Metric{Status: StatusPartial, Value: 0.8, Numerator: 4, Denominator: 5, CoveredGames: 5, Games: 6},
		ShotsAgainstPer60: Metric{
			Status: StatusOK, Value: 30, Numerator: 115, Denominator: 3*3600 + 3000, CoveredGames: 4, Games: 4,
		},
	}, season, "game 5 does not say who started: five of six games")

	last5, _ := findGoalie(f, g1, playerfeature.WindowLast5)
	assert.Equal(t, day(2), last5.FirstGameDate)
	assert.Equal(t, 3, last5.Appearances)
	assert.Equal(t, Metric{Status: StatusPartial, Value: 0.75, Numerator: 3, Denominator: 4, CoveredGames: 4, Games: 5}, last5.StartShare)

	backup, _ := findGoalie(f, g2, playerfeature.WindowSeason)
	assert.Equal(t, 3, backup.Appearances, "a relief appearance is one, not a start")
	assert.Equal(t, 1, backup.Starts, "his start in game 5 is not known from the club's box score")
	assert.InDelta(t, 0.2, backup.StartShare.Value, delta)
	assert.InDelta(t, 68.0*3600/7800, backup.ShotsAgainstPer60.Value, delta)
}

func TestExtract_GoalieWithoutAppearanceInWindow(t *testing.T) {
	f := extractGoalies(t)

	season, _ := findGoalie(f, g5, playerfeature.WindowSeason)
	assert.Equal(t, 7, season.ClubGames)
	assert.Equal(t, Metric{Status: StatusOK, Value: 0, Numerator: 0, Denominator: 7, CoveredGames: 7, Games: 7},
		season.StartShare, "no start in seven known games is a share of zero")
	assert.Equal(t, StatusOK, season.ShotsAgainstPer60.Status)

	last5, _ := findGoalie(f, g5, playerfeature.WindowLast5)
	assert.Equal(t, 0, last5.Appearances)
	assert.Equal(t, Metric{Status: StatusNotApplicable}, last5.ShotsAgainstPer60)
	assert.Equal(t, StatusOK, last5.StartShare.Status)
}

func TestExtract_GoalieFollowsHisLatestClub(t *testing.T) {
	f := extractGoalies(t)

	traded, ok := findGoalie(f, g4, playerfeature.WindowSeason)
	require.True(t, ok)
	assert.Equal(t, int64(thirdClub), traded.TeamID)
	assert.Equal(t, 1, traded.ClubGames)
	assert.Equal(t, 1, traded.Appearances, "his relief appearance for the old club is not counted")
	assert.Equal(t, Metric{Status: StatusOK, Value: 1, Numerator: 1, Denominator: 1, CoveredGames: 1, Games: 1}, traded.StartShare)

	_, ok = findGoalie(f, g6, playerfeature.WindowSeason)
	assert.False(t, ok, "a goalie dressed but never played has no workload")

	var players []int64
	for _, u := range f.Goalies {
		if u.Window == playerfeature.WindowSeason {
			players = append(players, u.PlayerID)
		}
	}
	assert.Equal(t, []int64{g1, g2, g3, g4, g5}, players)
}
