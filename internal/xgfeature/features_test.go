package xgfeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildNormalizesBothTeamsAndDefendingSides(t *testing.T) {
	for _, test := range []struct {
		name, side string
		owner      int64
		x, y       int32
		sign       int32
	}{
		{"home defending left", "left", fixtureHomeID, 69, 15, 1},
		{"home defending right", "right", fixtureHomeID, -69, -15, -1},
		{"away with home defending left", "left", fixtureAwayID, -69, -15, -1},
		{"away with home defending right", "right", fixtureAwayID, 69, 15, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := fixtureAttempt(1, "00:10", "goal")
			event.OwnerTeamID, event.HomeTeamDefendingSide = ptr(test.owner), test.side
			event.X, event.Y = ptr(test.x), ptr(test.y)
			row := singleFixtureRow(t, event)
			assert.True(t, row.Eligible)
			assert.Equal(t, ptr(test.x), row.RawX)
			assert.Equal(t, ptr(test.y), row.RawY)
			assert.Equal(t, ptr(test.sign), row.AttackDirection)
			assert.Equal(t, &Point{X: 69, Y: 15}, row.Location)
			require.NotNil(t, row.Distance)
			require.NotNil(t, row.Angle)
			assert.InDelta(t, 25, *row.Distance, 1e-10)
			assert.InDelta(t, 36.86989764584402, *row.Angle, 1e-10)
		})
	}
}

func TestBuildRinkGeometryBoundariesAndAbsoluteAngle(t *testing.T) {
	for _, test := range []struct {
		name            string
		x, y            int32
		distance, angle float64
	}{
		{"center", 0, 0, 89, 0},
		{"at goal center", 89, 0, 0, 0},
		{"negative lateral", 69, -15, 25, 36.86989764584402},
		{"behind net", 100, 0, 11, 180},
		{"on goal line", 89, 42, 42, 90},
		{"far end board", -100, 0, 189, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := fixtureAttempt(1, "00:10", "shot-on-goal")
			event.X, event.Y = ptr(test.x), ptr(test.y)
			row := singleFixtureRow(t, event)
			assert.True(t, row.Eligible)
			require.NotNil(t, row.Location)
			require.NotNil(t, row.Distance)
			require.NotNil(t, row.Angle)
			assert.InDelta(t, test.distance, *row.Distance, 1e-10)
			assert.InDelta(t, test.angle, *row.Angle, 1e-10)
		})
	}
}

func TestBuildExclusionReasons(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*RawEvent)
		reason Exclusion
	}{
		{"shootout", func(e *RawEvent) { e.PeriodType = "SO" }, ExcludeShootout},
		{"missing clock", func(e *RawEvent) { e.Clock = "" }, ExcludeMissingClock},
		{"invalid clock", func(e *RawEvent) { e.Clock = "01:60" }, ExcludeInvalidClock},
		{"invalid period", func(e *RawEvent) { e.Period = 0 }, ExcludeInvalidPeriod},
		{"missing period type", func(e *RawEvent) { e.PeriodType = "" }, ExcludeInvalidPeriod},
		{"invalid period type", func(e *RawEvent) { e.PeriodType = "other" }, ExcludeInvalidPeriod},
		{"missing owner", func(e *RawEvent) { e.OwnerTeamID = nil }, ExcludeMissingOwner},
		{"foreign owner", func(e *RawEvent) { e.OwnerTeamID = ptr(int64(999)) }, ExcludeInvalidOwner},
		{"zero owner", func(e *RawEvent) { e.OwnerTeamID = ptr(int64(0)) }, ExcludeInvalidOwner},
		{"missing x", func(e *RawEvent) { e.X = nil }, ExcludeMissingCoordinate},
		{"missing y", func(e *RawEvent) { e.Y = nil }, ExcludeMissingCoordinate},
		{"x beyond boards", func(e *RawEvent) { e.X = ptr(int32(101)) }, ExcludeInvalidCoordinate},
		{"x below boards", func(e *RawEvent) { e.X = ptr(int32(-101)) }, ExcludeInvalidCoordinate},
		{"y beyond boards", func(e *RawEvent) { e.Y = ptr(int32(43)) }, ExcludeInvalidCoordinate},
		{"y below boards", func(e *RawEvent) { e.Y = ptr(int32(-43)) }, ExcludeInvalidCoordinate},
		{"missing direction", func(e *RawEvent) { e.HomeTeamDefendingSide = "" }, ExcludeMissingDirection},
		{"invalid direction", func(e *RawEvent) { e.HomeTeamDefendingSide = "north" }, ExcludeInvalidDirection},
		{"missing situation", func(e *RawEvent) { e.Situation = nil }, ExcludeMissingSituation},
		{"invalid situation", func(e *RawEvent) { e.Situation = ptr(int32(2551)) }, ExcludeInvalidSituation},
		{"missing scorer", func(e *RawEvent) { e.ScoringPlayerID = nil }, ExcludeMissingShooter},
		{"invalid scorer", func(e *RawEvent) { e.ScoringPlayerID = ptr(int64(0)) }, ExcludeInvalidShooter},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := fixtureAttempt(1, "00:10", "goal")
			test.change(&event)
			row := singleFixtureRow(t, event)
			assert.False(t, row.Eligible)
			assert.Equal(t, []Exclusion{test.reason}, row.Exclusions)
		})
	}
}

func TestBuildDoesNotLocateWithoutValidDirection(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*RawEvent)
	}{
		{"foreign owner", func(e *RawEvent) { e.OwnerTeamID = ptr(int64(999)) }},
		{"zero owner", func(e *RawEvent) { e.OwnerTeamID = ptr(int64(0)) }},
		{"missing direction", func(e *RawEvent) { e.HomeTeamDefendingSide = "" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := fixtureAttempt(1, "00:10", "goal")
			test.change(&event)
			row := singleFixtureRow(t, event)
			assert.Nil(t, row.AttackDirection)
			assert.Nil(t, row.Location)
			assert.Nil(t, row.Distance)
			assert.Nil(t, row.Angle)
		})
	}
}

func TestBuildPeriodClockBounds(t *testing.T) {
	for _, test := range []struct {
		name, gameType, periodType, clock string
		valid                             bool
	}{
		{"regulation boundary", "regular_season", "REG", "20:00", true},
		{"regulation outside", "regular_season", "REG", "20:01", false},
		{"regular overtime boundary", "regular_season", "OT", "05:00", true},
		{"regular overtime outside", "regular_season", "OT", "05:01", false},
		{"playoff overtime boundary", "playoffs", "OT", "20:00", true},
		{"playoff overtime outside", "playoffs", "OT", "20:01", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			game := fixtureGame()
			game.GameType = test.gameType
			event := fixtureAttempt(1, test.clock, "goal")
			event.PeriodType = test.periodType
			dataset, err := Build([]Input{{Game: game, Events: []RawEvent{event}}})
			require.NoError(t, err)
			require.Len(t, dataset.Rows, 1)
			row := dataset.Rows[0]
			assert.Equal(t, test.valid, row.Eligible)
			if test.valid {
				assert.Empty(t, row.Exclusions)
			} else {
				assert.Equal(t, []Exclusion{ExcludeInvalidClock}, row.Exclusions)
				assert.Nil(t, row.ElapsedSeconds)
				assert.Nil(t, row.Prior)
			}
		})
	}
}

func TestBuildInvalidFieldsRemainAuditableAndNoDirectionIsInvented(t *testing.T) {
	event := fixtureAttempt(1, "not-a-clock", "goal")
	event.X, event.Y = ptr(int32(101)), nil
	event.OwnerTeamID = ptr(int64(999))
	event.HomeTeamDefendingSide = "invalid"
	event.Situation = ptr(int32(-1))
	event.ScoringPlayerID = nil
	row := singleFixtureRow(t, event)
	assert.Equal(t, "not-a-clock", row.Clock)
	assert.Nil(t, row.ElapsedSeconds)
	assert.Equal(t, ptr(int32(101)), row.RawX)
	assert.Nil(t, row.RawY)
	assert.Equal(t, ptr(int64(999)), row.TeamID)
	assert.Equal(t, ptr(int32(-1)), row.RawSituation)
	assert.Equal(t, []Exclusion{ExcludeInvalidClock, ExcludeInvalidOwner, ExcludeInvalidDirection,
		ExcludeMissingCoordinate, ExcludeMissingShooter, ExcludeInvalidSituation}, row.Exclusions)
	assert.Nil(t, row.AttackDirection)
	assert.Nil(t, row.Location)
	assert.Nil(t, row.Distance)
	assert.Nil(t, row.Angle)
	assert.Nil(t, row.Prior)
}

func TestBuildShooterSelectionDoesNotFallBackToOtherRole(t *testing.T) {
	for _, kind := range []string{"goal", "shot-on-goal", "missed-shot"} {
		t.Run(kind, func(t *testing.T) {
			event := fixtureAttempt(1, "00:10", kind)
			if kind == "goal" {
				event.ScoringPlayerID = nil
			} else {
				event.ShootingPlayerID = nil
			}
			row := singleFixtureRow(t, event)
			assert.Nil(t, row.ShooterID)
			assert.Equal(t, []Exclusion{ExcludeMissingShooter}, row.Exclusions)
		})
	}
	event := fixtureAttempt(1, "00:10", "shot-on-goal")
	event.ShootingPlayerID = ptr(int64(-1))
	assert.Equal(t, []Exclusion{ExcludeInvalidShooter}, singleFixtureRow(t, event).Exclusions)
}

func TestBuildClockParsing(t *testing.T) {
	for _, clock := range []string{"1:00", "001:00", "00:60", "-1:00", "00:-1", "AA:BB", " 1:00", "01:00 ", "00.10"} {
		t.Run(clock, func(t *testing.T) {
			row := singleFixtureRow(t, fixtureAttempt(1, clock, "missed-shot"))
			assert.Nil(t, row.ElapsedSeconds)
			assert.Equal(t, []Exclusion{ExcludeInvalidClock}, row.Exclusions)
		})
	}
	for _, test := range []struct {
		clock   string
		seconds int32
	}{{"00:00", 0}, {"01:02", 62}, {"20:00", 1200}} {
		row := singleFixtureRow(t, fixtureAttempt(1, test.clock, "goal"))
		assert.Equal(t, ptr(test.seconds), row.ElapsedSeconds)
		assert.True(t, row.Eligible)
	}
}

func TestBuildDoesNotAliasSourcePointers(t *testing.T) {
	event := fixtureAttempt(1, "00:10", "goal")
	row := singleFixtureRow(t, event)
	*event.OwnerTeamID = fixtureAwayID
	*event.ScoringPlayerID = 999
	*event.GoalieInNetID = 888
	*event.X = 0
	*event.Y = 0
	*event.Situation = 0
	assert.Equal(t, ptr(fixtureHomeID), row.TeamID)
	assert.Equal(t, ptr(int64(102)), row.ShooterID)
	assert.Equal(t, ptr(int64(201)), row.GoalieID)
	assert.Equal(t, ptr(int32(69)), row.RawX)
	assert.Equal(t, ptr(int32(15)), row.RawY)
	assert.Equal(t, ptr(int32(1551)), row.RawSituation)
}
