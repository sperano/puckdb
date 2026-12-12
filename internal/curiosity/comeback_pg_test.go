package curiosity

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComebacksFromTheDatabase(t *testing.T) {
	f := newFixture(t)
	f.season(fixSeason)
	// Game 0: BBB (away) leads 3-0 after 2nd 10:00, AAA wins 4-3 in OT.
	f.game(fixGame{id: gameID(0), season: fixSeason, date: day(0), home: teamA, away: teamB,
		homeScore: 4, awayScore: 3, decision: DecisionOvertime})
	for _, e := range []struct {
		period int
		clock  string
		team   int64
	}{{1, "05:00", teamB}, {2, "01:00", teamB}, {2, "10:00", teamB}, {3, "01:00", teamA},
		{3, "05:00", teamA}, {3, "19:00", teamA}, {4, "02:00", teamA}} {
		f.goal(gameID(0), e.period, e.clock, e.team)
	}
	// Game 1: a 3-0 AAA win whose play by play lists only two goals.
	f.game(fixGame{id: gameID(1), season: fixSeason, date: day(1), home: teamA, away: teamB, homeScore: 3})
	f.goal(gameID(1), 1, "01:00", teamA)
	f.goal(gameID(1), 1, "02:00", teamA)
	// Game 2: no play by play; game 3: CCC v BBB, outside a team filter;
	// game 4: not final.
	f.game(fixGame{id: gameID(2), season: fixSeason, date: day(2), home: teamA, away: teamB, homeScore: 1})
	f.game(fixGame{id: gameID(3), season: fixSeason, date: day(3), home: teamC, away: teamB, homeScore: 1})
	f.event(gameID(3), 1, "01:00", "faceoff", teamC, 0, 1)
	f.game(fixGame{id: gameID(4), season: fixSeason, date: day(4), home: teamA, away: teamB, state: "FUT"})
	store := NewPGStore(f.pool)

	got, err := store.Comebacks(context.Background(), ComebackQuery{Scope: scope2324(), MinDeficit: 3, TeamID: teamA})
	require.NoError(t, err)

	require.Len(t, got.Comebacks, 1)
	assert.Equal(t, Comeback{
		Rank: 1, GameID: gameID(0), Date: day(0), Season: fixSeason, TeamID: teamA, Team: "AAA",
		OpponentID: teamB, Opponent: "BBB", Deficit: 3, DeficitPeriod: 2, DeficitClock: "10:00",
		Result: ResultWin, Decision: DecisionOvertime, TeamScore: 4, OpponentScore: 3, deficitSeconds: 600,
	}, got.Comebacks[0])
	assert.Equal(t, Coverage{
		Cutoff: day(2), FinalGames: 3, EligibleGames: 1,
		Excluded: []Exclusion{{Reason: ExcludedGoalsIncomplete, Games: 1}, {Reason: ExcludedNoPlayByPlay, Games: 1}},
	}, got.Coverage)

	all, err := store.Comebacks(context.Background(), ComebackQuery{Scope: scope2324(), MinDeficit: 1})
	require.NoError(t, err)
	assert.Equal(t, 4, all.Coverage.FinalGames, "without a team filter, game 3 counts")
	assert.Equal(t, []Exclusion{{Reason: ExcludedGoalsIncomplete, Games: 2}, {Reason: ExcludedNoPlayByPlay, Games: 1}},
		all.Coverage.Excluded, "game 3 is 1-0 but its play by play has no goal")
}

func TestComebacksRefuseAnInvalidQuery(t *testing.T) {
	_, err := NewPGStore(nil).Comebacks(context.Background(), ComebackQuery{Scope: scope2324()})
	assert.ErrorIs(t, err, ErrInvalidQuery)
}

func TestComebacksIgnoreShootoutGoalEvents(t *testing.T) {
	f := newFixture(t)
	f.season(fixSeason)
	// AAA (home) leads 2-0, BBB ties 2-2 and wins the shootout: the stored
	// score is 2-3, and the shootout goal event is not a timed goal.
	f.game(fixGame{id: gameID(0), season: fixSeason, date: day(0), home: teamA, away: teamB,
		homeScore: 2, awayScore: 3, decision: DecisionShootout})
	f.goal(gameID(0), 1, "01:01", teamA)
	f.goal(gameID(0), 1, "01:02", teamA)
	f.goal(gameID(0), 2, "01:00", teamB)
	f.goal(gameID(0), 3, "01:00", teamB)
	f.goal(gameID(0), fixShootoutPeriod, "00:00", teamB)
	store := NewPGStore(f.pool)

	got, err := store.Comebacks(context.Background(), ComebackQuery{Scope: scope2324(), MinDeficit: 2})
	require.NoError(t, err)

	assert.Equal(t, Coverage{Cutoff: day(0), FinalGames: 1, EligibleGames: 1}, got.Coverage)
	require.Len(t, got.Comebacks, 1)
	c := got.Comebacks[0]
	assert.Equal(t, []any{teamB, 2, ResultWin, DecisionShootout, 3, 2},
		[]any{c.TeamID, c.Deficit, c.Result, c.Decision, c.TeamScore, c.OpponentScore})
}
