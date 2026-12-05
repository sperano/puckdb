package playerfeature

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func skaterLineOf(t *testing.T, f Features, player int64, w Window) SkaterLine {
	t.Helper()
	for _, l := range f.Skaters {
		if l.PlayerID == player && l.Window == w {
			return l
		}
	}
	t.Fatalf("no %s line for skater %d", w, player)
	return SkaterLine{}
}

func goalieLineOf(t *testing.T, f Features, player int64, w Window) GoalieLine {
	t.Helper()
	for _, l := range f.Goalies {
		if l.PlayerID == player && l.Window == w {
			return l
		}
	}
	t.Fatalf("no %s line for goalie %d", w, player)
	return GoalieLine{}
}

func TestComputeSumsEachWindowOverTheLatestGames(t *testing.T) {
	f, err := Compute(seasonInput(12))
	require.NoError(t, err)

	season := skaterLineOf(t, f, testSkater, WindowSeason)
	assert.Equal(t, 12, season.GamesPlayed)
	assert.Equal(t, 78, season.Goals) // 1+...+12
	assert.Equal(t, 12*1200, season.TOISeconds)
	assert.Equal(t, day(1), season.FirstGameDate)
	assert.Equal(t, day(12), season.LastGameDate)

	last5 := skaterLineOf(t, f, testSkater, WindowLast5)
	assert.Equal(t, 5, last5.GamesPlayed)
	assert.Equal(t, 8+9+10+11+12, last5.Goals)
	assert.Equal(t, 15, last5.ShotsOnGoal)
	assert.Equal(t, day(8), last5.FirstGameDate)

	last10 := skaterLineOf(t, f, testSkater, WindowLast10)
	assert.Equal(t, 10, last10.GamesPlayed)
	assert.Equal(t, 78-1-2, last10.Goals)
}

func TestComputeShortHistoryFillsEveryWindowWithTheGamesPlayed(t *testing.T) {
	f, err := Compute(seasonInput(3))
	require.NoError(t, err)

	for _, w := range Windows() {
		line := skaterLineOf(t, f, testSkater, w)
		assert.Equal(t, 3, line.GamesPlayed, w)
		assert.Equal(t, 6, line.Goals, w)
	}
	assert.Len(t, f.Skaters, 2*len(Windows()))
	assert.Equal(t, []Window{WindowSeason, WindowLast5, WindowLast10, WindowLast20},
		[]Window{f.Skaters[0].Window, f.Skaters[1].Window, f.Skaters[2].Window, f.Skaters[3].Window})
}

func TestComputeTakesTheClubOfTheLatestGame(t *testing.T) {
	in := seasonInput(6)
	in.Skaters[2*5].TeamID = otherClub // testSkater's sixth game, after a trade
	f, err := Compute(in)
	require.NoError(t, err)

	assert.Equal(t, otherClub, skaterLineOf(t, f, testSkater, WindowSeason).TeamID)
	assert.Equal(t, awayClub, skaterLineOf(t, f, otherSkater, WindowSeason).TeamID)
}

func TestComputeDoesNotDependOnInputOrder(t *testing.T) {
	in := seasonInput(25)
	want, err := Compute(in)
	require.NoError(t, err)

	shuffled := in
	shuffled.Games = slices.Clone(in.Games)
	shuffled.Skaters = slices.Clone(in.Skaters)
	shuffled.Goalies = slices.Clone(in.Goalies)
	slices.Reverse(shuffled.Games)
	slices.Reverse(shuffled.Skaters)
	// Goalies: odd positions first, then even ones.
	shuffled.Goalies = append(everyOther(shuffled.Goalies, 1), everyOther(shuffled.Goalies, 0)...)
	got, err := Compute(shuffled)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestComputeCountsOnlyFinalGames(t *testing.T) {
	in := seasonInput(4)
	in.Games[2].State = GameUnfinished // a live game with partial rows
	in.Games[3].State = GameCalledOff
	f, err := Compute(in)
	require.NoError(t, err)

	season := skaterLineOf(t, f, testSkater, WindowSeason)
	assert.Equal(t, 2, season.GamesPlayed)
	assert.Equal(t, 3, season.Goals)
	assert.Equal(t, Coverage{
		FinalGames: 2, CompleteGames: 2, UnfinishedGames: 1, LatestGameDate: day(2),
	}, f.Coverage)
}

func TestComputeCoverageSeparatesPartialAndMissingBoxScores(t *testing.T) {
	in := seasonInput(4)
	// Game 2: the away club's rows were never imported.
	in.Skaters = dropRows(in.Skaters, func(r SkaterGame) bool { return r.GameID == 2 && r.TeamID == awayClub })
	in.Goalies = dropRows(in.Goalies, func(r GoalieGame) bool { return r.GameID == 2 && r.TeamID == awayClub })
	// Game 3: skaters of both clubs, but no goalie row for the home club.
	in.Goalies = dropRows(in.Goalies, func(r GoalieGame) bool { return r.GameID == 3 && r.TeamID == homeClub })
	// Game 4: no box score at all.
	in.Skaters = dropRows(in.Skaters, func(r SkaterGame) bool { return r.GameID == 4 })
	in.Goalies = dropRows(in.Goalies, func(r GoalieGame) bool { return r.GameID == 4 })
	f, err := Compute(in)
	require.NoError(t, err)

	assert.Equal(t, Coverage{
		FinalGames: 4, CompleteGames: 1, PartialGames: 2, MissingGames: 1, LatestGameDate: day(4),
	}, f.Coverage)
	assert.False(t, f.Coverage.Complete())
	assert.Equal(t, 3, skaterLineOf(t, f, testSkater, WindowSeason).GamesPlayed)
	assert.Equal(t, 2, skaterLineOf(t, f, otherSkater, WindowSeason).GamesPlayed)
}

func TestComputeWithNoGamesHasNoLines(t *testing.T) {
	f, err := Compute(Input{Season: testSeason, Cutoff: day(1)})
	require.NoError(t, err)

	assert.Empty(t, f.Skaters)
	assert.Empty(t, f.Goalies)
	assert.Equal(t, Coverage{}, f.Coverage)
	assert.True(t, f.Coverage.LatestGameDate.IsZero())
}

func dropRows[R any](rows []R, drop func(R) bool) []R {
	kept := rows[:0:0]
	for _, r := range rows {
		if !drop(r) {
			kept = append(kept, r)
		}
	}
	return kept
}

func TestComputeGoalieAppearancesDecisionsAndShutouts(t *testing.T) {
	in := Input{Season: testSeason, Cutoff: day(5)}
	for i := int64(1); i <= 5; i++ {
		in.Games = append(in.Games, finalGame(i, int(i)))
	}
	in.Goalies = []GoalieGame{
		// Shutout: a starter's full game without a goal against.
		{GameID: 1, PlayerID: testGoalie, TeamID: homeClub, Starter: true, Decision: DecisionWin, TOISeconds: fullGame, ShotsAgainst: 20, Saves: 20},
		// The dressed backup who never played: not an appearance.
		{GameID: 1, PlayerID: backup, TeamID: homeClub},
		// Pulled before ShutoutMinTOISeconds without a goal against: no shutout.
		{GameID: 2, PlayerID: testGoalie, TeamID: homeClub, Starter: true, Decision: DecisionLoss, TOISeconds: ShutoutMinTOISeconds - 1, ShotsAgainst: 10, Saves: 10},
		// The reliever's clean game: not a start, not a shutout.
		{GameID: 3, PlayerID: testGoalie, TeamID: homeClub, Decision: DecisionOvertimeLoss, TOISeconds: 1500, ShotsAgainst: 12, Saves: 12},
		// The starter at exactly the threshold: a shutout.
		{GameID: 4, PlayerID: testGoalie, TeamID: homeClub, Starter: true, Decision: DecisionTie, TOISeconds: ShutoutMinTOISeconds, ShotsAgainst: 15, Saves: 15},
		{GameID: 5, PlayerID: testGoalie, TeamID: homeClub, Starter: true, Decision: DecisionWin, TOISeconds: fullGame, ShotsAgainst: 30, Saves: 27, GoalsAgainst: 3},
	}
	f, err := Compute(in)
	require.NoError(t, err)

	got := goalieLineOf(t, f, testGoalie, WindowSeason)
	assert.Equal(t, GoalieLine{
		PlayerID: testGoalie,
		Span: Span{Window: WindowSeason, TeamID: homeClub, GamesPlayed: 5,
			FirstGameDate: day(1), LastGameDate: day(5)},
		GamesStarted: 4, TOISeconds: 2*fullGame + ShutoutMinTOISeconds - 1 + 1500 + ShutoutMinTOISeconds,
		ShotsAgainst: 87, Saves: 84, GoalsAgainst: 3,
		Wins: 2, Losses: 1, OvertimeLosses: 1, Shutouts: 2,
	}, got)
	assert.Len(t, f.Goalies, len(Windows()), "the backup with no time on ice has no line")
}

func TestComputeRefusesInconsistentInput(t *testing.T) {
	tests := map[string]struct {
		edit func(*Input)
		want string
	}{
		"row of an unknown game": {
			func(in *Input) { in.Skaters[0].GameID = 99 }, "box-score row of unknown game 99",
		},
		"game listed twice": {
			func(in *Input) { in.Games = append(in.Games, in.Games[0]) }, "game 1 listed twice",
		},
		"game after the cutoff": {
			func(in *Input) { in.Cutoff = day(1) }, "game 2 dated 2024-10-02 after the cutoff 2024-10-01",
		},
		"skater listed twice": {
			func(in *Input) { in.Skaters = append(in.Skaters, in.Skaters[0]) },
			"player 8000001 listed twice in game 1",
		},
		"goalie listed twice": {
			func(in *Input) { in.Goalies = append(in.Goalies, in.Goalies[0]) },
			"player 8100001 listed twice in game 1",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			in := seasonInput(2)
			tt.edit(&in)
			_, err := Compute(in)
			require.EqualError(t, err, tt.want)
		})
	}
}

func TestComputeNormalizesTheCutoffToItsDate(t *testing.T) {
	in := seasonInput(2)
	in.Cutoff = day(2).Add(15 * time.Hour)
	f, err := Compute(in)
	require.NoError(t, err)
	assert.Equal(t, day(2), f.Cutoff)
}

func everyOther[R any](rows []R, start int) []R {
	var out []R
	for i := start; i < len(rows); i += 2 {
		out = append(out, rows[i])
	}
	return out
}

func TestComputeSumsEveryStatOfEachWindow(t *testing.T) {
	const games = 7
	f, err := Compute(richSeasonInput(games))
	require.NoError(t, err)

	tests := map[Window]int{WindowSeason: games, WindowLast5: 5}
	for w, n := range tests {
		goals := 0
		for g := games - n + 1; g <= games; g++ {
			goals += g
		}
		line := skaterLineOf(t, f, testSkater, w)
		assert.Equal(t, SkaterLine{
			Span: Span{Window: w, TeamID: homeClub, GamesPlayed: n,
				FirstGameDate: day(games - n + 1), LastGameDate: day(games)},
			PlayerID: testSkater, TOISeconds: n * 1200, Goals: goals,
			Assists: n * richAssists, Points: goals + n*richAssists, PlusMinus: n * richPlusMinus,
			ShotsOnGoal: n * 3, PowerPlayGoals: n * richPPGoals, PowerPlayPoints: n * richPPPoints,
			Hits: n * richHits, BlockedShots: n * richBlockedShots, PenaltyMinutes: n * richPIM,
		}, line, w)
		other := skaterLineOf(t, f, otherSkater, w)
		assert.Equal(t, n, other.Assists, w)
		assert.Equal(t, n, other.Points, w)
	}

	season := goalieLineOf(t, f, testGoalie, WindowSeason)
	assert.Equal(t, 1, season.Shutouts)
	assert.Equal(t, games, season.GamesStarted)
	assert.Equal(t, 2*(games-1), season.GoalsAgainst)
	relief := goalieLineOf(t, f, backup, WindowSeason)
	assert.Equal(t, games-1, relief.GamesStarted, "the relief appearance is not a start")
	assert.Equal(t, games, relief.GamesPlayed)
	assert.Equal(t, 1, relief.OvertimeLosses)
	assert.Equal(t, games-2, relief.Losses, "the overtime loss and the relief are not losses")
	assert.Equal(t, 0, relief.Shutouts)
}
