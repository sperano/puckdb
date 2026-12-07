package forecast

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSkaterOutcomeCopiesTheBoxScoreLine(t *testing.T) {
	got := skaterOutcome(SkaterGame{
		TOISeconds: 1200, Goals: 2, Assists: 1, PlusMinus: -1, PenaltyMinutes: 4, PowerPlayPoints: 1,
		ShotsOnGoal: 5, Hits: 3, BlockedShots: 2, FaceoffsWon: 9, FaceoffsLost: 6,
	})
	require.Equal(t, fxLine(map[lineStat]int32{
		lineGamesPlayed: 1, lineTOISeconds: 1200, lineGoals: 2, lineAssists: 1, linePoints: 3,
		linePlusMinus: -1, linePenaltyMinutes: 4, linePowerPlayPoints: 1, lineShotsOnGoal: 5,
		lineHits: 3, lineBlockedShots: 2, lineFaceoffsWon: 9, lineFaceoffsLost: 6,
	}), got)
}

func TestGoalieOutcomeCountsStartsReliefAndDressedBackups(t *testing.T) {
	tests := []struct {
		name string
		game GoalieGame
		want Line
	}{
		{
			"complete shutout",
			GoalieGame{Started: true, Won: true, TOISeconds: RegulationSeconds, ShotsAgainst: 20, Saves: 20},
			fxLine(map[lineStat]int32{
				lineGamesPlayed: 1, lineGamesStarted: 1, lineWins: 1, lineShutouts: 1,
				lineTOISeconds: RegulationSeconds, lineShotsAgainst: 20, lineSaves: 20,
			}),
		},
		{
			"start with a goal against",
			GoalieGame{Started: true, TOISeconds: RegulationSeconds, ShotsAgainst: 30, Saves: 29, GoalsAgainst: 1},
			fxLine(map[lineStat]int32{
				lineGamesPlayed: 1, lineGamesStarted: 1, lineTOISeconds: RegulationSeconds,
				lineShotsAgainst: 30, lineSaves: 29, lineGoalsAgainst: 1,
			}),
		},
		{
			"start pulled before the shutout minimum",
			GoalieGame{Started: true, TOISeconds: shutoutMinTOI - 1, ShotsAgainst: 10, Saves: 10},
			fxLine(map[lineStat]int32{
				lineGamesPlayed: 1, lineGamesStarted: 1, lineTOISeconds: shutoutMinTOI - 1,
				lineShotsAgainst: 10, lineSaves: 10,
			}),
		},
		{
			"start at exactly the shutout minimum",
			GoalieGame{Started: true, TOISeconds: shutoutMinTOI},
			fxLine(map[lineStat]int32{
				lineGamesPlayed: 1, lineGamesStarted: 1, lineShutouts: 1, lineTOISeconds: shutoutMinTOI,
			}),
		},
		{
			"relief appearance without a start is a game played, never a shutout",
			GoalieGame{TOISeconds: 600, ShotsAgainst: 5, Saves: 5},
			fxLine(map[lineStat]int32{lineGamesPlayed: 1, lineTOISeconds: 600, lineShotsAgainst: 5, lineSaves: 5}),
		},
		{
			"relief goalie credited with the win",
			GoalieGame{Won: true, TOISeconds: 1200, ShotsAgainst: 8, Saves: 8},
			fxLine(map[lineStat]int32{
				lineGamesPlayed: 1, lineWins: 1, lineTOISeconds: 1200, lineShotsAgainst: 8, lineSaves: 8,
			}),
		},
		{
			"dressed backup counts nothing",
			GoalieGame{},
			Line{},
		},
		{
			"start without ice time is a start but no game played",
			GoalieGame{Started: true},
			fxLine(map[lineStat]int32{lineGamesStarted: 1}),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, goalieOutcome(tc.game))
		})
	}
}

func TestWindowOutcomesSumsEachPlayersRows(t *testing.T) {
	c := fxHoldout()
	got, err := windowOutcomes(c)
	require.NoError(t, err)
	outcomes := got.players
	require.Len(t, outcomes, 7)
	require.Equal(t, fxLine(map[lineStat]int32{
		lineGamesPlayed: 2, lineGoals: 1, lineAssists: 3, linePoints: 4,
	}), outcomes[fxA1])
	require.Equal(t, fxLine(map[lineStat]int32{lineGamesPlayed: 1, lineGoals: 2, linePoints: 2}), outcomes[fxB1])
	require.Equal(t, fxLine(map[lineStat]int32{
		lineGamesPlayed: 1, lineGamesStarted: 1, lineWins: 1, lineTOISeconds: RegulationSeconds,
		lineShotsAgainst: 30, lineSaves: 28, lineGoalsAgainst: 2,
	}), outcomes[fxGoalieA])
	require.Equal(t, Line{}, outcomes[fxBackupA])
	require.Contains(t, outcomes, fxBackupA)
}

func TestWindowOutcomesIncludesBothWindowEnds(t *testing.T) {
	c := HoldoutCase{Input: Input{From: fxCutoff, Through: fxThrough}}
	c.Skaters = []SkaterGame{{PlayerID: 1, Date: fxCutoff, Goals: 1}, {PlayerID: 1, Date: fxThrough, Goals: 1}}
	outcomes, err := windowOutcomes(c)
	require.NoError(t, err)
	require.Equal(t, int32(2), outcomes.players[1][lineGoals])

	c.Skaters[1].Date = fxThrough.AddDate(0, 0, 1)
	_, err = windowOutcomes(c)
	require.ErrorIs(t, err, ErrWindow)
}

func TestWindowOutcomesSplitsATradedSkatersClubTotals(t *testing.T) {
	c := HoldoutCase{Input: Input{From: fxCutoff, Through: fxThrough}}
	c.Skaters = []SkaterGame{
		{PlayerID: 1, TeamID: 10, Date: fxCutoff, Goals: 1},
		{PlayerID: 1, TeamID: 20, Date: fxThrough, Goals: 2},
	}
	outcomes, err := windowOutcomes(c)
	require.NoError(t, err)
	require.Equal(t, int32(3), outcomes.players[1][lineGoals])
	require.Equal(t, map[clubPlayer]Line{
		{team: 10, player: 1}: fxLine(map[lineStat]int32{lineGamesPlayed: 1, lineGoals: 1, linePoints: 1}),
		{team: 20, player: 1}: fxLine(map[lineStat]int32{lineGamesPlayed: 1, lineGoals: 2, linePoints: 2}),
	}, outcomes.clubs)
}
