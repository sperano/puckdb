package replay

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	homeClub = 10
	awayClub = 20

	// sortOrderPeriodStride keeps every period's sort orders above the
	// previous one's.
	sortOrderPeriodStride = 10000

	homeGoalie = 100
	awayGoalie = 200
)

// Five skaters per club: 101-105 home, 201-205 away.
var (
	homeSkaters = []int64{101, 102, 103, 104, 105}
	awaySkaters = []int64{201, 202, 203, 204, 205}
)

func ptr[T any](v T) *T { return &v }

// finalGame is a final regular-season game ending in regulation.
func finalGame() Game {
	return Game{
		ID: 2024020001, Season: 20242025, GameType: "regular_season", Date: "2024-10-04", State: "OFF",
		LastPeriod: 3, LastPeriodType: PeriodRegulation, MaxRegulationPeriods: 3,
		HomeTeamID: homeClub, AwayTeamID: awayClub,
	}
}

// ev returns a stored event whose sort order follows period and clock
// (events at one clock tie, so the event ID orders them).
func ev(id int64, period int32, clock, kind string) RawEvent {
	pt := PeriodRegulation
	switch {
	case period == 4:
		pt = PeriodOvertime
	case period >= 5:
		pt = PeriodShootout
	}
	seconds, _ := parseClock(clock)
	return RawEvent{EventID: id, Period: period, PeriodType: pt, Clock: clock, Type: kind, SortOrder: period*sortOrderPeriodStride + seconds}
}

// located gives an event a coordinate.
func located(e RawEvent, x, y int32) RawEvent {
	e.X, e.Y = ptr(x), ptr(y)
	return e
}

// goal returns a located goal by club with the feed's running score.
func goal(id int64, period int32, clock string, club int64, home, away int32) RawEvent {
	e := located(ev(id, period, clock, "goal"), 80, 0)
	e.OwnerTeamID = ptr(club)
	e.HomeScore, e.AwayScore = ptr(home), ptr(away)
	return e
}

// periodFrame returns a period's period-start and period-end events.
func periodFrame(firstID int64, period int32, end string) []RawEvent {
	return []RawEvent{ev(firstID, period, "00:00", "period-start"), ev(firstID+1, period, end, "period-end")}
}

// regulationFrame returns the period-start/period-end events of periods
// 1-3, IDs 1-6.
func regulationFrame() []RawEvent {
	var events []RawEvent
	for p := int32(1); p <= 3; p++ {
		events = append(events, periodFrame(int64(2*p-1), p, "20:00")...)
	}
	return events
}

// sh returns a stored shift.
func sh(id, player, club int64, role Role, period int32, start, end string) RawShift {
	return RawShift{ID: id, PlayerID: player, TeamID: club, Role: role, Period: period, Start: start, End: end}
}

// fullLines returns both clubs' five skaters and goalie on the ice for a
// whole period, IDs from firstID.
func fullLines(firstID int64, period int32, end string) []RawShift {
	var shifts []RawShift
	id := firstID
	add := func(player, club int64, role Role) {
		shifts = append(shifts, sh(id, player, club, role, period, "00:00", end))
		id++
	}
	for _, p := range homeSkaters {
		add(p, homeClub, RoleSkater)
	}
	add(homeGoalie, homeClub, RoleGoalie)
	for _, p := range awaySkaters {
		add(p, awayClub, RoleSkater)
	}
	add(awayGoalie, awayClub, RoleGoalie)
	return shifts
}

func build(t *testing.T, in Input) Timeline {
	t.Helper()
	tl, err := Build(in)
	require.NoError(t, err)
	return tl
}

// issueKinds lists the timeline's issue kinds in order.
func issueKinds(tl Timeline) []IssueKind {
	kinds := []IssueKind{}
	for _, i := range tl.Issues {
		kinds = append(kinds, i.Kind)
	}
	return kinds
}

// eventByID finds a placed event.
func eventByID(t *testing.T, tl Timeline, id int64) Event {
	t.Helper()
	for _, e := range tl.Events {
		if e.EventID == id {
			return e
		}
	}
	t.Fatalf("event %d not in the timeline", id)
	return Event{}
}

// eventIDs lists the timeline's event IDs in order.
func eventIDs(tl Timeline) []int64 {
	ids := []int64{}
	for _, e := range tl.Events {
		ids = append(ids, e.EventID)
	}
	return ids
}
