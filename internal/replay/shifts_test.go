package replay

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shiftsOf lists one player's normalized shifts as [start, end] pairs.
func shiftsOf(tl Timeline, player int64) [][2]int32 {
	out := [][2]int32{}
	for _, s := range tl.Shifts {
		if s.PlayerID == player {
			out = append(out, [2]int32{s.Start, s.End})
		}
	}
	return out
}

func TestBuild_MergesDuplicateAndOverlappingShifts(t *testing.T) {
	shifts := []RawShift{
		sh(1, 101, homeClub, RoleSkater, 1, "01:00", "02:00"),
		sh(2, 101, homeClub, RoleSkater, 1, "01:00", "02:00"), // exact repeat
		sh(3, 101, homeClub, RoleSkater, 1, "05:00", "05:50"),
		sh(4, 101, homeClub, RoleSkater, 1, "05:40", "06:10"), // a correction overlapping shift 3
		sh(5, 101, homeClub, RoleSkater, 1, "06:10", "07:00"), // touches the merged shift: kept apart
		sh(6, homeGoalie, homeClub, RoleGoalie, 1, "00:00", "20:00"),
		sh(7, homeGoalie, homeClub, RoleGoalie, 1, "00:00", "19:10"), // contained
	}
	tl := build(t, Input{Game: finalGame(), Events: regulationFrame(), Shifts: shifts})

	assert.Equal(t, [][2]int32{{60, 120}, {300, 370}, {370, 420}}, shiftsOf(tl, 101))
	assert.Equal(t, [][2]int32{{0, 1200}}, shiftsOf(tl, homeGoalie))
	var kinds []IssueKind
	for _, i := range tl.Issues {
		if i.Kind != IssueCrowdedIce {
			kinds = append(kinds, i.Kind)
		}
	}
	assert.ElementsMatch(t, []IssueKind{IssueDuplicateShift, IssueOverlappingShift, IssueOverlappingShift}, kinds)
	assert.Equal(t, 4, tl.Coverage.Shifts)
}

func TestBuild_DropsAndClampsUnusableShifts(t *testing.T) {
	g := overtimeGame()
	events := append(regulationFrame(), ev(7, 4, "00:00", "period-start"),
		goal(8, 4, "02:13", homeClub, 1, 0), ev(9, 4, "02:13", "period-end"))
	shifts := []RawShift{
		sh(1, 101, homeClub, RoleSkater, 4, "01:30", "02:40"), // past the overtime goal: cut
		sh(2, 102, homeClub, RoleSkater, 4, "02:20", "02:50"), // starts after it: dropped
		sh(3, 103, homeClub, RoleSkater, 1, "03:00", "03:00"), // no length
		sh(4, 104, homeClub, RoleSkater, 1, "3:0", "04:00"),   // garbled clock
		sh(5, 105, homeClub, RoleUnknown, 1, "01:00", "02:00"),
		sh(6, 301, 30, RoleSkater, 1, "01:00", "02:00"),       // a club that did not play
		sh(7, 201, awayClub, RoleSkater, 5, "00:00", "00:10"), // the game ended in overtime
		sh(8, 202, awayClub, RoleSkater, 9, "00:00", "00:10"), // no such period
	}
	tl := build(t, Input{Game: g, Events: events, Shifts: shifts})

	require.Equal(t, []Shift{{PlayerID: 101, TeamID: homeClub, Role: RoleSkater, Period: 4, Start: 90, End: 133}}, tl.Shifts)
	// Sorted by period, then player.
	assert.Equal(t, []IssueKind{
		IssueShiftClockInvalid, IssueShiftClockInvalid, IssueShiftPlayerNotInBoxScore, IssueShiftForeignClub,
		IssueShiftClamped, IssueShiftClamped, IssueShiftOutsidePeriod, IssueShiftOutsidePeriod,
	}, issueKinds(tl))
	assert.Equal(t, []int64{103, 104, 105, 301, 101, 102, 201, 202}, func() []int64 {
		ids := []int64{}
		for _, i := range tl.Issues {
			ids = append(ids, i.PlayerID)
		}
		return ids
	}())
	assert.Contains(t, tl.Issues[4].Detail, "cut")
	assert.Contains(t, tl.Issues[5].Detail, "dropped")
	assert.Len(t, tl.Periods, 4, "shifts in periods 5 and 9 add no period to a final game")
}

func TestBuild_SegmentsCoverThePeriodAndRecordGaps(t *testing.T) {
	g := finalGame()
	g.LastPeriod = 2
	events := append(periodFrame(1, 1, "20:00"), periodFrame(3, 2, "20:00")...)
	shifts := []RawShift{
		// The away club appears at 0:10; the home club leaves the ice
		// between 10:00 and 10:05 in the chart.
		sh(1, 101, homeClub, RoleSkater, 1, "00:00", "10:00"),
		sh(2, homeGoalie, homeClub, RoleGoalie, 1, "00:00", "10:00"),
		sh(3, 102, homeClub, RoleSkater, 1, "10:05", "20:00"),
		sh(4, homeGoalie, homeClub, RoleGoalie, 1, "10:05", "20:00"),
		sh(5, 201, awayClub, RoleSkater, 1, "00:10", "20:00"),
		sh(6, awayGoalie, awayClub, RoleGoalie, 1, "00:10", "20:00"),
	}
	tl := build(t, Input{Game: g, Events: events, Shifts: shifts})

	away := OnIce{Skaters: []int64{201}, Goalies: []int64{awayGoalie}}
	none := OnIce{Skaters: []int64{}, Goalies: []int64{}}
	assert.Equal(t, []Segment{
		{Period: 1, Start: 0, End: 10, Home: OnIce{Skaters: []int64{101}, Goalies: []int64{homeGoalie}}, Away: none},
		{Period: 1, Start: 10, End: 600, Home: OnIce{Skaters: []int64{101}, Goalies: []int64{homeGoalie}}, Away: away},
		{Period: 1, Start: 600, End: 605, Home: none, Away: away},
		{Period: 1, Start: 605, End: 1200, Home: OnIce{Skaters: []int64{102}, Goalies: []int64{homeGoalie}}, Away: away},
	}, tl.Segments)
	homeTeam, awayTeam := int64(homeClub), int64(awayClub)
	assert.Equal(t, []Gap{
		{Kind: GapClubOffIce, Period: 1, Start: 600, End: 605, TeamID: &homeTeam},
		{Kind: GapClubOffIce, Period: 1, Start: 0, End: 10, TeamID: &awayTeam},
		{Kind: GapNoShiftChart, Period: 2, Start: 0, End: 1200},
	}, tl.Gaps)
	assert.True(t, tl.Periods[0].ShiftChart)
	assert.False(t, tl.Periods[1].ShiftChart)
	assert.Equal(t, int32(1185), tl.Coverage.OnIceSeconds)
	assert.Equal(t, int32(2400), tl.Coverage.TimedSeconds)
}

func TestBuild_ReportsCrowdedIceOncePerStretch(t *testing.T) {
	shifts := fullLines(1, 1, "20:00")
	// A sixth skater over a slow change, then a second goalie.
	shifts = append(shifts,
		sh(100, 106, homeClub, RoleSkater, 1, "05:00", "05:02"),
		sh(101, 107, homeClub, RoleSkater, 1, "05:01", "05:03"),
		sh(102, 199, homeClub, RoleGoalie, 1, "09:00", "09:01"),
	)
	events := append(regulationFrame()[:2], periodFrame(3, 2, "20:00")...)
	events = append(events, periodFrame(5, 3, "20:00")...)
	tl := build(t, Input{Game: finalGame(), Events: events, Shifts: shifts})

	var crowded []Issue
	for _, i := range tl.Issues {
		if i.Kind == IssueCrowdedIce {
			crowded = append(crowded, i)
		}
	}
	require.Len(t, crowded, 2)
	assert.Equal(t, int64(homeClub), crowded[0].TeamID)
	assert.Contains(t, crowded[0].Detail, "300-303 s")
	assert.Contains(t, crowded[1].Detail, "540-541 s")
}

func TestBuild_EventSegmentAtALineChange(t *testing.T) {
	// The home club changes 101 for 106 at 05:00, when a goal and the
	// following faceoff share the clock.
	shifts := fullLines(1, 1, "20:00")
	shifts[0].End = "05:00"
	shifts = append(shifts, sh(100, 106, homeClub, RoleSkater, 1, "05:00", "20:00"))
	g := finalGame()
	g.HomeScore = 1
	events := append(regulationFrame(),
		goal(10, 1, "05:00", homeClub, 1, 0), located(ev(11, 1, "05:00", "faceoff"), 0, 0),
		located(ev(12, 1, "00:00", "faceoff"), 0, 0), located(ev(13, 1, "02:00", "hit"), 0, 0))
	tl := build(t, Input{Game: g, Events: events, Shifts: shifts})

	onIce := func(id int64) []int64 {
		e := eventByID(t, tl, id)
		require.GreaterOrEqual(t, e.Segment, 0, "event %d", id)
		return tl.Segments[e.Segment].Home.Skaters
	}
	before := []int64{101, 102, 103, 104, 105}
	after := []int64{102, 103, 104, 105, 106}
	assert.Equal(t, before, onIce(10), "the goal belongs to the line that scored it")
	assert.Equal(t, after, onIce(11), "the faceoff after it to the line that came on")
	assert.Equal(t, before, onIce(12))
	assert.Equal(t, before, onIce(13))
	assert.Equal(t, after, onIce(2), "the period end belongs to the last segment")
	assert.Equal(t, -1, eventByID(t, tl, 3).Segment, "period 2 has no shift chart")
}

func TestBuild_ShiftInTheShootoutIsDropped(t *testing.T) {
	in := shootoutInput()
	in.Shifts = []RawShift{sh(1, 101, homeClub, RoleSkater, 5, "00:00", "00:10")}
	tl := build(t, in)

	assert.Empty(t, tl.Shifts)
	assert.Equal(t, []IssueKind{IssueShiftOutsidePeriod}, issueKinds(tl))
}

func TestBuild_GameInProgressTakesPeriodsFromItsShifts(t *testing.T) {
	g := finalGame()
	g.State, g.LastPeriod = "LIVE", 1
	shifts := []RawShift{
		sh(1, 101, homeClub, RoleSkater, 1, "18:00", "20:00"),
		sh(2, 102, homeClub, RoleSkater, 2, "00:00", "00:40"), // the feed has not reached period 2
	}
	tl := build(t, Input{Game: g, Events: periodFrame(1, 1, "20:00"), Shifts: shifts})

	require.Len(t, tl.Periods, 2)
	assert.Equal(t, Period{Number: 2, Type: PeriodRegulation, Start: 1200, End: 40, Length: 1200, ShiftChart: true}, tl.Periods[1],
		"the period in progress ends at its latest shift end")
	assert.Equal(t, [][2]int32{{0, 40}}, shiftsOf(tl, 102))
	assert.Empty(t, tl.Issues)
}
