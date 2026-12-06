package trade

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
)

func TestBuildTwoForOneLeavesTheGiverAnOpenSeat(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{1, 2}
	in.Sides[1].Sends = []int{21}
	in.Games = gamesOn([]int{1, 2, 21, 3}, day(12, 8), day(12, 10))

	s := build(t, in)

	assert.Equal(t, StatusLegal, s.Status)
	assert.Empty(t, s.Infeasible)
	assert.Empty(t, s.Unknown)
	assert.Equal(t, day(12, 9), s.ProcessDay, "accepted Dec 7, processes after the 2-day vote")
	assert.Equal(t, Horizon{From: day(12, 7), To: day(12, 13), Days: 7}, s.Horizon)

	a := s.Teams[0]
	assert.Equal(t, teamA, a.TeamID)
	assert.Equal(t, []int{1, 2}, a.Sent)
	assert.Equal(t, []int{21}, a.Received)
	assert.Empty(t, a.Dropped)
	assert.Equal(t, []int{3, 4, 5, 6, 7, 8, 9, 10, 11, 21}, ids(a.After))
	assert.Equal(t, draft.SlotBench, a.After[len(a.After)-1].Slot, "a received player joins the bench")
	assert.Equal(t, 10, a.ActiveSeats)
	assert.Equal(t, 10, a.ActiveBefore)
	assert.Equal(t, 9, a.ActiveAfter)
	assert.Equal(t, 0, a.RequiredDrops)
	assert.Equal(t, 1, a.OpenSeats)
	assert.Empty(t, a.UnfilledBefore)
	assert.Empty(t, a.UnfilledAfter, "C 9 and the received C take the two C seats, C 7 stays at Util")

	b := s.Teams[1]
	assert.Equal(t, []int{21}, b.Sent)
	assert.Equal(t, []int{1, 2}, b.Received)
	assert.Equal(t, 9, b.ActiveBefore)
	assert.Equal(t, 10, b.ActiveAfter)
	assert.Equal(t, 0, b.RequiredDrops, "the received pair fills B's open seat and 21's")
	assert.Equal(t, 0, b.OpenSeats)
	assert.Equal(t, 0, b.AddsAllowed)
}

func TestBuildSplitsEachPlayersHorizonGamesAtTheProcessingDay(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{21}
	in.Games = gamesOn([]int{1, 21, 3}, day(12, 8), day(12, 10))

	s := build(t, in)

	require.Equal(t, StatusLegal, s.Status)
	a := s.Teams[0]
	assert.Contains(t, a.BeforeGames, Stint{YahooPlayerID: 1, Change: ChangeKept, OnTeam: true,
		From: day(12, 7), To: day(12, 13), Games: 2, ClubKnown: true})
	assert.Contains(t, a.AfterGames, Stint{YahooPlayerID: 1, Change: ChangeSent, OnTeam: true,
		From: day(12, 7), To: day(12, 8), Games: 1, ClubKnown: true}, "sent player counts until the day before processing")
	assert.Contains(t, a.AfterGames, Stint{YahooPlayerID: 21, Change: ChangeReceived, OnTeam: true,
		From: day(12, 9), To: day(12, 13), Games: 1, ClubKnown: true})
	assert.Contains(t, a.AfterGames, Stint{YahooPlayerID: 3, Change: ChangeKept, OnTeam: true,
		From: day(12, 7), To: day(12, 13), Games: 2, ClubKnown: true})
	assert.Contains(t, a.AfterGames, Stint{YahooPlayerID: 11, Change: ChangeKept, OnTeam: true,
		From: day(12, 7), To: day(12, 13), Games: 0, ClubKnown: true, Reserve: true})
	assert.Len(t, a.AfterGames, len(rosterA())+1, "ten kept, one sent, one received")
}

func TestBuildStintBeforeTheProcessingDayIsEmptyWhenTheHorizonStartsLater(t *testing.T) {
	in := baseInput()
	in.From = day(12, 10)
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{21}
	in.Games = gamesOn([]int{1, 21}, day(12, 10))

	s := build(t, in)

	assert.Contains(t, s.Teams[0].AfterGames, Stint{YahooPlayerID: 1, Change: ChangeSent, ClubKnown: true})
	assert.Contains(t, s.Teams[0].AfterGames, Stint{YahooPlayerID: 21, Change: ChangeReceived, OnTeam: true,
		From: day(12, 10), To: day(12, 13), Games: 1, ClubKnown: true})
}

func TestBuildOneForTwoRequiresTheReceiverToDrop(t *testing.T) {
	cases := []struct {
		name       string
		drops      []int
		status     Status
		infeasible []ProblemCode
		after      []int
	}{
		{"no drop", nil, StatusInfeasible, []ProblemCode{ProblemOverCapacity}, []int{1, 2, 4, 5, 6, 7, 8, 9, 10, 11, 21, 22}},
		{"one active drop", []int{10}, StatusLegal, nil, []int{1, 2, 4, 5, 6, 7, 8, 9, 11, 21, 22}},
		{"a reserve drop frees no active seat", []int{11}, StatusInfeasible,
			[]ProblemCode{ProblemUnneededDrop, ProblemOverCapacity}, []int{1, 2, 4, 5, 6, 7, 8, 9, 10, 11, 21, 22}},
		{"two drops for one seat", []int{9, 10}, StatusInfeasible, []ProblemCode{ProblemUnneededDrop}, []int{1, 2, 4, 5, 6, 7, 8, 11, 21, 22}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.Sides[0].Sends = []int{3}
			in.Sides[0].Drops = tc.drops
			in.Sides[1].Sends = []int{21, 22}

			s := build(t, in)

			assert.Equal(t, tc.status, s.Status)
			assert.Equal(t, tc.infeasible, codes(s.Infeasible))
			assert.Equal(t, 1, s.Teams[0].RequiredDrops)
			assert.Equal(t, tc.after, ids(s.Teams[0].After))
		})
	}
}

func TestBuildOverCapacityNamesTheDropsNeeded(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{3}
	in.Sides[1].Sends = []int{21, 22, 23}

	s := build(t, in)

	require.Len(t, s.Infeasible, 1)
	assert.Equal(t, Problem{Code: ProblemOverCapacity, TeamID: teamA,
		Detail: "team 10 must drop 2 active players to fit what it receives; 0 given"}, s.Infeasible[0])
	assert.Equal(t, 3, s.Teams[1].OpenSeats, "B gave three and got one: its open seat plus two more")
}

func TestBuildFlagsPlayersWhoAreNotWhereTheTradeSays(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{1, 99}
	in.Sides[0].Drops = []int{98}
	in.Sides[1].Sends = []int{21, 22}

	s := build(t, in)

	assert.Equal(t, StatusInfeasible, s.Status)
	assert.Equal(t, []Problem{
		{Code: ProblemNotOnRoster, TeamID: teamA, YahooPlayerID: 99, Detail: "Yahoo player 99 is not on team 10's roster"},
		{Code: ProblemDropNotOnTeam, TeamID: teamA, YahooPlayerID: 98, Detail: "dropped Yahoo player 98 is not on team 10's roster"},
		{Code: ProblemOverCapacity, TeamID: teamA, Detail: "team 10 must drop 1 active players to fit what it receives; 0 given"},
	}, s.Infeasible)
	assert.Equal(t, []int{1}, s.Teams[0].Sent)
	assert.Equal(t, []int{1}, s.Teams[1].Received, "the missing player never reaches the other team")
}

func TestBuildRefusesDroppingATradedPlayer(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{21}
	in.Sides[1].Drops = []int{21}

	_, err := Build(testConstraints(t), RulesFor(testSnapshot()), in)

	require.ErrorIs(t, err, ErrInvalidTrade)
	assert.Equal(t, "invalid trade request: Yahoo player 21 is sent by team 20 and dropped by team 20", err.Error())
}

func TestBuildFlagsAnIllegalCurrentRoster(t *testing.T) {
	in := baseInput()
	in.Sides[1].Roster = append(rosterB(), player(30, "BN", "C"), player(31, "BN", "C"), player(32, "IR", "D", "IR"), player(33, "IR", "C", "IR"))
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{30}

	s := build(t, in)

	assert.Equal(t, []Problem{
		{Code: ProblemIllegalRoster, TeamID: teamB, Detail: "11 players outside reserve slots, over the 10 starting and bench seats"},
		{Code: ProblemIllegalRoster, TeamID: teamB, Detail: "2 players in reserve slots, over the 1 reserve seats"},
		{Code: ProblemOverCapacity, TeamID: teamB, Detail: "team 20 must drop 1 active players to fit what it receives; 0 given"},
	}, s.Infeasible)
}

func TestBuildReportsStartingSlotsLeftWithoutAnEligiblePlayer(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{9, 10}
	in.Sides[1].Sends = []int{26, 27}

	s := build(t, in)

	assert.Empty(t, s.Teams[1].UnfilledBefore)
	assert.Equal(t, map[string]int{"G": 1}, s.Teams[1].UnfilledAfter, "B traded both goalies")
	assert.Equal(t, map[string]int{}, s.Teams[0].UnfilledAfter)
}

func TestBuildListsReplacementsForAnOpenedSeat(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{9, 10}
	in.Sides[1].Sends = []int{26, 27}
	in.Games = gamesOn([]int{40, 41, 42}, day(12, 10), day(12, 12))
	in.Games = append(in.Games, gamesOn([]int{43}, day(12, 12))...)
	in.Replacements = []planner.Candidate{
		{Player: player(40, "", "C"), AvailableFrom: day(12, 7)},
		{Player: player(41, "", "G"), AvailableFrom: day(12, 11)},
		{Player: player(42, "", "C"), AvailableFrom: day(12, 11)},
		{Player: player(43, "", "C"), AvailableFrom: day(12, 7)},
		{Player: player(1, "", "C"), AvailableFrom: day(12, 7)},   // rostered by A
		{Player: player(44, "", "IR"), AvailableFrom: day(12, 7)}, // no base position
		{Player: player(45, "", "C")},                             // no availability date
		{Player: player(46, "", "C"), AvailableFrom: day(12, 14)}, // after the horizon
	}

	s := build(t, in)

	b := s.Teams[1]
	assert.Equal(t, 1, b.OpenSeats)
	assert.Equal(t, 1, b.AddsAllowed)
	assert.Equal(t, 4, b.ReplacementPool)
	assert.Equal(t, []Replacement{
		{Player: player(41, "", "G"), JoinDay: day(12, 11), Fills: []string{"G"}, Games: 1, ClubKnown: true},
		{Player: player(40, "", "C"), JoinDay: day(12, 9), Games: 2, ClubKnown: true},
		{Player: player(43, "", "C"), JoinDay: day(12, 9), Games: 1, ClubKnown: true},
		{Player: player(42, "", "C"), JoinDay: day(12, 11), Games: 1, ClubKnown: true},
	}, b.Replacements, "an unfilled-slot filler first, then join day, games and ID; no one joins before processing")
	assert.Equal(t, 0, s.Teams[0].AddsAllowed)
	assert.Empty(t, s.Teams[0].Replacements)
}

func TestBuildCapsReplacementsByTheAddBudgetAndTheListLength(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{21, 22}
	in.Sides[0].Drops = []int{10}
	in.Sides[1].Budget = planner.AddBudget{Remaining: 0, Limited: true}
	for id := 100; id < 100+MaxReplacements+5; id++ {
		in.Replacements = append(in.Replacements, planner.Candidate{Player: player(id, "", "C"), AvailableFrom: day(12, 7)})
	}

	s := build(t, in)

	assert.Equal(t, 2, s.Teams[1].OpenSeats)
	assert.Equal(t, 0, s.Teams[1].AddsAllowed, "no add left")
	assert.Empty(t, s.Teams[1].Replacements)

	in.Sides[1].Budget = planner.AddBudget{Unstated: []string{planner.RuleMaxAdds, planner.RuleMaxWeeklyAdds}}
	s = build(t, in)

	assert.Equal(t, 2, s.Teams[1].AddsAllowed, "an unstated budget leaves the open seats")
	assert.Equal(t, MaxReplacements+5, s.Teams[1].ReplacementPool)
	assert.Len(t, s.Teams[1].Replacements, MaxReplacements)
}

func TestBuildTradeDeadline(t *testing.T) {
	cases := []struct {
		name       string
		now        time.Time
		settings   map[string]string
		status     Status
		infeasible []Problem
		unknown    []Problem
	}{
		{name: "past the deadline", now: time.Date(2027, 3, 4, 16, 0, 0, 0, time.UTC), status: StatusInfeasible,
			infeasible: []Problem{{Code: ProblemPastDeadline, Detail: "the trade deadline 2027-03-03 has passed"}}},
		{name: "processing after the deadline", now: time.Date(2027, 3, 2, 16, 0, 0, 0, time.UTC), status: StatusUnknown,
			unknown: []Problem{{Code: ProblemAfterDeadline,
				Detail: "the trade would process on 2027-03-04, after the trade deadline 2027-03-03; Yahoo does not state whether it still processes"}}},
		{name: "processing on the deadline", now: time.Date(2027, 3, 1, 16, 0, 0, 0, time.UTC), status: StatusLegal},
		{name: "no deadline stated", now: morning, settings: map[string]string{RuleTradeEndDate: ""}, status: StatusUnknown,
			unknown: []Problem{{Code: ProblemDeadlineUnknown, Detail: "the league's trade_end_date is not stated in a form the planner reads"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := testSnapshot()
			for key, value := range tc.settings {
				if value == "" {
					delete(snapshot.Rules.Settings, key)
				}
			}
			in := baseInput()
			in.Now = tc.now
			in.From = planner.ConstraintsFor(snapshot).FantasyDay(tc.now)
			in.To, in.ScheduledThrough = in.From, in.From
			in.Sides[0].Sends = []int{1}
			in.Sides[1].Sends = []int{21}

			s := buildWith(t, snapshot, in)

			assert.Equal(t, tc.status, s.Status)
			assert.Equal(t, tc.infeasible, s.Infeasible)
			assert.Equal(t, tc.unknown, s.Unknown)
		})
	}
}

func TestBuildWithoutAReviewProcessesToday(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Rules.Settings[RuleTradeRatifyType] = "none"
	delete(snapshot.Rules.Settings, RuleTradeRejectTime)
	in := baseInput()
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{21}
	in.Games = gamesOn([]int{21}, day(12, 7))

	s := buildWith(t, snapshot, in)

	assert.Equal(t, StatusLegal, s.Status)
	assert.Equal(t, day(12, 7), s.ProcessDay)
	assert.Contains(t, s.Teams[0].AfterGames, Stint{YahooPlayerID: 21, Change: ChangeReceived, OnTeam: true,
		From: day(12, 7), To: day(12, 13), Games: 1, ClubKnown: true})
}

func TestBuildWithAnUnknownReviewPeriodHasNoAfterGames(t *testing.T) {
	snapshot := testSnapshot()
	delete(snapshot.Rules.Settings, RuleTradeRejectTime)
	in := baseInput()
	in.Sides[0].Sends = []int{1, 2}
	in.Sides[1].Sends = []int{21}
	in.Replacements = []planner.Candidate{{Player: player(40, "", "C"), AvailableFrom: day(12, 7)}}

	s := buildWith(t, snapshot, in)

	assert.Equal(t, StatusUnknown, s.Status)
	assert.Equal(t, []ProblemCode{ProblemProcessUnknown}, codes(s.Unknown))
	assert.True(t, s.ProcessDay.IsZero())
	assert.Nil(t, s.Teams[0].AfterGames)
	assert.NotEmpty(t, s.Teams[0].BeforeGames)
	require.Len(t, s.Teams[0].Replacements, 1)
	assert.Equal(t, day(12, 7), s.Teams[0].Replacements[0].JoinDay, "with no processing day, from today")
}

func TestBuildUnknownWhenTheScheduleEndsInsideTheHorizon(t *testing.T) {
	cases := []struct {
		name        string
		through     time.Time
		unscheduled int
		detail      string
		games       int
	}{
		{"partly imported", day(12, 9), 4, "the imported schedule ends on 2026-12-09; the games of 4 of the horizon's 7 days are unknown", 1},
		{"none imported", time.Time{}, 7, "the imported schedule ends before the horizon (none imported); the games of 7 of the horizon's 7 days are unknown", 0},
		{"ending before the horizon", day(12, 1), 7, "the imported schedule ends on 2026-12-01; the games of 7 of the horizon's 7 days are unknown", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.ScheduledThrough = tc.through
			in.Sides[0].Sends = []int{1}
			in.Sides[1].Sends = []int{21}
			in.Games = gamesOn([]int{3}, day(12, 8), day(12, 12))

			s := build(t, in)

			assert.Equal(t, StatusUnknown, s.Status)
			assert.Equal(t, tc.unscheduled, s.Horizon.UnscheduledDays)
			assert.Equal(t, []Problem{{Code: ProblemScheduleUnknown, Detail: tc.detail}}, s.Unknown)
			assert.Contains(t, s.Teams[0].BeforeGames, Stint{YahooPlayerID: 3, Change: ChangeKept, OnTeam: true,
				From: day(12, 7), To: day(12, 13), Games: tc.games, ClubKnown: true}, "games past the schedule's end are not counted")
		})
	}
}

func TestBuildUnknownForATradedPlayerWithoutEligibilityOrClub(t *testing.T) {
	in := baseInput()
	in.Sides[1].Roster = append(rosterB()[:8], planner.RosterPlayer{YahooPlayerID: 29, Slot: "BN", Availability: planner.AvailableUnknown})
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{29}

	s := build(t, in)

	assert.Equal(t, StatusUnknown, s.Status)
	assert.Equal(t, []Problem{
		{Code: ProblemEligibilityUnknown, TeamID: teamA, YahooPlayerID: 29, Detail: "Yahoo player 29 has no Yahoo base position, so where he fits is unknown"},
		{Code: ProblemClubUnknown, TeamID: teamA, YahooPlayerID: 29, Detail: "Yahoo player 29 has no known NHL club, so his games are unknown"},
	}, s.Unknown)
	assert.Contains(t, s.Teams[0].AfterGames, Stint{YahooPlayerID: 29, Change: ChangeReceived, OnTeam: true, From: day(12, 9), To: day(12, 13)})
}

func TestBuildUnknownWhenDropsCannotBeCheckedAgainstACantCutList(t *testing.T) {
	for _, value := range []string{"yahoo", ""} {
		snapshot := testSnapshot()
		if value == "" {
			delete(snapshot.Rules.Settings, RuleCantCutList)
		} else {
			snapshot.Rules.Settings[RuleCantCutList] = value
		}
		in := baseInput()
		in.Sides[0].Sends = []int{3}
		in.Sides[0].Drops = []int{10}
		in.Sides[1].Sends = []int{21, 22}

		s := buildWith(t, snapshot, in)

		assert.Equal(t, StatusUnknown, s.Status, value)
		assert.Equal(t, []Problem{{Code: ProblemCantCutUnverified, TeamID: teamA,
			Detail: `the league's cant_cut_list ("` + value + `") is not imported, so team 10's drops cannot be checked against it`}}, s.Unknown)
	}
}

func TestBuildListsTradeAssumptionsAfterThePlannersAndTheCallers(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{1}
	in.Sides[1].Sends = []int{21}
	in.Assumptions = []string{"caller assumption"}
	c := testConstraints(t)

	s := build(t, in)

	assert.Equal(t, c.Assumptions, s.Assumptions[:len(c.Assumptions)])
	assert.Equal(t, tradeAssumptions, s.Assumptions[len(c.Assumptions):len(s.Assumptions)-1])
	assert.Equal(t, "caller assumption", s.Assumptions[len(s.Assumptions)-1])
}

func TestBuildRefusesMalformedRequests(t *testing.T) {
	cases := []struct {
		name   string
		modify func(*Input)
		err    string
	}{
		{"no clock", func(in *Input) { in.Now = time.Time{} }, "invalid trade request: no current time"},
		{"horizon reversed", func(in *Input) { in.To = day(12, 6) }, "invalid trade request: horizon 2026-12-07 is after 2026-12-06"},
		{"horizon in the past", func(in *Input) { in.From = day(12, 6) },
			"invalid trade request: horizon 2026-12-06 is before the current fantasy day 2026-12-07"},
		{"horizon too long", func(in *Input) { in.To = in.From.AddDate(0, 0, MaxHorizonDays) },
			"invalid trade request: horizon of 201 days, over 200"},
		{"same team", func(in *Input) { in.Sides[1].TeamID = teamA }, "invalid trade request: team 10 trades with itself"},
		{"nothing traded", func(in *Input) { in.Sides[0].Sends, in.Sides[1].Sends = nil, nil }, "invalid trade request: no player is traded"},
		{"player sent twice", func(in *Input) { in.Sides[0].Sends = []int{1, 1} },
			"invalid trade request: Yahoo player 1 is sent by team 10 and sent by team 10"},
		{"player on both rosters", func(in *Input) { in.Sides[1].Roster = append(in.Sides[1].Roster, player(1, "BN", "C")) },
			"invalid trade request: Yahoo player 1 is on team 10 and team 20"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.Sides[0].Sends = []int{1}
			in.Sides[1].Sends = []int{21}
			tc.modify(&in)

			_, err := Build(testConstraints(t), RulesFor(testSnapshot()), in)

			require.ErrorIs(t, err, ErrInvalidTrade)
			assert.Equal(t, tc.err, err.Error())
		})
	}
}

func TestBuildAcceptsAOneSidedTrade(t *testing.T) {
	in := baseInput()
	in.Sides[0].Sends = []int{1}

	s := build(t, in)

	assert.Equal(t, StatusLegal, s.Status)
	assert.Equal(t, 1, s.Teams[0].OpenSeats)
	assert.Equal(t, []int{1}, s.Teams[1].Received)
}

func TestBuildRefusesALeagueThePlannerCannotUse(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Source = draft.SourceTemporaryStandIn
	in := baseInput()
	in.Sides[0].Sends = []int{1}

	_, err := Build(planner.ConstraintsFor(snapshot), RulesFor(snapshot), in)

	require.ErrorIs(t, err, planner.ErrUnsupportedLeague)
}

func TestGameIndexCountsEachPlayableGameOnce(t *testing.T) {
	games := gamesOn([]int{1}, day(12, 8), day(12, 9))
	games = append(games, games[0]) // listed twice: once per club of the game
	games = append(games, planner.Game{ID: 77, HomeTeamID: 501, AwayTeamID: 1, Day: day(12, 10)})

	index := indexGames(games)

	assert.Equal(t, 2, index.count(1, day(12, 7), day(12, 13)), "the postponed game does not count")
	assert.Equal(t, 1, index.count(501, day(12, 8), day(12, 8)), "the away club of a game counts it too")
	assert.Equal(t, 0, index.count(0, day(12, 7), day(12, 13)))
}
