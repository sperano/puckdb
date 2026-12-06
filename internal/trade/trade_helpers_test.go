package trade

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
)

const (
	testLeagueKey = "465.l.1001"
	teamA         = 10
	teamB         = 20
)

func day(month time.Month, d int) time.Time {
	return time.Date(2026, month, d, 0, 0, 0, 0, time.UTC)
}

// morning is 08:00 PT on Monday Dec 7, before any game.
var morning = time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)

// testSnapshot is a category league with 8 starting seats, 2 bench seats
// and 1 IR seat, a 2-day league vote on trades and no can't-cut list.
func testSnapshot() draft.RulesSnapshot {
	return draft.RulesSnapshot{
		Source: draft.SourceYahooAPI, Hash: "rules-hash",
		Rules: draft.Rules{
			LeagueKey: testLeagueKey, LeagueID: 1001, Season: 2026, ScoringType: "head",
			Categories: []draft.StatCategory{
				{StatID: 1, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: 2, Abbr: "A", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
			},
			RosterSlots: []draft.RosterSlot{
				{Position: "C", Count: 2, Starting: true}, {Position: "LW", Count: 1, Starting: true},
				{Position: "RW", Count: 1, Starting: true}, {Position: "D", Count: 2, Starting: true},
				{Position: "Util", Count: 1, Starting: true}, {Position: "G", Count: 1, Starting: true},
				{Position: "BN", Count: 2}, {Position: "IR", Count: 1},
			},
			Settings: map[string]string{
				"waiver_time": "2", "waiver_type": "R", "waiver_rule": "continuous", "uses_faab": "0",
				"max_adds": "50", "max_weekly_adds": "4", "min_games_played": "3",
				RuleTradeEndDate: "2027-03-03", RuleTradeRatifyType: "vote", RuleTradeRejectTime: "2", RuleCantCutList: "none",
			},
		},
	}
}

func testConstraints(t *testing.T) planner.Constraints {
	t.Helper()
	c := planner.ConstraintsFor(testSnapshot())
	require.NoError(t, c.Err())
	return c
}

// player plays for his own NHL club (his Yahoo ID).
func player(id int, slot string, positions ...string) planner.RosterPlayer {
	return planner.RosterPlayer{YahooPlayerID: id, EligiblePositions: positions, Slot: slot,
		Availability: planner.AvailableHealthy, NHLTeamID: int64(id)}
}

// rosterA fills team A's 10 active seats and its IR seat.
func rosterA() []planner.RosterPlayer {
	return []planner.RosterPlayer{
		player(1, "C", "C"), player(2, "C", "C"), player(3, "LW", "LW"), player(4, "RW", "RW"),
		player(5, "D", "D"), player(6, "D", "D"), player(7, "Util", "C"), player(8, "G", "G"),
		player(9, "BN", "C"), player(10, "BN", "D"), player(11, "IR", "D", "IR"),
	}
}

// rosterB holds 9 active players, so one active seat is open.
func rosterB() []planner.RosterPlayer {
	return []planner.RosterPlayer{
		player(21, "C", "C"), player(22, "LW", "LW"), player(23, "RW", "RW"), player(24, "D", "D"),
		player(25, "D", "D"), player(26, "G", "G"), player(27, "BN", "G"), player(28, "C", "C"),
		player(29, "Util", "RW"),
	}
}

var unlimited = planner.AddBudget{Remaining: 4, Limited: true}

// gamesOn gives each club a playable game on each listed day.
func gamesOn(clubs []int, days ...time.Time) []planner.Game {
	var games []planner.Game
	for _, club := range clubs {
		for _, d := range days {
			games = append(games, planner.Game{ID: int64(club)*1000 + int64(d.Day()), HomeTeamID: int64(club),
				AwayTeamID: int64(club) + 500, Day: d, Playable: true})
		}
	}
	return games
}

// baseInput trades nothing yet over Dec 7-13, fully scheduled.
func baseInput() Input {
	return Input{
		Now: morning, From: day(12, 7), To: day(12, 13), ScheduledThrough: day(12, 13),
		Sides: [2]Side{
			{TeamID: teamA, Roster: rosterA(), Budget: unlimited},
			{TeamID: teamB, Roster: rosterB(), Budget: unlimited},
		},
	}
}

func build(t *testing.T, in Input) Scenario {
	t.Helper()
	scenario, err := Build(testConstraints(t), RulesFor(testSnapshot()), in)
	require.NoError(t, err)
	return scenario
}

func buildWith(t *testing.T, snapshot draft.RulesSnapshot, in Input) Scenario {
	t.Helper()
	c := planner.ConstraintsFor(snapshot)
	require.NoError(t, c.Err())
	scenario, err := Build(c, RulesFor(snapshot), in)
	require.NoError(t, err)
	return scenario
}

func codes(problems []Problem) []ProblemCode {
	var out []ProblemCode
	for _, p := range problems {
		out = append(out, p.Code)
	}
	return out
}

func ids(players []planner.RosterPlayer) []int {
	var out []int
	for _, p := range players {
		out = append(out, p.YahooPlayerID)
	}
	return out
}
