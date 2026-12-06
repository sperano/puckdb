package replay

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// overtimeGame is a final regular-season game decided in overtime.
func overtimeGame() Game {
	g := finalGame()
	g.LastPeriod, g.LastPeriodType = 4, PeriodOvertime
	g.HomeScore, g.AwayScore = 1, 0
	return g
}

func TestBuild_OvertimeEndsAtItsPeriodEnd(t *testing.T) {
	events := append(regulationFrame(), ev(7, 4, "00:00", "period-start"),
		goal(8, 4, "02:13", homeClub, 1, 0), ev(9, 4, "02:13", "period-end"))
	tl := build(t, Input{Game: overtimeGame(), Events: events})

	assert.Equal(t, []Period{
		{Number: 1, Type: PeriodRegulation, Start: 0, End: 1200, Length: 1200},
		{Number: 2, Type: PeriodRegulation, Start: 1200, End: 1200, Length: 1200},
		{Number: 3, Type: PeriodRegulation, Start: 2400, End: 1200, Length: 1200},
		{Number: 4, Type: PeriodOvertime, Start: 3600, End: 133, Length: 300},
	}, tl.Periods)
	assert.Equal(t, int32(3733), tl.Duration)
	assert.Equal(t, int32(3733), eventByID(t, tl, 8).GameSecond)
	assert.Equal(t, int32(3733), tl.Coverage.TimedSeconds)
	assert.True(t, tl.Final.Matches)
	assert.Empty(t, tl.Issues)
}

func TestBuild_FinalOvertimeWithoutPeriodEndEndsAtItsLastEvent(t *testing.T) {
	events := append(regulationFrame(), ev(7, 4, "00:00", "period-start"), goal(8, 4, "02:13", homeClub, 1, 0))
	tl := build(t, Input{Game: overtimeGame(), Events: events})

	require.Len(t, tl.Periods, 4)
	assert.Equal(t, int32(133), tl.Periods[3].End)
	require.Equal(t, []IssueKind{IssuePeriodEndMissing}, issueKinds(tl))
	assert.Equal(t, int32(4), tl.Issues[0].Period)
}

func TestBuild_RegulationWithoutPeriodEndTakesItsLength(t *testing.T) {
	events := regulationFrame()[:5] // period 3 has no period-end
	tl := build(t, Input{Game: finalGame(), Events: events})

	assert.Equal(t, int32(1200), tl.Periods[2].End)
	assert.Equal(t, []IssueKind{IssuePeriodEndMissing}, issueKinds(tl))
}

func TestBuild_PeriodEndAfterTheNominalLengthIsCapped(t *testing.T) {
	events := regulationFrame()
	events[1].Clock = "20:30" // period 1's period-end
	tl := build(t, Input{Game: finalGame(), Events: events})

	assert.Equal(t, Period{Number: 1, Type: PeriodRegulation, Start: 0, End: 1200, Length: 1200}, tl.Periods[0])
	assert.Equal(t, int32(1200), tl.Periods[1].Start)
	assert.Equal(t, int32(3600), tl.Duration)
	assert.Equal(t, []Issue{{Kind: IssueEventOutsidePeriod, Period: 1, EventID: 2,
		Detail: "period-end at 1230 s, after the period's end at 1200 s; dropped"}}, tl.Issues,
		"the period-end event itself lies past the capped end")
}

func TestBuild_PlayoffOvertimeIsTwentyMinutes(t *testing.T) {
	g := overtimeGame()
	g.GameType = "playoffs"
	g.LastPeriod = 5
	events := append(regulationFrame(), periodFrame(7, 4, "20:00")...)
	events = append(events, ev(9, 5, "00:00", "period-start"), goal(10, 5, "11:40", homeClub, 1, 0), ev(11, 5, "11:40", "period-end"))
	for i := range events {
		if events[i].Period == 5 {
			events[i].PeriodType = PeriodOvertime // the fixture's period 5 is a shootout otherwise
		}
	}
	tl := build(t, Input{Game: g, Events: events})

	require.Len(t, tl.Periods, 5)
	assert.Equal(t, Period{Number: 4, Type: PeriodOvertime, Start: 3600, End: 1200, Length: 1200}, tl.Periods[3])
	assert.Equal(t, Period{Number: 5, Type: PeriodOvertime, Start: 4800, End: 700, Length: 1200}, tl.Periods[4])
}

func TestBuild_PeriodTypesWithoutEvents(t *testing.T) {
	g := finalGame()
	g.LastPeriod, g.LastPeriodType = 5, PeriodShootout
	tl := build(t, Input{Game: g})

	var types []PeriodType
	for _, p := range tl.Periods {
		types = append(types, p.Type)
	}
	assert.Equal(t, []PeriodType{PeriodRegulation, PeriodRegulation, PeriodRegulation, PeriodOvertime, PeriodShootout}, types)
	assert.Equal(t, int32(3900), tl.Duration)
}

func TestBuild_GameInProgressEndsAtItsLatestEvent(t *testing.T) {
	g := finalGame()
	g.State, g.LastPeriod = "LIVE", 2
	events := append(periodFrame(1, 1, "20:00"), ev(3, 2, "00:00", "period-start"), located(ev(4, 2, "07:30", "hit"), 0, 0))
	tl := build(t, Input{Game: g, Events: events})

	require.Len(t, tl.Periods, 2)
	assert.Equal(t, int32(450), tl.Periods[1].End)
	assert.Equal(t, int32(1650), tl.Duration)
	assert.Empty(t, tl.Issues)
}

// shootoutInput is a 2-1 shootout win for the away club after a 1-1 tie.
func shootoutInput() Input {
	g := finalGame()
	g.LastPeriod, g.LastPeriodType = 5, PeriodShootout
	g.HomeScore, g.AwayScore = 1, 2
	events := append(regulationFrame(), goal(10, 1, "05:00", homeClub, 1, 0), goal(11, 2, "05:00", awayClub, 1, 1))
	events = append(events, periodFrame(20, 4, "05:00")...)
	so := func(id int64, kind string, club int64) RawEvent {
		e := located(ev(id, 5, "00:00", kind), 70, 0)
		e.OwnerTeamID = ptr(club)
		if kind == "goal" {
			e.HomeScore, e.AwayScore = ptr(int32(1)), ptr(int32(1)) // the feed keeps the tie
		}
		return e
	}
	events = append(events, ev(30, 5, "00:00", "period-start"),
		so(31, "goal", homeClub), so(32, "goal", awayClub), so(33, "shot-on-goal", homeClub),
		so(34, "goal", awayClub), ev(35, 5, "00:00", "shootout-complete"), ev(36, 5, "00:00", "game-end"))
	return Input{Game: g, Events: events, Shootout: []Attempt{
		{Sequence: 1, PlayerID: 101, TeamID: homeClub, ShotType: "wrist", Goal: true},
		{Sequence: 2, PlayerID: 201, TeamID: awayClub, ShotType: "snap", Goal: true},
		{Sequence: 3, PlayerID: 102, TeamID: homeClub, ShotType: "wrist"},
		{Sequence: 4, PlayerID: 202, TeamID: awayClub, ShotType: "wrist", Goal: true, GameWinner: true},
	}}
}

func TestBuild_Shootout(t *testing.T) {
	in := shootoutInput()
	for i := range in.Events {
		if in.Events[i].EventID == 33 {
			in.Events[i].Clock = "01:23" // untimed: any clock the feed stores is read as 0
		}
	}
	tl := build(t, in)

	so := tl.Periods[4]
	assert.Equal(t, Period{Number: 5, Type: PeriodShootout, Start: 3900, End: 0, Length: 0}, so)
	assert.Equal(t, int32(3900), tl.Duration)
	for _, id := range []int64{31, 32, 33, 34, 35, 36} {
		e := eventByID(t, tl, id)
		assert.Equal(t, int32(0), e.Clock)
		assert.Equal(t, int32(3900), e.GameSecond, "the shootout sits at the end of the timed periods")
		assert.Equal(t, Score{Home: 1, Away: 1}, e.Score, "a shootout goal leaves the score")
		assert.Equal(t, -1, e.Segment)
	}
	assert.Equal(t, []int64{31, 32, 33, 34}, eventIDs(tl)[len(tl.Events)-6:len(tl.Events)-2], "shootout order is the feed's sort order")
	assert.Equal(t, FinalScore{Derived: &Score{Home: 1, Away: 2}, Recorded: Score{Home: 1, Away: 2}, Shootout: Score{Home: 1, Away: 2}, Matches: true}, tl.Final)
	assert.Equal(t, in.Shootout, tl.Shootout)
	assert.Empty(t, tl.Issues)
}

func TestBuild_ShootoutWinnerFlagWinsOverTheGoalCount(t *testing.T) {
	in := shootoutInput()
	// A stored correction flags the home club's attempt as the winner.
	in.Shootout[0].GameWinner, in.Shootout[3].GameWinner = true, false
	tl := build(t, in)

	assert.Equal(t, &Score{Home: 2, Away: 1}, tl.Final.Derived)
	assert.Equal(t, []IssueKind{IssueFinalScoreMismatch}, issueKinds(tl))
}

func TestBuild_ShootoutFromPlayByPlayWithoutAttempts(t *testing.T) {
	in := shootoutInput()
	in.Shootout = nil
	tl := build(t, in)

	assert.Equal(t, Score{Home: 1, Away: 2}, tl.Final.Shootout)
	assert.Equal(t, &Score{Home: 1, Away: 2}, tl.Final.Derived)
	assert.Empty(t, tl.Shootout)
	assert.Empty(t, tl.Issues)
}

func TestBuild_ShootoutAttemptsDisagreeingWithThePlayByPlay(t *testing.T) {
	in := shootoutInput()
	in.Shootout = append(in.Shootout, Attempt{Sequence: 5, PlayerID: 103, TeamID: homeClub, ShotType: "wrist"})
	tl := build(t, in)

	assert.Equal(t, []IssueKind{IssueShootoutMismatch}, issueKinds(tl))
	assert.Equal(t, Score{Home: 1, Away: 2}, tl.Final.Shootout, "the attempts stay the source")
}

func TestBuild_RefusesAGameAboveTheBounds(t *testing.T) {
	for name, in := range map[string]Input{
		"events":     {Game: finalGame(), Events: make([]RawEvent, MaxEvents+1)},
		"shifts":     {Game: finalGame(), Shifts: make([]RawShift, MaxShifts+1)},
		"highlights": {Game: finalGame(), Highlights: make([]RawHighlight, MaxHighlights+1)},
		"attempts":   {Game: finalGame(), Shootout: make([]Attempt, MaxAttempts+1)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Build(in)
			assert.True(t, errors.Is(err, ErrTooLarge), "err = %v", err)
		})
	}
	_, err := Build(Input{Game: finalGame(), Events: make([]RawEvent, MaxEvents)})
	assert.NoError(t, err, "the bound itself is accepted")
}
