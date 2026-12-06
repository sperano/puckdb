package chemistry

import (
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/replay"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testPlayer = 11
	testMate   = 12
	testHome   = 1
	testAway   = 2
)

func TestExploreTogetherApartContextAndOverlappingShifts(t *testing.T) {
	timeline := chemistryTimeline(t, 101, true)
	result, err := Explore(Request{PlayerID: testPlayer, Season: 20252026,
		AsOf: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Limit: DefaultLimit}, []replay.Timeline{timeline}, 1)
	require.NoError(t, err)
	edge := edgeFor(t, result, testMate)
	assert.Equal(t, int64(testMate), edge.TeammateID)
	assert.Equal(t, 20, edge.Together.TOISeconds, "overlapping mate shifts are their union")
	assert.Equal(t, 20, edge.PlayerApart.TOISeconds)
	assert.Equal(t, 20, edge.TeammateApart.TOISeconds)
	assert.Equal(t, 1, edge.GamesTogether)
	assert.Equal(t, 1, edge.Together.GoalsFor)
	assert.Equal(t, 1, edge.PlayerApart.GoalsAgainst)
	assert.Equal(t, 1, edge.TeammateApart.ShotAttemptsFor)
	assert.Equal(t, 1, edge.OffensiveStarts)
	assert.Equal(t, 1, edge.DefensiveStarts)
	assert.Equal(t, 1, edge.NeutralStarts)
	assert.InDelta(t, .5, edge.SharedTOIShare, 1e-9)
	assert.InDelta(t, 1.0, edge.HomeTOIShare, 1e-9)
	assert.Equal(t, int64(21), edge.TopOpponentID, "stable tie break")
	assert.Equal(t, 20, edge.TopOpponentSeconds)
	assert.Equal(t, "low", edge.Sample)
	assertRate(t, edge.Together.GoalsForPer60, 180)
	assertRate(t, edge.Together.GoalsAgainstPer60, 0)
	assertRate(t, edge.Together.ShotAttemptsForPer60, 180)
	assertRate(t, edge.Together.ShotAttemptsAgainstPer60, 0)
	assertRate(t, edge.PlayerApart.GoalsAgainstPer60, 180)
	assertRate(t, edge.PlayerApart.ShotAttemptsAgainstPer60, 180)
	assertRate(t, edge.NetGoalRateDifference, 360)
	assertRate(t, edge.NetGoalRateLow95, -138.93)
	assertRate(t, edge.NetGoalRateHigh95, 858.93)
	assert.Equal(t, []int64{13, 12, 14}, edgeIDs(result.Edges), "shared time then teammate ID")
	assert.Equal(t, "even strength (5v5, 4v4 and 3v3; both goalies in)", result.Strength)
	assert.Contains(t, result.Interpretation, "causal teammate effects")
}

func TestExplorePartialCoverageKeepsTOIButNotRateDenominator(t *testing.T) {
	withEvents := chemistryTimeline(t, 101, true)
	withoutEvents := chemistryTimeline(t, 102, false)
	result, err := Explore(Request{PlayerID: testPlayer, Season: 20252026,
		AsOf: time.Now(), Limit: DefaultLimit}, []replay.Timeline{withEvents, withoutEvents}, 3)
	require.NoError(t, err)
	edge := edgeFor(t, result, testMate)
	assert.Equal(t, 40, edge.Together.TOISeconds)
	assert.Equal(t, 20, edge.Together.RateSeconds)
	assert.Equal(t, Coverage{EligibleGames: 3, TimelineGames: 2, ShiftCoveredGames: 2,
		EventCoveredGames: 1, EventGapGames: 1, Partial: true}, result.Coverage)
}

func TestExploreCountsEventCoverageWhenPlayerAbsent(t *testing.T) {
	withPlayer := chemistryTimeline(t, 101, true)
	withoutPlayer := replay.Timeline{
		Game:     replay.Game{ID: 102, HomeTeamID: testHome, AwayTeamID: testAway},
		Events:   []replay.Event{{Type: "period-end"}},
		Segments: []replay.Segment{{Home: replay.OnIce{Skaters: []int64{13}}, Away: replay.OnIce{Skaters: []int64{21}}}},
	}
	result, err := Explore(Request{PlayerID: testPlayer, Season: 20252026,
		AsOf: time.Now(), Limit: DefaultLimit}, []replay.Timeline{withPlayer, withoutPlayer}, 2)
	require.NoError(t, err)
	assert.Equal(t, Coverage{EligibleGames: 2, TimelineGames: 2, ShiftCoveredGames: 1,
		EventCoveredGames: 2, Partial: true}, result.Coverage)
}

func TestRateWithoutDenominatorIsUnavailable(t *testing.T) {
	assert.Nil(t, rate(1, 0))
}

func TestExploreReportsShiftChartGapsWithoutDroppingUsableTOI(t *testing.T) {
	timeline := chemistryTimeline(t, 101, true)
	timeline.Gaps = append(timeline.Gaps, replay.Gap{Kind: replay.GapNoShiftChart, Period: 2, Start: 0, End: 1200})
	result, err := Explore(Request{PlayerID: testPlayer, Season: 20252026,
		AsOf: time.Now(), Limit: DefaultLimit}, []replay.Timeline{timeline}, 1)
	require.NoError(t, err)
	assert.Equal(t, 20, edgeFor(t, result, testMate).Together.TOISeconds)
	assert.Equal(t, Coverage{EligibleGames: 1, TimelineGames: 1, EventCoveredGames: 1,
		ShiftGapGames: 1, Partial: true}, result.Coverage)
}

func TestExploreCountsCoveredGameWithoutEvenStrengthTime(t *testing.T) {
	timeline := replay.Timeline{
		Game:   replay.Game{ID: 101, HomeTeamID: testHome, AwayTeamID: testAway},
		Events: []replay.Event{{Type: "period-end"}},
		Segments: []replay.Segment{{Start: 0, End: 10,
			Home: replay.OnIce{Skaters: []int64{testPlayer, 13}},
			Away: replay.OnIce{Skaters: []int64{21, 22}}}},
	}
	result, err := Explore(Request{PlayerID: testPlayer, Season: 20252026,
		AsOf: time.Now(), Limit: DefaultLimit}, []replay.Timeline{timeline}, 1)
	require.NoError(t, err)
	assert.Empty(t, result.Edges)
	assert.Equal(t, Coverage{EligibleGames: 1, TimelineGames: 1, ShiftCoveredGames: 1,
		EventCoveredGames: 1}, result.Coverage)
}

func TestExploreOrdersAndLimitsEdges(t *testing.T) {
	timeline := chemistryTimeline(t, 101, true)
	result, err := Explore(Request{PlayerID: testPlayer, Season: 20252026,
		AsOf: time.Now(), Limit: 1}, []replay.Timeline{timeline}, 1)
	require.NoError(t, err)
	assert.Equal(t, []int64{13}, edgeIDs(result.Edges))
	assert.NotContains(t, edgeIDs(result.Edges), int64(15), "teammate with no shared time")
}

func TestFinishEdgeSampleThreshold(t *testing.T) {
	for _, tc := range []struct {
		name    string
		seconds int
		want    string
	}{{"at threshold", LowSampleSeconds, "ok"}, {"below threshold", LowSampleSeconds - 1, "low"}} {
		t.Run(tc.name, func(t *testing.T) {
			acc := accumulator{edge: Edge{Together: Split{TOISeconds: tc.seconds, RateSeconds: tc.seconds},
				PlayerApart: Split{RateSeconds: tc.seconds}}, games: map[int64]bool{}, opponents: map[int64]int{}}
			finishEdge(&acc)
			assert.Equal(t, tc.want, acc.edge.Sample)
		})
	}
}

func TestExploreRejectsInvalidRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  Request
		want string
	}{
		{"player", Request{Season: 20252026, Limit: DefaultLimit}, "chemistry: player and season are required"},
		{"season", Request{PlayerID: testPlayer, Limit: DefaultLimit}, "chemistry: player and season are required"},
		{"limit below minimum", Request{PlayerID: testPlayer, Season: 20252026}, "chemistry: limit must be between 1 and 30"},
		{"limit above maximum", Request{PlayerID: testPlayer, Season: 20252026, Limit: MaxLimit + 1}, "chemistry: limit must be between 1 and 30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Explore(tc.req, nil, 0)
			assert.EqualError(t, err, tc.want)
		})
	}
}

func chemistryTimeline(t *testing.T, gameID int64, events bool) replay.Timeline {
	t.Helper()
	in := replay.Input{Game: replay.Game{ID: gameID, Season: 20252026, GameType: "regular_season",
		State: "FINAL", LastPeriod: 1, LastPeriodType: replay.PeriodRegulation,
		MaxRegulationPeriods: 1, HomeTeamID: testHome, AwayTeamID: testAway}}
	in.Shifts = append(in.Shifts,
		rawShift(1, testPlayer, testHome, replay.RoleSkater, "00:00", "00:40"),
		rawShift(2, testMate, testHome, replay.RoleSkater, "00:00", "00:15"),
		rawShift(3, testMate, testHome, replay.RoleSkater, "00:10", "00:20"),
		rawShift(4, testMate, testHome, replay.RoleSkater, "00:40", "01:00"),
		rawShift(5, 13, testHome, replay.RoleSkater, "00:00", "01:00"),
		rawShift(6, 14, testHome, replay.RoleSkater, "00:20", "00:40"),
		rawShift(7, 15, testHome, replay.RoleSkater, "00:40", "01:00"),
		rawShift(8, 19, testHome, replay.RoleGoalie, "00:00", "01:00"),
		rawShift(9, 21, testAway, replay.RoleSkater, "00:00", "01:00"),
		rawShift(10, 22, testAway, replay.RoleSkater, "00:00", "01:00"),
		rawShift(11, 23, testAway, replay.RoleSkater, "00:00", "01:00"),
		rawShift(12, 29, testAway, replay.RoleGoalie, "00:00", "01:00"),
	)
	if events {
		home, away := int64(testHome), int64(testAway)
		x, y := int32(1), int32(1)
		in.Events = []replay.RawEvent{
			{EventID: 1, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "00:00", Type: "faceoff", SortOrder: 1, OwnerTeamID: &home, X: &x, Y: &y, Zone: "O"},
			{EventID: 2, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "00:10", Type: "goal", SortOrder: 2, OwnerTeamID: &home, X: &x, Y: &y},
			{EventID: 3, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "00:11", Type: "faceoff", SortOrder: 3, OwnerTeamID: &away, X: &x, Y: &y, Zone: "O"},
			{EventID: 4, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "00:12", Type: "faceoff", SortOrder: 4, OwnerTeamID: &home, X: &x, Y: &y, Zone: "N"},
			{EventID: 5, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "00:30", Type: "goal", SortOrder: 5, OwnerTeamID: &away, X: &x, Y: &y},
			{EventID: 6, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "00:50", Type: "shot-on-goal", SortOrder: 6, OwnerTeamID: &home, X: &x, Y: &y},
			{EventID: 7, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "01:00", Type: "period-end", SortOrder: 7},
		}
	}
	timeline, err := replay.Build(in)
	require.NoError(t, err)
	return timeline
}

func assertRate(t *testing.T, got *float64, want float64) {
	t.Helper()
	require.NotNil(t, got)
	assert.InDelta(t, want, *got, .01)
}

func edgeIDs(edges []Edge) []int64 {
	ids := make([]int64, len(edges))
	for i, edge := range edges {
		ids[i] = edge.TeammateID
	}
	return ids
}

func rawShift(id, player, team int64, role replay.Role, start, end string) replay.RawShift {
	return replay.RawShift{ID: id, PlayerID: player, TeamID: team, Role: role, Period: 1, Start: start, End: end}
}

func edgeFor(t *testing.T, result Result, teammate int64) Edge {
	t.Helper()
	for _, edge := range result.Edges {
		if edge.TeammateID == teammate {
			return edge
		}
	}
	require.Failf(t, "missing edge", "teammate %d in %+v", teammate, result.Edges)
	return Edge{}
}
