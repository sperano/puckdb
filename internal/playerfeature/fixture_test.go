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

// Per-game values richSeasonInput gives testSkater, distinct per column so
// a swapped or dropped sum changes the result.
const (
	richAssists      = 7
	richPlusMinus    = -1
	richPPGoals      = 2
	richPPPoints     = 3
	richHits         = 4
	richBlockedShots = 5
	richPIM          = 6
)

// Games of richSeasonInput with a special goalie line.
const (
	richShutoutGame = 2 // testGoalie stops every shot
	richOTLossGame  = 3 // backup loses in overtime
)

// richSeasonInput is seasonInput(n) (n >= 3) with every skater column set
// for testSkater, a testGoalie shutout in richShutoutGame, a backup
// overtime loss in richOTLossGame, and the backup relieving in the last
// game (not a starter, no decision).
func richSeasonInput(n int) Input {
	in := seasonInput(n)
	for i := range in.Skaters {
		r := &in.Skaters[i]
		if r.PlayerID != testSkater {
			continue
		}
		r.Assists = richAssists
		r.Points = r.Goals + richAssists
		r.PlusMinus, r.PowerPlayGoals, r.PowerPlayPoints = richPlusMinus, richPPGoals, richPPPoints
		r.Hits, r.BlockedShots, r.PenaltyMinutes = richHits, richBlockedShots, richPIM
	}
	for i := range in.Goalies {
		r := &in.Goalies[i]
		switch {
		case r.PlayerID == testGoalie && r.GameID == richShutoutGame:
			r.Saves, r.GoalsAgainst = r.ShotsAgainst, 0
		case r.PlayerID == backup && r.GameID == richOTLossGame:
			r.Decision = DecisionOvertimeLoss
		case r.PlayerID == backup && r.GameID == int64(n):
			r.Starter, r.Decision, r.TOISeconds = false, DecisionNone, fullGame/3
		}
	}
	return in
}
