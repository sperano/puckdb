package curiosity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tsGame is game n of season, AAA home against BBB.
func tsGame(season, n, homeScore, awayScore int, decision Decision) scopeGame {
	date := time.Date(season/seasonIDYears, time.November, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
	return scopeGame{
		ID: int64(season)*1000 + int64(n), Season: season, Date: date, Decision: decision,
		Home: gameSide{TeamID: teamA, Abbrev: "AAA", Score: homeScore},
		Away: gameSide{TeamID: teamB, Abbrev: "BBB", Score: awayScore},
	}
}

func tsQuery(kind TeamStreakKind, from, to int) TeamStreakQuery {
	q, err := TeamStreakQuery{Scope: Scope{GameType: RegularSeason, FromSeason: from, ToSeason: to}, Kind: kind}.normalize()
	if err != nil {
		panic(err)
	}
	return q
}

func teamStreaksOf(a TeamStreakAnswer, team int64) []TeamStreak {
	var out []TeamStreak
	for _, s := range a.Streaks {
		if s.TeamID == team {
			out = append(out, s)
		}
	}
	return out
}

func TestTeamPointStreakOvertimeLossDependsOnTheEra(t *testing.T) {
	// AAA: win, overtime loss, win, in 1995-96 and again in 2023-24.
	games := func(season int) []scopeGame {
		return []scopeGame{
			tsGame(season, 0, 3, 1, DecisionRegulation), tsGame(season, 1, 2, 3, DecisionOvertime),
			tsGame(season, 2, 4, 0, DecisionRegulation),
		}
	}
	all := append(games(fixOldSeason), games(fixSeason)...)

	got := teamStreaksOf(findTeamStreaks(tsQuery(TeamStreakPoints, fixOldSeason, fixSeason), all, nil), teamA)

	require.Len(t, got, 3)
	assert.Equal(t, fixSeason, got[0].Season, "the 2023-24 overtime loss extends the streak")
	assert.Equal(t, 3, got[0].Games)
	assert.Equal(t, []int{1, 1}, []int{got[1].Games, got[2].Games}, "the 1995-96 one ends it")
	assert.Equal(t, got[1].Rank, got[2].Rank)
	assert.True(t, got[1].StartDate.Before(got[2].StartDate))
}

func TestTeamStreakKinds(t *testing.T) {
	games := []scopeGame{
		tsGame(fixSeason, 0, 1, 2, DecisionRegulation), // AAA regulation loss
		tsGame(fixSeason, 1, 2, 2, DecisionOvertime),   // tie
		tsGame(fixSeason, 2, 2, 3, DecisionShootout),   // AAA shootout loss
		tsGame(fixSeason, 3, 0, 1, DecisionRegulation), // AAA regulation loss
	}
	for kind, want := range map[TeamStreakKind][]int{
		TeamStreakWins:             nil,
		TeamStreakWinless:          {4},
		TeamStreakRegulationLosses: {1, 1},
		TeamStreakPoints:           {2},
	} {
		got := teamStreaksOf(findTeamStreaks(tsQuery(kind, fixSeason, fixSeason), games, nil), teamA)
		var lengths []int
		for _, s := range got {
			lengths = append(lengths, s.Games)
		}
		assert.Equal(t, want, lengths, kind)
	}
}

func TestTeamStreakActiveOnlyWhenAsked(t *testing.T) {
	games := []scopeGame{tsGame(fixSeason, 0, 1, 0, DecisionRegulation), tsGame(fixSeason, 1, 1, 0, DecisionRegulation)}
	open := map[int]bool{fixSeason: true}

	left := findTeamStreaks(tsQuery(TeamStreakWins, fixSeason, fixSeason), games, open)
	q := tsQuery(TeamStreakWins, fixSeason, fixSeason)
	q.IncludeActive = true
	listed := findTeamStreaks(q, games, open)

	assert.Empty(t, teamStreaksOf(left, teamA))
	assert.Equal(t, 1, left.ActiveLeftOut)
	require.Len(t, teamStreaksOf(listed, teamA), 1)
	assert.True(t, listed.Streaks[0].Active)
	assert.Equal(t, 2, listed.Coverage.EligibleGames)
}

func TestTeamStreakQueryValidation(t *testing.T) {
	_, err := TeamStreakQuery{Scope: Scope{GameType: RegularSeason, FromSeason: fixSeason, ToSeason: fixSeason},
		Kind: "ties"}.normalize()
	assert.ErrorIs(t, err, ErrInvalidQuery)
}
