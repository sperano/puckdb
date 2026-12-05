package playerfeature

import "time"

// Test fixture: a few games of a made-up season between clubs 1, 2 and 3.
const (
	testSeason  = 20242025
	homeClub    = int64(1)
	awayClub    = int64(2)
	otherClub   = int64(3)
	testSkater  = int64(8_000_001)
	otherSkater = int64(8_000_002)
	testGoalie  = int64(8_100_001)
	backup      = int64(8_100_002)
	fullGame    = 60 * 60
)

func day(d int) time.Time {
	return time.Date(2024, time.October, d, 0, 0, 0, 0, time.UTC)
}

func finalGame(id int64, d int) Game {
	return Game{ID: id, Date: day(d), State: GameFinal, HomeTeamID: homeClub, AwayTeamID: awayClub}
}

// boxScore returns complete box-score rows of a game: testSkater and
// testGoalie (starter, full game) for the home club, otherSkater and backup
// for the away club.
func boxScore(gameID int64, goals int) ([]SkaterGame, []GoalieGame) {
	return []SkaterGame{
		{GameID: gameID, PlayerID: testSkater, TeamID: homeClub, TOISeconds: 1200, Goals: goals, Points: goals, ShotsOnGoal: 3},
		{GameID: gameID, PlayerID: otherSkater, TeamID: awayClub, TOISeconds: 900, Assists: 1, Points: 1},
	}, []GoalieGame{
		{GameID: gameID, PlayerID: testGoalie, TeamID: homeClub, Starter: true, Decision: DecisionWin,
			TOISeconds: fullGame, ShotsAgainst: 30, Saves: 28, GoalsAgainst: 2},
		{GameID: gameID, PlayerID: backup, TeamID: awayClub, Starter: true, Decision: DecisionLoss,
			TOISeconds: fullGame, ShotsAgainst: 25, Saves: 22, GoalsAgainst: 3},
	}
}

// seasonInput is n final games with complete box scores, testSkater
// scoring i goals in game i (1-based), one game a day from October 1.
func seasonInput(n int) Input {
	in := Input{Season: testSeason, Cutoff: day(n)}
	for i := 1; i <= n; i++ {
		id := int64(i)
		in.Games = append(in.Games, finalGame(id, i))
		skaters, goalies := boxScore(id, i)
		in.Skaters = append(in.Skaters, skaters...)
		in.Goalies = append(in.Goalies, goalies...)
	}
	return in
}
