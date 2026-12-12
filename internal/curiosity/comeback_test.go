package curiosity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var cbDate = time.Date(2023, time.November, 1, 0, 0, 0, 0, time.UTC)

// cbGame builds a game AAA (home) vs BBB with goals given as
// "period clock team" triples.
func cbGame(id int64, season int, date time.Time, decision Decision, homeScore, awayScore int, goals ...goalEvent) comebackGame {
	return comebackGame{
		ID: id, Season: season, Date: date, Decision: decision, HasPlayByPlay: true,
		Home:  comebackSide{TeamID: teamA, Abbrev: "AAA", Score: homeScore},
		Away:  comebackSide{TeamID: teamB, Abbrev: "BBB", Score: awayScore},
		Goals: goals,
	}
}

func g(period int, clock string, team int64, sortOrder int) goalEvent {
	return goalEvent{Period: period, Clock: clock, TeamID: team, SortOrder: sortOrder, EventID: int64(sortOrder)}
}

func cbQuery(minDeficit int) ComebackQuery {
	return ComebackQuery{Scope: Scope{GameType: RegularSeason, FromSeason: fixSeason, ToSeason: fixSeason}, MinDeficit: minDeficit}
}

func mustNormalize(t *testing.T, q ComebackQuery) ComebackQuery {
	t.Helper()
	q, err := q.normalize()
	require.NoError(t, err)
	return q
}

func TestComebackFromThreeDownWonInAShootout(t *testing.T) {
	// BBB leads 3-0 (the third goal at 2nd 05:00), AAA ties 3-3 and wins
	// the shootout: final 4-3, the shootout goal not in the play by play.
	game := cbGame(1, fixSeason, cbDate, DecisionShootout, 4, 3,
		g(1, "02:00", teamB, 1), g(1, "10:00", teamB, 2), g(2, "05:00", teamB, 3),
		g(3, "01:00", teamA, 4), g(3, "02:00", teamA, 5), g(3, "19:00", teamA, 6))

	got := findComebacks(mustNormalize(t, cbQuery(3)), []comebackGame{game})

	require.Len(t, got.Comebacks, 1)
	assert.Equal(t, Comeback{
		Rank: 1, GameID: 1, Date: cbDate, Season: fixSeason, TeamID: teamA, Team: "AAA", OpponentID: teamB,
		Opponent: "BBB", Deficit: 3, DeficitPeriod: 2, DeficitClock: "05:00", Result: ResultWin,
		Decision: DecisionShootout, TeamScore: 4, OpponentScore: 3, deficitSeconds: 300,
	}, got.Comebacks[0])
	assert.Equal(t, Coverage{Cutoff: cbDate, FinalGames: 1, EligibleGames: 1}, got.Coverage)
	assert.Equal(t, ComebacksVersion, got.Version)
}

func TestComebackGoalsOutOfFeedOrderAreSortedByClock(t *testing.T) {
	// The feed lists the tying goal first; in clock order BBB led 2-0.
	game := cbGame(1, fixSeason, cbDate, DecisionRegulation, 3, 2,
		g(3, "15:00", teamA, 9), g(1, "01:00", teamB, 1), g(1, "02:00", teamB, 2),
		g(2, "01:00", teamA, 3), g(3, "18:00", teamA, 10))

	got := findComebacks(mustNormalize(t, cbQuery(2)), []comebackGame{game})

	require.Len(t, got.Comebacks, 1)
	assert.Equal(t, 2, got.Comebacks[0].Deficit)
	assert.Equal(t, "02:00", got.Comebacks[0].DeficitClock)
}

func TestComebackExcludesGamesThatCannotBeRead(t *testing.T) {
	missingGoal := cbGame(1, fixSeason, cbDate, DecisionRegulation, 4, 3,
		g(1, "01:00", teamB, 1), g(1, "02:00", teamB, 2), g(1, "03:00", teamB, 3),
		g(2, "01:00", teamA, 4), g(2, "02:00", teamA, 5), g(3, "01:00", teamA, 6))
	badClock := cbGame(2, fixSeason, cbDate, DecisionRegulation, 1, 0, g(1, "1:00", teamA, 1))
	noTeam := cbGame(3, fixSeason, cbDate, DecisionRegulation, 1, 0, g(1, "01:00", 0, 1))
	noPBP := cbGame(4, fixPrevSeason, cbDate.AddDate(0, 0, 1), DecisionRegulation, 0, 0)
	noPBP.HasPlayByPlay = false

	got := findComebacks(mustNormalize(t, cbQuery(1)), []comebackGame{missingGoal, badClock, noTeam, noPBP})

	assert.Empty(t, got.Comebacks, "the 4-3 game lacks a goal event and is not measured")
	assert.Equal(t, Coverage{
		Cutoff: cbDate.AddDate(0, 0, 1), FinalGames: 4, EligibleGames: 0,
		Excluded: []Exclusion{
			{Reason: ExcludedClockInvalid, Games: 1}, {Reason: ExcludedGoalsIncomplete, Games: 2},
			{Reason: ExcludedNoPlayByPlay, Games: 1},
		},
		UnsupportedSeasons: []int{fixPrevSeason, fixSeason},
	}, got.Coverage)
}

func TestComebackRanksTiesByDeficitMoment(t *testing.T) {
	// Three 2-goal comebacks: two first trailing by 2 at 1st 05:00 (a tie,
	// the earlier date listed first), one at 2nd 01:00.
	day2 := cbDate.AddDate(0, 0, 1)
	comeback := func(id int64, date time.Time, period int, clock string) comebackGame {
		return cbGame(id, fixSeason, date, DecisionRegulation, 3, 2,
			g(1, "01:00", teamB, 1), g(period, clock, teamB, 2),
			g(3, "01:00", teamA, 3), g(3, "02:00", teamA, 4), g(3, "03:00", teamA, 5))
	}
	games := []comebackGame{
		comeback(3, cbDate, 2, "01:00"), comeback(2, day2, 1, "05:00"), comeback(1, cbDate, 1, "05:00"),
	}
	q := cbQuery(2)
	q.Limit = 1

	got := findComebacks(mustNormalize(t, q), games)

	require.Len(t, got.Comebacks, 1)
	assert.Equal(t, int64(1), got.Comebacks[0].GameID)
	assert.Equal(t, Page{Total: 3, MoreAtLastRank: 1}, got.Page, "game 2 shares rank 1 and is counted")
}

func TestComebackEnteringPeriod(t *testing.T) {
	// BBB led 2-0 after the first, 2-1 after the second; AAA won 3-2.
	game := cbGame(1, fixSeason, cbDate, DecisionRegulation, 3, 2,
		g(1, "01:00", teamB, 1), g(1, "02:00", teamB, 2), g(2, "01:00", teamA, 3),
		g(3, "01:00", teamA, 4), g(3, "02:00", teamA, 5))
	q := cbQuery(2)
	q.EnteringPeriod = 3

	assert.Empty(t, findComebacks(mustNormalize(t, q), []comebackGame{game}).Comebacks, "trailed by 1 entering the 3rd")

	q.EnteringPeriod = 2
	got := findComebacks(mustNormalize(t, q), []comebackGame{game})
	require.Len(t, got.Comebacks, 1)
	assert.Equal(t, 1, got.Comebacks[0].DeficitPeriod)
	assert.Empty(t, got.Comebacks[0].DeficitClock)
}

func TestComebackPointOutcomeFollowsTheSeasonsRules(t *testing.T) {
	// AAA trailed 0-2 and lost 2-3 in overtime.
	otLoss := func(id int64, season int) comebackGame {
		return cbGame(id, season, cbDate, DecisionOvertime, 2, 3,
			g(1, "01:00", teamB, 1), g(1, "02:00", teamB, 2), g(2, "01:00", teamA, 3),
			g(3, "01:00", teamA, 4), g(4, "01:00", teamB, 5))
	}
	q := cbQuery(2)
	q.FromSeason = fixOldSeason
	q.Outcome = ComebackPoint

	got := findComebacks(mustNormalize(t, q), []comebackGame{otLoss(1, fixOldSeason), otLoss(2, fixSeason)})

	require.Len(t, got.Comebacks, 1, "a 1995-96 overtime loss earns no point")
	assert.Equal(t, int64(2), got.Comebacks[0].GameID)
	assert.Equal(t, ResultLoss, got.Comebacks[0].Result)

	q.Outcome = ComebackWin
	assert.Empty(t, findComebacks(mustNormalize(t, q), []comebackGame{otLoss(2, fixSeason)}).Comebacks)
}

func TestComebackTeamFilterKeepsOneSide(t *testing.T) {
	game := cbGame(1, fixSeason, cbDate, DecisionRegulation, 2, 1,
		g(1, "01:00", teamB, 1), g(2, "01:00", teamA, 2), g(3, "01:00", teamA, 3))
	q := cbQuery(1)
	q.TeamID = teamB

	assert.Empty(t, findComebacks(mustNormalize(t, q), []comebackGame{game}).Comebacks)
}

func TestComebackQueryValidation(t *testing.T) {
	valid := cbQuery(3)
	for name, mutate := range map[string]func(*ComebackQuery){
		"deficit zero":      func(q *ComebackQuery) { q.MinDeficit = 0 },
		"deficit too large": func(q *ComebackQuery) { q.MinDeficit = MaxComebackDeficit + 1 },
		"entering period 1": func(q *ComebackQuery) { q.EnteringPeriod = 1 },
		"entering period 5": func(q *ComebackQuery) { q.EnteringPeriod = 5 },
		"unknown outcome":   func(q *ComebackQuery) { q.Outcome = "tie" },
		"limit too large":   func(q *ComebackQuery) { q.Limit = MaxLimit + 1 },
		"unknown game type": func(q *ComebackQuery) { q.GameType = "preseason" },
	} {
		t.Run(name, func(t *testing.T) {
			q := valid
			mutate(&q)
			_, err := q.normalize()
			assert.ErrorIs(t, err, ErrInvalidQuery)
		})
	}
	q := mustNormalize(t, valid)
	assert.Equal(t, ComebackWin, q.Outcome)
	assert.Equal(t, DefaultLimit, q.Limit)
}
