package usagefeature

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
)

func TestExtractSeries_SkaterGamesCarryEachInputAndItsCoverage(t *testing.T) {
	in := skaterInput(3)
	in.Games[1].ShiftChart = false
	in.Games[2].PlayByPlay = false
	in.Games[2].Logs = LogsMissing

	s, err := ExtractSeries(in)
	require.NoError(t, err)
	assert.Equal(t, testSeason, s.Season)
	assert.Equal(t, day(3), s.Cutoff)
	assert.Equal(t, CalculationVersion, s.CalculationVersion)
	assert.Len(t, s.Games, 3)
	require.Len(t, s.Skaters, 1)
	assert.Equal(t, int64(s1), s.Skaters[0].PlayerID)
	games := s.Skaters[0].Games
	require.Len(t, games, 3)

	assert.Equal(t, SkaterGameUsage{
		GameID: 1, TeamID: homeClub, Date: day(1),
		TOI:              Observation{Numerator: s1TOI, Denominator: 1, Covered: true},
		Even:             Observation{Numerator: s1Even, Denominator: 1, Covered: true},
		PowerPlay:        Observation{Numerator: s1PowerPlay, Denominator: 1, Covered: true},
		ShortHanded:      Observation{Numerator: s1ShortHanded, Denominator: 1, Covered: true},
		PowerPlayShare:   Observation{Numerator: s1PowerPlay, Denominator: clubPP, Covered: true},
		ShortHandedShare: Observation{Numerator: s1ShortHanded, Denominator: clubSH, Covered: true},
		Shots:            Observation{Numerator: s1Shots, Denominator: s1TOI, Covered: true},
		ShotAttempts:     Observation{Numerator: s1Attempts, Denominator: s1TOI, Covered: true},
		PowerPlayPoints:  Observation{Numerator: s1PPP, Denominator: 1, Covered: true},
	}, games[0])
	// No shift chart: every strength input uncovered, the rest kept.
	assert.Equal(t, Observation{}, games[1].Even)
	assert.Equal(t, Observation{}, games[1].PowerPlayShare)
	assert.True(t, games[1].ShotAttempts.Covered)
	// No play by play, no logs.
	assert.Equal(t, Observation{}, games[2].ShotAttempts)
	assert.Equal(t, Observation{}, games[2].PowerPlayPoints)
	assert.True(t, games[2].PowerPlay.Covered)
}

func TestExtractSeries_GoalieSeriesIsHisCurrentClubsGames(t *testing.T) {
	s, err := ExtractSeries(goalieInput())
	require.NoError(t, err)

	var ids []int64
	for _, g := range s.Goalies {
		ids = append(ids, g.PlayerID)
	}
	assert.Equal(t, []int64{g1, g2, g3, g4, g5}, ids, "g6 never played")

	g1Series := s.Goalies[0]
	assert.Equal(t, int64(homeClub), g1Series.TeamID)
	require.Len(t, g1Series.Games, 6)
	assert.Equal(t, GoalieClubGame{
		GameID: 1, Date: day(1), Lineup: true, Dressed: true, Appeared: true,
		Start:        Observation{Numerator: 1, Denominator: 1, Covered: true},
		ShotsAgainst: Observation{Numerator: 30, Denominator: 3600, Covered: true},
	}, g1Series.Games[0])
	assert.Equal(t, GoalieClubGame{
		GameID: 3, Date: day(3), Lineup: true, Dressed: true, Start: Observation{Denominator: 1, Covered: true},
	}, g1Series.Games[2], "did not play")
	assert.Equal(t, GoalieClubGame{GameID: 5, Date: day(5), Lineup: true, Dressed: true}, g1Series.Games[4], "starter unknown")

	g4Series := s.Goalies[3]
	assert.Equal(t, int64(thirdClub), g4Series.TeamID, "traded: his new club's games only")
	require.Len(t, g4Series.Games, 1)
	assert.Equal(t, int64(7), g4Series.Games[0].GameID)
}

// stintInput is games 1-6 home against away and 7-8 third club against
// away. Away's g3 starts every game. g1 plays home's games 1-2, then is
// traded and only dresses for the third club's game 7; g2 joins away at
// game 5, where he dresses for the first time.
func stintInput() Input {
	in := Input{Season: testSeason, Cutoff: day(8)}
	for i := 1; i <= 8; i++ {
		g := fullGame(int64(i), i)
		if i > 6 {
			g.HomeTeamID = thirdClub
		}
		in.Games = append(in.Games, g)
	}
	yes, no := starter(true), starter(false)
	for i := int64(1); i <= 8; i++ {
		in.Goalies = append(in.Goalies, goalieRow(i, g3, awayClub, yes, 3600, 30))
		club := int64(homeClub)
		if i > 6 {
			club = thirdClub
		}
		in.Goalies = append(in.Goalies, goalieRow(i, g4, club, yes, 3600, 30))
	}
	in.Goalies = append(in.Goalies,
		goalieRow(1, g1, homeClub, no, 600, 6), goalieRow(2, g1, homeClub, no, 600, 6),
		goalieRow(7, g1, thirdClub, no, 0, 0),
		goalieRow(5, g2, awayClub, no, 0, 0), goalieRow(7, g2, awayClub, no, 1200, 10),
	)
	return in
}

func seriesOf(t *testing.T, s Series, player int64) GoalieSeries {
	t.Helper()
	i := slices.IndexFunc(s.Goalies, func(g GoalieSeries) bool { return g.PlayerID == player })
	require.GreaterOrEqual(t, i, 0, "no series for %d", player)
	return s.Goalies[i]
}

func gameIDs(games []GoalieClubGame) []int64 {
	var ids []int64
	for _, g := range games {
		ids = append(ids, g.GameID)
	}
	return ids
}

func TestExtractSeries_TradedGoalieWhoOnlyDressedBelongsToHisNewClub(t *testing.T) {
	s, err := ExtractSeries(stintInput())
	require.NoError(t, err)

	traded := seriesOf(t, s, g1)
	assert.Equal(t, int64(thirdClub), traded.TeamID)
	assert.Equal(t, []int64{7, 8}, gameIDs(traded.Games))
	assert.Equal(t, GoalieClubGame{
		GameID: 7, Date: day(7), Lineup: true, Dressed: true, Start: Observation{Denominator: 1, Covered: true},
	}, traded.Games[0])
	assert.Equal(t, GoalieClubGame{
		GameID: 8, Date: day(8), Lineup: true, Start: Observation{Denominator: 1, Covered: true},
	}, traded.Games[1], "not dressed")
}

func TestExtractSeries_GoalieSeriesStartsAtHisFirstGameWithTheClub(t *testing.T) {
	s, err := ExtractSeries(stintInput())
	require.NoError(t, err)
	assert.Equal(t, []int64{5, 6, 7, 8}, gameIDs(seriesOf(t, s, g2).Games),
		"away's games 1-4 were played before he joined")

	f, err := Extract(stintInput())
	require.NoError(t, err)
	season, ok := findGoalie(f, g2, playerfeature.WindowSeason)
	require.True(t, ok)
	assert.Equal(t, 4, season.ClubGames)
	assert.Equal(t, Metric{Status: StatusOK, Value: 0, Numerator: 0, Denominator: 4, CoveredGames: 4, Games: 4}, season.StartShare)
}

func TestExtractSeries_RefusesWhatExtractRefuses(t *testing.T) {
	in := skaterInput(2)
	in.Games = append(in.Games, in.Games[0])
	_, err := ExtractSeries(in)
	assert.EqualError(t, err, "game 1 listed twice")
}

func TestExtractSeries_ClubGameWithoutGoalieRowsHasNoLineup(t *testing.T) {
	in := goalieInput()
	in.Goalies = slices.DeleteFunc(in.Goalies, func(r GoalieGame) bool {
		return r.GameID == 4 && r.TeamID == awayClub // away's box score not imported
	})

	s, err := ExtractSeries(in)
	require.NoError(t, err)
	away := seriesOf(t, s, g3)
	assert.Equal(t, []int64{1, 2, 3, 4, 5, 6, 7}, gameIDs(away.Games))
	assert.Equal(t, GoalieClubGame{GameID: 4, Date: day(4)}, away.Games[3], "dressed unknown, no input covered")
	assert.True(t, away.Games[2].Lineup)
	assert.True(t, seriesOf(t, s, g1).Games[3].Lineup, "home's box score of game 4 is there")
}
