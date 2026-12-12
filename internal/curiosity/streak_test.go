package curiosity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	skaterP = int64(100)
	skaterQ = int64(200)
)

// clubSchedule gives teamA a final game per day 0..n-1, each with a box
// score unless listed in missing.
func clubSchedule(n int, missing ...int) []clubGame {
	games := make([]clubGame, n)
	for i := range games {
		games[i] = clubGame{GameID: gameID(i), Date: day(i), TeamID: teamA, HasBoxScore: true}
	}
	for _, i := range missing {
		games[i].HasBoxScore = false
	}
	return games
}

// pointsRow is player's row of game n with the given goals and assists.
func pointsRow(player int64, n, goals, assists int) skaterRow {
	return skaterRow{
		PlayerID: player, GameID: gameID(n), Date: day(n), TeamID: teamA, Position: "C",
		Goals: goals, Assists: assists, Points: goals + assists,
	}
}

func streaksOf(streaks []PlayerStreak, kind StreakKind) []PlayerStreak {
	var out []PlayerStreak
	for _, s := range streaks {
		if s.Kind == kind {
			out = append(out, s)
		}
	}
	return out
}

func TestPlayerStreakContinuesAroundAMissedGame(t *testing.T) {
	// P scores in games 0, 1, 3, 4 and misses game 2 (no row): one 4-game
	// point streak. Game 5 is pointless.
	in := streakInput{Season: fixSeason, GameType: RegularSeason, ClubGames: clubSchedule(6), Rows: []skaterRow{
		pointsRow(skaterP, 4, 0, 1), pointsRow(skaterP, 0, 1, 0), pointsRow(skaterP, 1, 0, 2),
		pointsRow(skaterP, 3, 1, 1), pointsRow(skaterP, 5, 0, 0),
	}}

	got := streaksOf(computePlayerStreaks(in), StreakPoints)

	require.Len(t, got, 1)
	assert.Equal(t, PlayerStreak{
		Season: fixSeason, GameType: RegularSeason, Kind: StreakPoints, PlayerID: skaterP, Position: "C",
		StartGameID: gameID(0), EndGameID: gameID(4), StartDate: day(0), EndDate: day(4), Games: 4, StatTotal: 6,
		TeamIDs: []int64{teamA},
	}, got[0])
	goals := streaksOf(computePlayerStreaks(in), StreakGoals)
	assert.Empty(t, goals, "goals in games 0 and 3 are separated by a goalless game 1")
}

func TestPlayerStreakAcrossAGameWithoutBoxScoreIsCensored(t *testing.T) {
	// Game 2 has no box score at all: P may have played it.
	in := streakInput{Season: fixSeason, GameType: RegularSeason, ClubGames: clubSchedule(5, 2), Rows: []skaterRow{
		pointsRow(skaterP, 0, 1, 0), pointsRow(skaterP, 1, 1, 0), pointsRow(skaterP, 3, 1, 0),
		pointsRow(skaterP, 4, 0, 0),
		// Q's streak ends at game 1, but the missing game 2 is next to it.
		pointsRow(skaterQ, 0, 1, 0), pointsRow(skaterQ, 1, 1, 0),
	}}

	got := streaksOf(computePlayerStreaks(in), StreakGoals)

	require.Len(t, got, 2)
	assert.True(t, got[0].Censored, "P's streak spans game 2")
	assert.Equal(t, 3, got[0].Games)
	assert.True(t, got[1].Censored, "Q's streak is followed by game 2")
}

func TestPlayerStreakAtTheCutoffIsActiveOnlyInAnOpenSeason(t *testing.T) {
	rows := []skaterRow{pointsRow(skaterP, 0, 0, 0), pointsRow(skaterP, 1, 1, 0), pointsRow(skaterP, 2, 1, 0)}
	in := streakInput{Season: fixSeason, GameType: RegularSeason, ClubGames: clubSchedule(3), Rows: rows}

	closed := streaksOf(computePlayerStreaks(in), StreakGoals)
	in.SeasonOpen = true
	open := streaksOf(computePlayerStreaks(in), StreakGoals)

	require.Len(t, closed, 1)
	assert.False(t, closed[0].Active)
	require.Len(t, open, 1)
	assert.True(t, open[0].Active)
	assert.False(t, open[0].Censored)
}

func TestPlayerStreakFollowsATradedPlayer(t *testing.T) {
	games := append(clubSchedule(2), clubGame{GameID: gameID(2), Date: day(2), TeamID: teamB, HasBoxScore: true})
	traded := pointsRow(skaterP, 2, 1, 0)
	traded.TeamID = teamB
	in := streakInput{Season: fixSeason, GameType: RegularSeason, ClubGames: games, Rows: []skaterRow{
		pointsRow(skaterP, 0, 1, 0), pointsRow(skaterP, 1, 1, 0), traded,
	}}

	got := streaksOf(computePlayerStreaks(in), StreakGoals)

	require.Len(t, got, 1)
	assert.Equal(t, 3, got[0].Games)
	assert.Equal(t, []int64{teamA, teamB}, got[0].TeamIDs)
}

func TestPlayerStreakShorterThanTheMinimumIsNotStored(t *testing.T) {
	in := streakInput{Season: fixSeason, GameType: RegularSeason, ClubGames: clubSchedule(2), Rows: []skaterRow{
		pointsRow(skaterP, 0, 1, 0), pointsRow(skaterP, 1, 0, 0),
	}}

	assert.Empty(t, computePlayerStreaks(in))
}

func TestDescribeBuildCountsAGameMissingOneClubsBoxScore(t *testing.T) {
	in := streakInput{ClubGames: []clubGame{
		{GameID: gameID(0), Date: day(0), TeamID: teamA, HasBoxScore: true},
		{GameID: gameID(0), Date: day(0), TeamID: teamB, HasBoxScore: true},
		{GameID: gameID(1), Date: day(1), TeamID: teamA, HasBoxScore: true},
		{GameID: gameID(1), Date: day(1), TeamID: teamB, HasBoxScore: false},
		{GameID: gameID(2), Date: day(2), TeamID: teamA, HasBoxScore: false},
		{GameID: gameID(2), Date: day(2), TeamID: teamB, HasBoxScore: false},
	}}
	var b StreakBuild

	describeBuild(&b, in)

	assert.Equal(t, 3, b.FinalGames)
	assert.Equal(t, 2, b.GamesWithoutBoxScore, "game 1 lacks one club's box score, game 2 both")
	assert.Equal(t, day(2), b.Cutoff)
}
