package matchupodds

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/planner"
)

func TestValidateScenariosRefusesMalformedScenarios(t *testing.T) {
	bench := func(id int, dates ...time.Time) []LineupChange {
		return []LineupChange{{YahooPlayerID: id, Dates: dates}}
	}
	tooManyDates := make([]time.Time, planner.MaxWindowDays+1)
	for i := range tooManyDates {
		tooManyDates[i] = testDay.AddDate(0, 0, i)
	}
	cases := []struct {
		name      string
		scenarios []Scenario
		want      string
	}{
		{"too many scenarios", make([]Scenario, MaxScenarios+1), "7 scenarios, at most 6"},
		{"long name", []Scenario{{Name: strings.Repeat("x", MaxScenarioNameRunes+1), Bench: bench(1)}}, "name longer than 80"},
		{"no move", []Scenario{{Name: "empty"}}, "no pickup, bench or start"},
		{"too many moves", []Scenario{{Bench: make([]LineupChange, MaxScenarioMoves+1)}}, "7 moves, at most 6"},
		{"bad add", []Scenario{{Pickups: []Pickup{{AddYahooPlayerID: 0}}}}, "pickup of player 0 dropping 0"},
		{"negative drop", []Scenario{{Pickups: []Pickup{{AddYahooPlayerID: 5, DropYahooPlayerID: -1}}}}, "pickup of player 5 dropping -1"},
		{"adds and drops one player", []Scenario{{Pickups: []Pickup{{AddYahooPlayerID: 5, DropYahooPlayerID: 5}}}}, "adds and drops player 5"},
		{"added twice", []Scenario{{Pickups: []Pickup{{AddYahooPlayerID: 5}, {AddYahooPlayerID: 5}}}}, "player 5 is added twice"},
		{"bad lineup player", []Scenario{{Start: bench(0)}}, "lineup change of player 0"},
		{"too many dates", []Scenario{{Bench: bench(1, tooManyDates...)}}, "player 1: 15 dates, at most 14"},
		{"zero date", []Scenario{{Start: bench(1, time.Time{})}}, "player 1: a zero date"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateScenarios(tc.scenarios)
			require.ErrorIs(t, err, ErrInvalidRequest)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
	assert.NoError(t, validateScenarios(nil), "no scenario: the baseline alone")
	assert.NoError(t, validateScenarios([]Scenario{{Bench: bench(1, testDay)}, {Pickups: []Pickup{{AddYahooPlayerID: 5, DropYahooPlayerID: 1}}}}))
}

func TestCheckBudgetNotesUnstatedLimits(t *testing.T) {
	base := scenarioBase{report: &Report{}}
	base.rem.weeks[0].Budget = planner.AddBudget{Unstated: []string{planner.RuleMaxAdds}}
	var result ScenarioResult

	base.checkBudget(make([]planner.PendingClaim, 3), &result)

	assert.Empty(t, result.Problems, "no stated limit refuses the adds")
	assert.Equal(t, []string{"add limits not stated ([max_adds]): the team may have fewer adds left"}, result.Notes)
}

func TestCheckBudgetCountsOnlyThisWeeksClaimsAgainstTheWeek(t *testing.T) {
	weekEnd := testDay.AddDate(0, 0, 2)
	inWeek := planner.PendingClaim{ProcessDate: weekEnd}
	afterWeek := planner.PendingClaim{ProcessDate: weekEnd.AddDate(0, 0, 1)}
	cases := []struct {
		name       string
		seasonLeft int
		weekLeft   int
		claims     []planner.PendingClaim
		want       []string
	}{
		{"post-week add with the weekly limit used up", 5, 0, []planner.PendingClaim{afterWeek}, nil},
		{"in-week add with the weekly limit used up", 5, 0, []planner.PendingClaim{inWeek},
			[]string{"1 add(s), but the team has 0 left"}},
		{"post-week adds beyond the season's limit", 1, 0, []planner.PendingClaim{afterWeek, afterWeek},
			[]string{"2 add(s) this season, but the team has 1 left"}},
		{"post-week add within the season's limit", 1, 0, []planner.PendingClaim{afterWeek}, nil},
		{"in-week and post-week adds beyond the season's limit", 1, 1, []planner.PendingClaim{inWeek, afterWeek},
			[]string{"2 add(s) this season, but the team has 1 left"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const seasonLimit, seasonAdds = 10, 0
			base := scenarioBase{report: &Report{WeekEnd: weekEnd}}
			base.c.Acquisitions.Season = planner.Limit{Value: seasonLimit, Stated: true}
			base.rem.weeks[0].SeasonAdds = seasonLimit - tc.seasonLeft + seasonAdds
			base.rem.weeks[0].Budget = planner.AddBudget{Limited: true, Remaining: tc.weekLeft}
			var result ScenarioResult

			base.checkBudget(tc.claims, &result)

			assert.Equal(t, tc.want, result.Problems)
		})
	}
}

func TestEvaluateAllStopsOnceTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results, err := scenarioBase{}.evaluateAll(ctx, []Scenario{{Name: "never played"}})

	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, results)
}

// cancelAfterContext reports no error for its first live checks, then
// context.Canceled.
type cancelAfterContext struct {
	context.Context
	live int
}

func (c *cancelAfterContext) Err() error {
	if c.live > 0 {
		c.live--
		return nil
	}
	return context.Canceled
}

func TestEvaluateAllStopsBetweenScenariosOnceTheContextEnds(t *testing.T) {
	ctx := &cancelAfterContext{Context: context.Background(), live: 1}
	notOnRoster := []LineupChange{{YahooPlayerID: 1}}
	base := scenarioBase{report: &Report{}}

	results, err := base.evaluateAll(ctx, []Scenario{{Name: "first", Bench: notOnRoster}, {Name: "second", Bench: notOnRoster}})

	require.ErrorIs(t, err, context.Canceled, "the context ended after the first scenario")
	assert.Nil(t, results)
	assert.Zero(t, ctx.live, "checked before the first scenario, then before the second")
}

func TestUnhonoredExplainsEachLineupChangeTheDayCannotMake(t *testing.T) {
	game := planner.Game{ID: 9, Day: testDay, HomeTeamID: 10, AwayTeamID: 20, Playable: true}
	base := scenarioBase{report: &Report{Players: map[int]string{1: "Locked", 2: "Idle", 3: "Seatless", 4: "Started"}}}
	base.rem.weeks[0].Input.Games = []planner.Game{game}
	roster := []planner.RosterPlayer{{YahooPlayerID: 1, NHLTeamID: 10}, {YahooPlayerID: 2, NHLTeamID: 30},
		{YahooPlayerID: 3, NHLTeamID: 20}, {YahooPlayerID: 4, NHLTeamID: 20}}
	actions := map[int]lineupAction{1: actionBench, 2: actionStart, 3: actionStart, 4: actionStart, 5: actionStart, 6: actionBench}

	notes := base.unhonored(testDay, actions, roster, []int{1, 4})

	assert.Equal(t, []string{
		"Locked stays in the lineup on 2026-12-09: locked in a starting seat by a game already started",
		"Idle cannot start on 2026-12-09: his club has no playable game",
		"Seatless cannot start on 2026-12-09: his status, a game already started or no free eligible seat keeps him out",
		"Yahoo player 5 cannot start on 2026-12-09: not on the roster yet (or dropped)",
	}, notes, "an honored start and a benched player out of the lineup say nothing")
}

func TestPickupNotesSayWhyAnAddMayNotPlay(t *testing.T) {
	base := scenarioBase{report: &Report{Today: testDay, WeekEnd: testDay.AddDate(0, 0, 2), Players: map[int]string{7: "Pickup", 8: "Dropped"}}}
	healthy := planner.RosterPlayer{YahooPlayerID: 7, NHLTeamID: 10, Availability: planner.AvailableHealthy}
	cases := []struct {
		name   string
		player planner.RosterPlayer
		from   time.Time
		want   []string
	}{
		{"plays", healthy, testDay, []string{"adds Pickup from 2026-12-09, dropping Dropped that day"}},
		{"after the week", healthy, testDay.AddDate(0, 0, 3), []string{"adds Pickup from 2026-12-12, dropping Dropped that day",
			"Pickup's add processes after the week ends: it changes nothing this week"}},
		{"no club", planner.RosterPlayer{YahooPlayerID: 7, Availability: planner.AvailableHealthy}, testDay,
			[]string{"adds Pickup from 2026-12-09, dropping Dropped that day", "Pickup has no NHL club: no game of his can start"}},
		{"out", planner.RosterPlayer{YahooPlayerID: 7, NHLTeamID: 10, Availability: planner.AvailableOut}, testDay,
			[]string{"adds Pickup from 2026-12-09, dropping Dropped that day", "Pickup is listed out: he does not start"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, base.pickupNotes(Pickup{AddYahooPlayerID: 7, DropYahooPlayerID: 8}, tc.player, tc.from))
		})
	}
}

func TestPickupFromNeedsAStatedWaiverPeriodWithoutADay(t *testing.T) {
	base := scenarioBase{report: &Report{Today: testDay}, now: testDay}

	_, problem := base.pickupFrom(Pickup{AddYahooPlayerID: 7})
	assert.Equal(t, "adding Yahoo player 7: league rule not stated: waiver_time; give the first day he can start", problem)

	from, problem := base.pickupFrom(Pickup{AddYahooPlayerID: 7, From: testDay.Add(5 * time.Hour)})
	assert.Empty(t, problem)
	assert.Equal(t, testDay, from, "a given day is a fantasy day")
}
