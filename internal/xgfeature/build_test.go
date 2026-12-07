package xgfeature

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildCandidatesAndLabels(t *testing.T) {
	var events []RawEvent
	for i, kind := range []string{"goal", "shot-on-goal", "missed-shot", "blocked-shot", "failed-shot-attempt", "hit"} {
		events = append(events, fixtureAttempt(int64(i+1), "00:10", kind))
	}
	dataset := buildFixture(t, events...)
	require.Len(t, dataset.Rows, 3)
	for i, row := range dataset.Rows {
		assert.Equal(t, fixtureGameID, row.GameID)
		assert.Equal(t, fixtureSeason, row.Season)
		assert.Equal(t, "2024-10-01", row.GameDate)
		assert.Equal(t, "regular_season", row.GameType)
		assert.True(t, row.Eligible)
		assert.Equal(t, i == 0, row.IsGoal)
		assert.Equal(t, "wrist", row.ShotType)
		assert.Equal(t, ptr(int64(201)), row.GoalieID)
	}
	assert.Equal(t, ptr(int64(102)), dataset.Rows[0].ShooterID)
	assert.Equal(t, ptr(int64(101)), dataset.Rows[1].ShooterID)
	assert.Equal(t, ptr(int64(101)), dataset.Rows[2].ShooterID)
}

func TestBuildCanonicalOrderUsesClockBeforeSortOrder(t *testing.T) {
	early := fixtureAttempt(90, "00:02", "missed-shot")
	early.SortOrder = 99
	tieLow := fixtureAttempt(20, "00:10", "shot-on-goal")
	tieLow.SortOrder = 7
	tieHigh := fixtureAttempt(30, "00:10", "goal")
	tieHigh.SortOrder = 7
	late := fixtureAttempt(1, "00:10", "goal")
	late.SortOrder = 8
	next := fixtureAttempt(2, "00:00", "goal")
	next.Period = 2
	dataset := buildFixture(t, next, late, tieHigh, early, tieLow)
	ids := make([]int64, len(dataset.Rows))
	for i, row := range dataset.Rows {
		ids[i] = row.EventID
	}
	assert.Equal(t, []int64{90, 20, 30, 1, 2}, ids)
	require.NotNil(t, dataset.Rows[2].Prior)
	assert.Equal(t, int64(20), dataset.Rows[2].Prior.EventID)
	assert.Equal(t, int32(0), dataset.Rows[2].Prior.Seconds)
	assert.Nil(t, dataset.Rows[4].Prior)
}

func TestBuildDuplicateCorrectionsLastRowWins(t *testing.T) {
	original := fixtureAttempt(1, "00:10", "goal")
	corrected := fixtureAttempt(1, "00:11", "missed-shot")
	corrected.X = ptr(int32(75))
	corrected.ShootingPlayerID = ptr(int64(303))
	corrected.ShotType = "backhand"
	dataset := buildFixture(t, original, corrected)
	require.Len(t, dataset.Rows, 1)
	row := dataset.Rows[0]
	assert.Equal(t, "missed-shot", row.Type)
	assert.False(t, row.IsGoal)
	assert.Equal(t, ptr(int32(11)), row.ElapsedSeconds)
	assert.Equal(t, ptr(int32(75)), row.RawX)
	assert.Equal(t, ptr(int64(303)), row.ShooterID)
	assert.Equal(t, "backhand", row.ShotType)
	assert.Equal(t, buildFixture(t, corrected).SourceHash, dataset.SourceHash)
	assert.NotEqual(t, buildFixture(t, corrected, original).SourceHash, dataset.SourceHash)
	removed := corrected
	removed.Type = "blocked-shot"
	assert.Empty(t, buildFixture(t, original, removed).Rows)
}

func TestBuildDuplicateCorrectionAppliesBeforePriorOrdering(t *testing.T) {
	old := fixtureAttempt(1, "00:15", "hit")
	corrected := old
	corrected.Clock = "00:05"
	shot := fixtureAttempt(2, "00:10", "goal")
	dataset := buildFixture(t, old, shot, corrected)
	require.Len(t, dataset.Rows, 1)
	require.NotNil(t, dataset.Rows[0].Prior)
	assert.Equal(t, int64(1), dataset.Rows[0].Prior.EventID)
	assert.Equal(t, int32(5), dataset.Rows[0].Prior.Seconds)
}

func TestBuildHashIsCanonicalAndVersioned(t *testing.T) {
	first := Input{Game: fixtureGame(), Events: []RawEvent{fixtureAttempt(1, "00:05", "goal"), fixtureAttempt(2, "00:10", "shot-on-goal")}}
	second := Input{Game: fixtureGame(), Events: []RawEvent{fixtureAttempt(1, "01:00", "missed-shot")}}
	second.Game.ID++
	before, err := Build([]Input{first, second})
	require.NoError(t, err)
	slices.Reverse(first.Events)
	after, err := Build([]Input{second, first})
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Equal(t, Version, before.Version)
	assert.Equal(t, "xgfeature-v1:71bd54f98480129c43b5eda68df86224ba03e9b9a79055979529941016c01d93", before.SourceHash)
	second.Events[0].X = ptr(int32(68))
	changed, err := Build([]Input{second, first})
	require.NoError(t, err)
	assert.NotEqual(t, before.SourceHash, changed.SourceHash)
}

func TestBuildMergesMatchingGameHeadersAndRejectsConflicts(t *testing.T) {
	game := fixtureGame()
	first := fixtureAttempt(1, "00:05", "goal")
	second := fixtureAttempt(2, "00:10", "missed-shot")
	dataset, err := Build([]Input{{Game: game, Events: []RawEvent{first}}, {Game: game, Events: []RawEvent{second}}})
	require.NoError(t, err)
	assert.Equal(t, buildFixture(t, first, second), dataset)
	wrong := game
	wrong.Date = "2024-10-02"
	_, err = Build([]Input{{Game: game}, {Game: wrong}})
	require.EqualError(t, err, "conflicting headers for game 2024020001")
}

func TestBuildEmptyDataset(t *testing.T) {
	empty, err := Build(nil)
	require.NoError(t, err)
	assert.Equal(t, []Row{}, empty.Rows)
	assert.Equal(t, []Coverage{}, empty.Coverage)
	withHeader, err := Build([]Input{{Game: fixtureGame()}})
	require.NoError(t, err)
	assert.Equal(t, "", empty.SourceMaxGameDate)
	assert.Equal(t, "2024-10-01", withHeader.SourceMaxGameDate)
	assert.NotEqual(t, empty.SourceHash, withHeader.SourceHash)
}

func TestBuildSourceMaxGameDateIncludesHeadersWithoutCandidates(t *testing.T) {
	first := Input{Game: fixtureGame(), Events: []RawEvent{fixtureAttempt(1, "00:01", "goal")}}
	latest := Input{Game: fixtureGame()}
	latest.Game.ID++
	latest.Game.Date = "2024-10-03"
	dataset, err := Build([]Input{latest, first})
	require.NoError(t, err)
	assert.Equal(t, "2024-10-03", dataset.SourceMaxGameDate)
	onlyFirst, err := Build([]Input{first})
	require.NoError(t, err)
	assert.Equal(t, onlyFirst.Rows, dataset.Rows)
	assert.NotEqual(t, onlyFirst.SourceHash, dataset.SourceHash)
}

func TestBuildCoverageSeparatesSeasonTeamAndPeriod(t *testing.T) {
	valid := fixtureAttempt(1, "00:01", "goal")
	missingCoordinates := fixtureAttempt(2, "00:02", "shot-on-goal")
	missingCoordinates.X = nil
	missingDirection := fixtureAttempt(3, "00:03", "missed-shot")
	missingDirection.HomeTeamDefendingSide = ""
	away := fixtureAttempt(4, "00:04", "goal")
	away.OwnerTeamID = ptr(fixtureAwayID)
	next := fixtureAttempt(5, "00:01", "goal")
	next.Period = 2
	unknown := fixtureAttempt(6, "00:06", "missed-shot")
	unknown.OwnerTeamID = nil
	dataset := buildFixture(t, valid, missingCoordinates, missingDirection, away, next, unknown)
	assert.Equal(t, []Coverage{
		{Season: fixtureSeason, TeamID: 0, Period: 1, Attempts: 1, WithCoordinates: 1},
		{Season: fixtureSeason, TeamID: fixtureHomeID, Period: 1, Attempts: 3, WithCoordinates: 2, WithDirection: 2, Eligible: 1},
		{Season: fixtureSeason, TeamID: fixtureHomeID, Period: 2, Attempts: 1, WithCoordinates: 1, WithDirection: 1, Eligible: 1},
		{Season: fixtureSeason, TeamID: fixtureAwayID, Period: 1, Attempts: 1, WithCoordinates: 1, WithDirection: 1, Eligible: 1},
	}, dataset.Coverage)
	other := Input{Game: fixtureGame(), Events: []RawEvent{valid}}
	other.Game.ID++
	other.Game.Season++
	combined, err := Build([]Input{{Game: fixtureGame(), Events: []RawEvent{valid}}, other})
	require.NoError(t, err)
	assert.Equal(t, []Coverage{
		{Season: fixtureSeason, TeamID: fixtureHomeID, Period: 1, Attempts: 1, WithCoordinates: 1, WithDirection: 1, Eligible: 1},
		{Season: fixtureSeason + 1, TeamID: fixtureHomeID, Period: 1, Attempts: 1, WithCoordinates: 1, WithDirection: 1, Eligible: 1},
	}, combined.Coverage)
}
