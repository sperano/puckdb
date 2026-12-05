package usagefeature

import (
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
)

const (
	testSeason                    = 20252026
	homeClub, awayClub, thirdClub = 1, 2, 3
	s1, s2, s3                    = 101, 102, 103
	g1, g2, g3, g4, g5, g6        = 201, 202, 203, 204, 205, 206

	// Per full game of s1: box score, shift chart and play by play.
	s1TOI, s1Shots, s1PPP              = 1200, 3, 1
	s1Even, s1PowerPlay, s1ShortHanded = 900, 240, 30
	clubEven, clubPP, clubSH           = 2400, 300, 60
	s1Attempts                         = 5
	s1WithS2, s1WithS3                 = 600, 300
)

func day(n int) time.Time {
	return time.Date(2025, time.October, n, 0, 0, 0, 0, time.UTC)
}

// fullGame is a final home-vs-away game with every input imported.
func fullGame(id int64, d int) Game {
	return Game{
		Game: playerfeature.Game{
			ID: id, Date: day(d), State: playerfeature.GameFinal, HomeTeamID: homeClub, AwayTeamID: awayClub,
		},
		ShiftChart: true, PlayByPlay: true, Logs: LogsImported,
	}
}

// addS1 adds s1's rows of one game on club: box score, shift chart lines
// (with the club's), even-strength pairs with s2 and s3, shot attempts.
func addS1(in *Input, gameID, club int64) {
	in.Skaters = append(in.Skaters, SkaterGame{
		GameID: gameID, PlayerID: s1, TeamID: club, TOISeconds: s1TOI, ShotsOnGoal: s1Shots, PowerPlayPoints: s1PPP,
	})
	in.SkaterStrength = append(in.SkaterStrength, SkaterStrength{
		GameID: gameID, PlayerID: s1, TeamID: club,
		StrengthTOI: StrengthTOI{Even: s1Even, PowerPlay: s1PowerPlay, ShortHanded: s1ShortHanded},
	})
	in.ClubStrength = append(in.ClubStrength, ClubStrength{
		GameID: gameID, TeamID: club, StrengthTOI: StrengthTOI{Even: clubEven, PowerPlay: clubPP, ShortHanded: clubSH},
	})
	in.Pairs = append(in.Pairs,
		Pair{GameID: gameID, PlayerID: s1, TeammateID: s2, SharedSeconds: s1WithS2},
		Pair{GameID: gameID, PlayerID: s1, TeammateID: s3, SharedSeconds: s1WithS3},
	)
	in.ShotAttempts = append(in.ShotAttempts, ShotAttempts{GameID: gameID, PlayerID: s1, Attempts: s1Attempts})
}

// skaterInput is n full games of s1 on the home club, game i on day i.
func skaterInput(n int) Input {
	in := Input{Season: testSeason, Cutoff: day(n)}
	for i := 1; i <= n; i++ {
		in.Games = append(in.Games, fullGame(int64(i), i))
		addS1(&in, int64(i), homeClub)
	}
	return in
}

func starter(b bool) *bool { return &b }

func goalieRow(game, player, club int64, start *bool, toi, shotsAgainst int) GoalieGame {
	return GoalieGame{GameID: game, PlayerID: player, TeamID: club, Starter: start, TOISeconds: toi, ShotsAgainst: shotsAgainst}
}

// goalieInput is games 1-6 home (g1, g2) against away (g3, g5), and game 7
// third club (g4, traded from home) against away. Home's game 5 box score
// does not say whether g1 started; g6 is dressed once and never plays.
func goalieInput() Input {
	in := Input{Season: testSeason, Cutoff: day(7)}
	for i := 1; i <= 6; i++ {
		in.Games = append(in.Games, fullGame(int64(i), i))
	}
	g7 := fullGame(7, 7)
	g7.HomeTeamID = thirdClub
	in.Games = append(in.Games, g7)
	yes, no := starter(true), starter(false)
	in.Goalies = []GoalieGame{
		goalieRow(1, g1, homeClub, yes, 3600, 30), goalieRow(1, g2, homeClub, no, 0, 0),
		goalieRow(2, g1, homeClub, yes, 3600, 30), goalieRow(2, g2, homeClub, no, 0, 0),
		goalieRow(2, g4, homeClub, no, 300, 4),
		goalieRow(3, g1, homeClub, no, 0, 0), goalieRow(3, g2, homeClub, yes, 3600, 35),
		goalieRow(4, g1, homeClub, yes, 3600, 30), goalieRow(4, g2, homeClub, no, 0, 0),
		goalieRow(5, g1, homeClub, nil, 0, 0), goalieRow(5, g2, homeClub, yes, 3600, 28),
		goalieRow(6, g1, homeClub, yes, 3000, 25), goalieRow(6, g2, homeClub, no, 600, 5),
		goalieRow(7, g4, thirdClub, yes, 3600, 33),
		goalieRow(2, g6, awayClub, no, 0, 0),
	}
	for i := int64(1); i <= 7; i++ {
		in.Goalies = append(in.Goalies, goalieRow(i, g3, awayClub, yes, 3600, 31))
		relief := 0
		if i == 1 {
			relief = 600
		}
		in.Goalies = append(in.Goalies, goalieRow(i, g5, awayClub, no, relief, relief/100))
	}
	return in
}

func findSkater(f Features, player int64, w playerfeature.Window) (SkaterUsage, bool) {
	i := slices.IndexFunc(f.Skaters, func(u SkaterUsage) bool { return u.PlayerID == player && u.Window == w })
	if i < 0 {
		return SkaterUsage{}, false
	}
	return f.Skaters[i], true
}

func findGoalie(f Features, player int64, w playerfeature.Window) (GoalieUsage, bool) {
	i := slices.IndexFunc(f.Goalies, func(u GoalieUsage) bool { return u.PlayerID == player && u.Window == w })
	if i < 0 {
		return GoalieUsage{}, false
	}
	return f.Goalies[i], true
}
