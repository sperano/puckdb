package xgfeature

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	fixtureGameID int64 = 2024020001
	fixtureHomeID int64 = 10
	fixtureAwayID int64 = 20
	fixtureSeason int32 = 20242025
)

func fixtureGame() Game {
	return Game{ID: fixtureGameID, Season: fixtureSeason, Date: "2024-10-01", GameType: "regular_season",
		HomeTeamID: fixtureHomeID, AwayTeamID: fixtureAwayID}
}

func fixtureAttempt(id int64, clock, eventType string) RawEvent {
	return RawEvent{EventID: id, Period: 1, PeriodType: "REG", Clock: clock, SortOrder: int32(id),
		Type: eventType, OwnerTeamID: ptr(fixtureHomeID), X: ptr(int32(69)), Y: ptr(int32(15)),
		HomeTeamDefendingSide: "left", Situation: ptr(int32(1551)),
		ShootingPlayerID: ptr(int64(101)), ScoringPlayerID: ptr(int64(102)), GoalieInNetID: ptr(int64(201)), ShotType: "wrist"}
}

func ptr[T any](value T) *T { return &value }

func buildFixture(t *testing.T, events ...RawEvent) Dataset {
	t.Helper()
	dataset, err := Build([]Input{{Game: fixtureGame(), Events: events}})
	require.NoError(t, err)
	return dataset
}

func singleFixtureRow(t *testing.T, event RawEvent) Row {
	t.Helper()
	dataset := buildFixture(t, event)
	require.Len(t, dataset.Rows, 1)
	return dataset.Rows[0]
}
