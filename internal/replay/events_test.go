package replay

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuild_OrdersSameTimeEventsBySortOrderThenEventID(t *testing.T) {
	stoppage := ev(20, 1, "05:00", "stoppage")
	faceoff := located(ev(10, 1, "05:00", "faceoff"), 0, 0)
	faceoff.SortOrder = stoppage.SortOrder + 1
	tieA, tieB := located(ev(31, 2, "01:00", "hit"), 1, 1), located(ev(30, 2, "01:00", "giveaway"), 2, 2) // equal sort orders
	in := Input{Game: finalGame(), Events: append(regulationFrame(), faceoff, stoppage, tieA, tieB)}

	tl := build(t, in)

	assert.Equal(t, []int64{1, 20, 10, 2, 3, 30, 31, 4, 5, 6}, eventIDs(tl),
		"stoppage before faceoff by sort order; equal sort orders by event ID")
	for i, e := range tl.Events {
		assert.Equal(t, i, e.Seq)
	}
	assert.Equal(t, int32(300), eventByID(t, tl, 10).GameSecond)
	assert.Equal(t, int32(1260), eventByID(t, tl, 30).GameSecond, "period 2 starts at 1200 s")
	assert.Empty(t, tl.Issues)
}

func TestBuild_KeepsClockOrderAgainstTheFeedSortOrder(t *testing.T) {
	early, late := ev(10, 1, "02:00", "stoppage"), ev(11, 1, "03:00", "stoppage")
	early.SortOrder, late.SortOrder = late.SortOrder, early.SortOrder
	tl := build(t, Input{Game: finalGame(), Events: append(regulationFrame(), early, late)})

	assert.Equal(t, []int64{1, 10, 11, 2, 3, 4, 5, 6}, eventIDs(tl))
	require.Equal(t, []IssueKind{IssueSortOrderConflict}, issueKinds(tl))
	assert.Equal(t, int64(11), tl.Issues[0].EventID)
}

func TestBuild_InputOrderDoesNotChangeTheTimeline(t *testing.T) {
	events := append(regulationFrame(),
		goal(10, 1, "05:00", homeClub, 1, 0), ev(11, 1, "05:00", "faceoff"),
		located(ev(12, 2, "07:00", "hit"), 10, 10), goal(13, 3, "19:00", awayClub, 1, 1))
	shifts := append(fullLines(1, 1, "20:00"), fullLines(101, 2, "20:00")...)
	shifts = append(shifts, // overlapping and repeated shifts of several players
		sh(500, 101, homeClub, RoleSkater, 2, "05:00", "06:00"), sh(501, 201, awayClub, RoleSkater, 2, "05:00", "06:00"),
		sh(502, 102, homeClub, RoleSkater, 1, "00:00", "20:00"), sh(503, 202, awayClub, RoleSkater, 1, "01:00", "02:00"))
	in := Input{Game: finalGame(), Events: events, Shifts: shifts}
	in.Game.HomeScore, in.Game.AwayScore = 1, 1
	want := build(t, in)

	r := rand.New(rand.NewPCG(1, 2))
	for range 5 {
		shuffled := in
		shuffled.Events = append([]RawEvent(nil), in.Events...)
		shuffled.Shifts = append([]RawShift(nil), in.Shifts...)
		r.Shuffle(len(shuffled.Events), func(i, j int) { shuffled.Events[i], shuffled.Events[j] = shuffled.Events[j], shuffled.Events[i] })
		r.Shuffle(len(shuffled.Shifts), func(i, j int) { shuffled.Shifts[i], shuffled.Shifts[j] = shuffled.Shifts[j], shuffled.Shifts[i] })
		assert.Equal(t, want, build(t, shuffled))
	}
}

func TestBuild_EventLocations(t *testing.T) {
	missingShot := ev(10, 1, "01:00", "shot-on-goal")
	stoppage := ev(11, 1, "02:00", "stoppage") // carries no coordinate
	offRink := located(ev(12, 1, "03:00", "hit"), 101, 0)
	offWidth := located(ev(13, 1, "04:00", "hit"), 0, -43)
	edge := located(ev(14, 1, "05:00", "faceoff"), -100, 42)
	edge.Zone = "D"
	in := Input{Game: finalGame(), Events: append(regulationFrame(), missingShot, stoppage, offRink, offWidth, edge)}

	tl := build(t, in)

	for _, id := range []int64{10, 11, 12, 13} {
		assert.Nil(t, eventByID(t, tl, id).Location, "event %d", id)
	}
	assert.Equal(t, &Location{X: -100, Y: 42, Zone: "D"}, eventByID(t, tl, 14).Location)
	assert.Equal(t, []IssueKind{IssueMissingCoordinates, IssueCoordinatesOffRink, IssueCoordinatesOffRink}, issueKinds(tl))
	assert.Equal(t, []int64{10, 12, 13}, []int64{tl.Issues[0].EventID, tl.Issues[1].EventID, tl.Issues[2].EventID})
	assert.Equal(t, 4, tl.Coverage.LocatableEvents, "shot, two hits, faceoff")
	assert.Equal(t, 1, tl.Coverage.LocatedEvents)
}

func TestBuild_DropsEventsItCannotPlace(t *testing.T) {
	garbled := ev(10, 1, "5:6", "hit")
	noPeriod := ev(11, 0, "01:00", "hit")
	late := ev(12, 1, "20:01", "hit")
	in := Input{Game: finalGame(), Events: append(regulationFrame(), garbled, noPeriod, late)}

	tl := build(t, in)

	assert.Equal(t, []int64{1, 2, 3, 4, 5, 6}, eventIDs(tl))
	assert.Equal(t, []Issue{
		{Kind: IssueEventPeriodUnknown, Period: 0, EventID: 11, Detail: "hit in period 0, not in the game; dropped"},
		{Kind: IssueEventClockInvalid, Period: 1, EventID: 10, Detail: `hit at "5:6"; dropped`},
		{Kind: IssueEventOutsidePeriod, Period: 1, EventID: 12, Detail: "hit at 1201 s, after the period's end at 1200 s; dropped"},
	}, tl.Issues)
}

func TestBuild_DecodesSituationAndPenalty(t *testing.T) {
	pen := located(ev(10, 1, "04:00", "penalty"), 5, 5)
	pen.PenaltyTypeCode, pen.PenaltyDescKey, pen.PenaltyMinutes = "MIN", "tripping", ptr(int32(2))
	pen.Situation = ptr(int32(651))
	pen.Players = []Player{{PlayerID: 101, Role: "committedBy"}}
	stop := ev(11, 1, "05:00", "stoppage")
	stop.Reason = "chlg-hm-off-side"
	tl := build(t, Input{Game: finalGame(), Events: append(regulationFrame(), pen, stop)})

	e := eventByID(t, tl, 10)
	assert.Equal(t, &Situation{Code: 651, AwayGoalie: 0, AwaySkaters: 6, HomeSkaters: 5, HomeGoalie: 1}, e.Situation)
	assert.Equal(t, &Penalty{TypeCode: "MIN", DescKey: "tripping", Minutes: 2}, e.Penalty)
	assert.Equal(t, []Player{{PlayerID: 101, Role: "committedBy"}}, e.Players)
	assert.Equal(t, "chlg-hm-off-side", eventByID(t, tl, 11).Reason)
	assert.Nil(t, eventByID(t, tl, 11).Penalty)
}

func TestBuild_RunningScoreCountsGoalEvents(t *testing.T) {
	// The feed's score on goal 12 still counts a goal a later correction
	// removed (a challenge overturned it), so it disagrees with the count.
	in := Input{Game: finalGame(), Events: append(regulationFrame(),
		goal(10, 1, "05:00", homeClub, 1, 0),
		goal(12, 2, "06:00", awayClub, 2, 1),
		located(ev(13, 2, "07:00", "hit"), 0, 0),
		goal(14, 3, "08:00", awayClub, 1, 2),
	)}
	in.Game.HomeScore, in.Game.AwayScore = 1, 2

	tl := build(t, in)

	assert.Equal(t, Score{Home: 1, Away: 0}, eventByID(t, tl, 10).Score)
	assert.Equal(t, Score{Home: 1, Away: 1}, eventByID(t, tl, 12).Score)
	assert.Equal(t, Score{Home: 1, Away: 1}, eventByID(t, tl, 13).Score)
	assert.Equal(t, Score{Home: 1, Away: 2}, eventByID(t, tl, 14).Score)
	require.Equal(t, []IssueKind{IssueEventScoreMismatch}, issueKinds(tl))
	assert.Equal(t, int64(12), tl.Issues[0].EventID)
	assert.Equal(t, FinalScore{Derived: &Score{Home: 1, Away: 2}, Recorded: Score{Home: 1, Away: 2}, Matches: true}, tl.Final)
}

func TestBuild_GoalWithoutClubIsNotCounted(t *testing.T) {
	noClub := goal(10, 1, "05:00", homeClub, 1, 0)
	noClub.OwnerTeamID = nil
	tl := build(t, Input{Game: finalGame(), Events: append(regulationFrame(), noClub)})

	assert.Equal(t, Score{}, eventByID(t, tl, 10).Score)
	assert.Equal(t, []IssueKind{IssueGoalWithoutTeam}, issueKinds(tl))
}

func TestBuild_FinalScoreMismatch(t *testing.T) {
	in := Input{Game: finalGame(), Events: append(regulationFrame(), goal(10, 1, "05:00", homeClub, 1, 0))}
	in.Game.HomeScore, in.Game.AwayScore = 2, 0

	tl := build(t, in)
	assert.Equal(t, FinalScore{Derived: &Score{Home: 1}, Recorded: Score{Home: 2}}, tl.Final)
	assert.Equal(t, []IssueKind{IssueFinalScoreMismatch}, issueKinds(tl))

	in.Game.State = "LIVE"
	in.Game.LastPeriod = 1
	in.Events = []RawEvent{ev(1, 1, "00:00", "period-start"), goal(10, 1, "05:00", homeClub, 1, 0)}
	live := build(t, in)
	assert.False(t, live.Final.Matches)
	assert.Empty(t, live.Issues, "a game in progress is not compared")
}

func TestBuild_GoalHighlights(t *testing.T) {
	withClip := goal(10, 1, "01:00", homeClub, 1, 0)
	withClip.HighlightClipID, withClip.HighlightURL = ptr(int64(111)), "https://clips/111"
	fromTable := goal(11, 1, "02:00", homeClub, 2, 0)
	conflicting := goal(12, 1, "03:00", homeClub, 3, 0)
	conflicting.HighlightClipID, conflicting.HighlightURL = ptr(int64(333)), "https://clips/333"
	none := goal(13, 1, "04:00", homeClub, 4, 0)
	hit := located(ev(14, 1, "05:00", "hit"), 0, 0)
	in := Input{Game: finalGame(), Events: append(regulationFrame(), withClip, fromTable, conflicting, none, hit),
		Highlights: []RawHighlight{
			{EventID: 11, PlayerID: 101, Period: 1, Clock: "02:00", ClipID: ptr(int64(222)), URL: "https://clips/222"},
			{EventID: 12, PlayerID: 101, Period: 1, Clock: "03:00", ClipID: ptr(int64(334)), URL: "https://clips/334"},
			{EventID: 13, PlayerID: 101, Period: 1, Clock: "04:00"}, // a row without a clip
			{EventID: 14, PlayerID: 101, Period: 1, Clock: "05:00", URL: "https://clips/x"},
		}}
	in.Game.HomeScore = 4

	tl := build(t, in)

	type hl struct {
		status HighlightStatus
		url    string
		clip   *int64
	}
	got := func(id int64) hl {
		e := eventByID(t, tl, id)
		return hl{e.Highlight, e.HighlightURL, e.HighlightClipID}
	}
	assert.Equal(t, hl{HighlightAvailable, "https://clips/111", ptr(int64(111))}, got(10))
	assert.Equal(t, hl{HighlightAvailable, "https://clips/222", ptr(int64(222))}, got(11))
	assert.Equal(t, hl{HighlightAvailable, "https://clips/333", ptr(int64(333))}, got(12), "the play by play wins a conflict")
	assert.Equal(t, hl{HighlightUnavailable, "", nil}, got(13))
	assert.Equal(t, hl{HighlightNotApplicable, "", nil}, got(14))
	assert.Equal(t, []IssueKind{IssueHighlightConflict, IssueHighlightWithoutGoal}, issueKinds(tl))
	assert.Equal(t, []int64{12, 14}, []int64{tl.Issues[0].EventID, tl.Issues[1].EventID})
	assert.Equal(t, "play by play clip 333, goal highlight clip 334; play by play kept", tl.Issues[0].Detail)
	assert.Equal(t, 4, tl.Coverage.Goals)
	assert.Equal(t, 3, tl.Coverage.GoalHighlights)
}

func TestBuild_HighlightConflictWithoutAPlayByPlayURL(t *testing.T) {
	g := goal(10, 1, "01:00", homeClub, 1, 0)
	g.HighlightClipID = ptr(int64(111)) // an ID but no URL
	in := Input{Game: finalGame(), Events: append(regulationFrame(), g),
		Highlights: []RawHighlight{{EventID: 10, PlayerID: 101, Period: 1, Clock: "01:00", ClipID: ptr(int64(222)), URL: "https://clips/222"}}}
	in.Game.HomeScore = 1

	tl := build(t, in)

	e := eventByID(t, tl, 10)
	assert.Equal(t, "https://clips/222", e.HighlightURL)
	assert.Equal(t, ptr(int64(222)), e.HighlightClipID)
	assert.Equal(t, []Issue{{Kind: IssueHighlightConflict, Period: 1, EventID: 10,
		Detail: "play by play clip 111, goal highlight clip 222; goal highlight kept, the play by play has no URL"}}, tl.Issues)
}

func TestBuild_HighlightConflictWithoutAnyURL(t *testing.T) {
	g := goal(10, 1, "01:00", homeClub, 1, 0)
	g.HighlightClipID = ptr(int64(111)) // an ID but no URL
	in := Input{Game: finalGame(), Events: append(regulationFrame(), g),
		Highlights: []RawHighlight{{EventID: 10, PlayerID: 101, Period: 1, Clock: "01:00", ClipID: ptr(int64(222))}}}
	in.Game.HomeScore = 1

	tl := build(t, in)

	e := eventByID(t, tl, 10)
	assert.Equal(t, HighlightUnavailable, e.Highlight)
	assert.Empty(t, e.HighlightURL)
	assert.Nil(t, e.HighlightClipID)
	assert.Equal(t, []Issue{{Kind: IssueHighlightConflict, Period: 1, EventID: 10,
		Detail: "play by play clip 111, goal highlight clip 222; neither has a URL, no clip kept"}}, tl.Issues)
}

func TestBuild_HighlightOfADroppedGoal(t *testing.T) {
	late := goal(10, 1, "20:30", homeClub, 1, 0)
	in := Input{Game: finalGame(), Events: append(regulationFrame(), late),
		Highlights: []RawHighlight{
			{EventID: 10, PlayerID: 101, Period: 1, Clock: "20:30", URL: "https://clips/1"},
			{EventID: 99, PlayerID: 101, Period: 1, Clock: "05:00", URL: "https://clips/2"},
		}}

	tl := build(t, in)

	assert.Equal(t, []Issue{
		{Kind: IssueEventOutsidePeriod, Period: 1, EventID: 10, Detail: "goal at 1230 s, after the period's end at 1200 s; dropped"},
		{Kind: IssueHighlightWithoutGoal, Period: 1, EventID: 10, PlayerID: 101,
			Detail: "goal highlight row of a goal event dropped from the timeline; ignored"},
		{Kind: IssueHighlightWithoutGoal, Period: 1, EventID: 99, PlayerID: 101,
			Detail: "goal highlight row without a goal event; ignored"},
	}, tl.Issues)
}

func TestBuild_WithoutPlayByPlay(t *testing.T) {
	in := Input{Game: finalGame(), Shifts: fullLines(1, 1, "20:00")}
	in.Game.HomeScore = 3

	tl := build(t, in)

	assert.Empty(t, tl.Events)
	require.Len(t, tl.Periods, 3, "the final game's header names three periods")
	assert.Equal(t, []Gap{
		{Kind: GapNoShiftChart, Period: 2, Start: 0, End: 1200},
		{Kind: GapNoShiftChart, Period: 3, Start: 0, End: 1200},
		{Kind: GapNoPlayByPlay, Period: 1, Start: 0, End: 1200},
		{Kind: GapNoPlayByPlay, Period: 2, Start: 0, End: 1200},
		{Kind: GapNoPlayByPlay, Period: 3, Start: 0, End: 1200},
	}, tl.Gaps)
	assert.Equal(t, FinalScore{Recorded: Score{Home: 3}}, tl.Final, "nothing derived, nothing compared")
	assert.Empty(t, tl.Issues)
}
