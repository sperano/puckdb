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
	assert.Zero(t, edge.DefensiveStarts)
	assert.Equal(t, int64(21), edge.TopOpponentID, "stable tie break")
	assert.Equal(t, 20, edge.TopOpponentSeconds)
	assert.Equal(t, "low", edge.Sample)
	require.NotNil(t, edge.NetGoalRateDifference)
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
		EventCoveredGames: 1, Partial: true}, result.Coverage)
}

func TestExploreRejectsInvalidRequest(t *testing.T) {
	_, err := Explore(Request{PlayerID: testPlayer, Season: 20252026}, nil, 0)
	assert.EqualError(t, err, "chemistry: limit must be between 1 and 30")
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
			{EventID: 3, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "00:30", Type: "goal", SortOrder: 3, OwnerTeamID: &away, X: &x, Y: &y},
			{EventID: 4, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "00:50", Type: "shot-on-goal", SortOrder: 4, OwnerTeamID: &home, X: &x, Y: &y},
			{EventID: 5, Period: 1, PeriodType: replay.PeriodRegulation, Clock: "01:00", Type: "period-end", SortOrder: 5},
		}
	}
	timeline, err := replay.Build(in)
	require.NoError(t, err)
	return timeline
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
