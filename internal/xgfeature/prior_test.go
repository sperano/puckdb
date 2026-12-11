package xgfeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildPriorUsesImmediateEventAndCurrentAttackFrame(t *testing.T) {
	oldShot := fixtureAttempt(1, "00:01", "shot-on-goal")
	prior := fixtureAttempt(2, "00:05", "hit")
	prior.OwnerTeamID = ptr(fixtureAwayID)
	prior.HomeTeamDefendingSide = "left"
	prior.X, prior.Y = ptr(int32(-72)), ptr(int32(-19))
	current := fixtureAttempt(3, "00:10", "missed-shot")
	current.X, current.Y = ptr(int32(-69)), ptr(int32(-15))
	current.HomeTeamDefendingSide = "right"
	future := fixtureAttempt(4, "00:20", "giveaway")
	dataset := buildFixture(t, future, current, oldShot, prior)
	require.Len(t, dataset.Rows, 2)
	assert.Nil(t, dataset.Rows[0].Prior)
	assert.Equal(t, &Prior{EventID: 2, Type: "hit", TeamID: ptr(fixtureAwayID), Seconds: 5,
		Location: &Point{X: 72, Y: 19}, Distance: ptr(float64(5))}, dataset.Rows[1].Prior)
	withoutFuture := buildFixture(t, current, oldShot, prior)
	assert.Equal(t, withoutFuture.SourceHash, dataset.SourceHash)
}

func TestBuildPriorDoesNotSkipUnlocatedOrExcludedEarlierEvents(t *testing.T) {
	located := fixtureAttempt(1, "00:01", "shot-on-goal")
	unlocated := fixtureAttempt(2, "00:05", "stoppage")
	unlocated.X, unlocated.Y, unlocated.OwnerTeamID = nil, nil, nil
	current := fixtureAttempt(3, "00:10", "goal")
	dataset := buildFixture(t, located, unlocated, current)
	require.Len(t, dataset.Rows, 2)
	assert.Equal(t, &Prior{EventID: 2, Type: "stoppage", Seconds: 5}, dataset.Rows[1].Prior)
	invalidShot := fixtureAttempt(4, "00:11", "missed-shot")
	invalidShot.X = ptr(int32(101))
	later := fixtureAttempt(5, "00:12", "goal")
	dataset = buildFixture(t, current, invalidShot, later)
	require.Len(t, dataset.Rows, 3)
	assert.Equal(t, &Prior{EventID: 4, Type: "missed-shot", TeamID: ptr(fixtureHomeID), Seconds: 1}, dataset.Rows[2].Prior)
}

func TestBuildInvalidClocksHaveNoPriorAndCannotBecomePrior(t *testing.T) {
	prior := fixtureAttempt(1, "00:01", "faceoff")
	invalid := fixtureAttempt(2, "bad", "shot-on-goal")
	missing := fixtureAttempt(3, "", "missed-shot")
	current := fixtureAttempt(4, "00:10", "goal")
	dataset := buildFixture(t, invalid, current, missing, prior)
	require.Len(t, dataset.Rows, 3)
	assert.Equal(t, int64(4), dataset.Rows[0].EventID)
	require.NotNil(t, dataset.Rows[0].Prior)
	assert.Equal(t, int64(1), dataset.Rows[0].Prior.EventID)
	assert.Equal(t, int32(9), dataset.Rows[0].Prior.Seconds)
	assert.Nil(t, dataset.Rows[1].Prior)
	assert.Nil(t, dataset.Rows[2].Prior)
}

func TestBuildPriorNeverCrossesPeriodOrGame(t *testing.T) {
	one := fixtureAttempt(1, "19:59", "hit")
	two := fixtureAttempt(2, "00:01", "goal")
	two.Period = 2
	three := fixtureAttempt(3, "00:02", "goal")
	three.Period, three.PeriodType = 3, "SO"
	dataset := buildFixture(t, three, two, one)
	require.Len(t, dataset.Rows, 2)
	assert.Nil(t, dataset.Rows[0].Prior)
	assert.Nil(t, dataset.Rows[1].Prior)
	first := Input{Game: fixtureGame(), Events: []RawEvent{fixtureAttempt(1, "00:01", "hit")}}
	second := Input{Game: fixtureGame(), Events: []RawEvent{fixtureAttempt(2, "00:02", "goal")}}
	second.Game.ID++
	dataset, err := Build([]Input{first, second})
	require.NoError(t, err)
	require.Len(t, dataset.Rows, 1)
	assert.Nil(t, dataset.Rows[0].Prior)
}

func TestBuildPriorDistanceRequiresCurrentCoordinatesAndDirection(t *testing.T) {
	for _, change := range []func(*RawEvent){
		func(e *RawEvent) { e.X = nil },
		func(e *RawEvent) { e.HomeTeamDefendingSide = "" },
	} {
		prior := fixtureAttempt(1, "00:01", "hit")
		current := fixtureAttempt(2, "00:02", "goal")
		change(&current)
		dataset := buildFixture(t, prior, current)
		require.Len(t, dataset.Rows, 1)
		require.NotNil(t, dataset.Rows[0].Prior)
		assert.Equal(t, int64(1), dataset.Rows[0].Prior.EventID)
		assert.Nil(t, dataset.Rows[0].Prior.Distance)
	}
}
