package xgfeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildSituationIsRelativeToShootingTeam(t *testing.T) {
	for _, test := range []struct {
		name                string
		code                int32
		owner               int64
		shooting, defending int32
		goalie, empty       bool
		strength            Strength
	}{
		{"five on five home", 1551, fixtureHomeID, 5, 5, true, false, StrengthEven},
		{"five on five away", 1551, fixtureAwayID, 5, 5, true, false, StrengthEven},
		{"home power play", 1451, fixtureHomeID, 5, 4, true, false, StrengthPowerPlay},
		{"away short handed", 1451, fixtureAwayID, 4, 5, true, false, StrengthShortHanded},
		{"away power play", 1541, fixtureAwayID, 5, 4, true, false, StrengthPowerPlay},
		{"home short handed", 1541, fixtureHomeID, 4, 5, true, false, StrengthShortHanded},
		{"three on three", 1331, fixtureHomeID, 3, 3, true, false, StrengthEven},
		{"home attacks empty net", 651, fixtureHomeID, 5, 6, true, true, StrengthEmptyNet},
		{"away extra attacker", 651, fixtureAwayID, 6, 5, false, false, StrengthExtraAttacker},
		{"away attacks empty net", 1560, fixtureAwayID, 5, 6, true, true, StrengthEmptyNet},
		{"home extra attacker", 1560, fixtureHomeID, 6, 5, false, false, StrengthExtraAttacker},
		{"both nets empty", 660, fixtureHomeID, 6, 6, false, true, StrengthEmptyNet},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := fixtureAttempt(1, "00:10", "goal")
			event.Situation, event.OwnerTeamID = ptr(test.code), ptr(test.owner)
			row := singleFixtureRow(t, event)
			assert.True(t, row.Eligible)
			require.NotNil(t, row.Situation)
			assert.Equal(t, &Situation{Code: test.code, ShootingSkaters: test.shooting,
				DefendingSkaters: test.defending, ShootingGoaliePresent: test.goalie,
				EmptyNet: test.empty, Strength: test.strength}, row.Situation)
		})
	}
}

func TestBuildSituationRejectsInvalidDigitsAndCounts(t *testing.T) {
	for _, code := range []int32{-1, 0, 2551, 1552, 1251, 1521, 1751, 1571, 1561, 1651, 11551} {
		event := fixtureAttempt(1, "00:10", "goal")
		event.Situation = ptr(code)
		row := singleFixtureRow(t, event)
		assert.Nil(t, row.Situation, "code %d", code)
		assert.Equal(t, []Exclusion{ExcludeInvalidSituation}, row.Exclusions, "code %d", code)
	}
}

func TestBuildMissingGoalieAndShotTypeAreRetainedWithoutInventingValues(t *testing.T) {
	event := fixtureAttempt(1, "00:10", "missed-shot")
	event.GoalieInNetID = nil
	event.ShotType = ""
	row := singleFixtureRow(t, event)
	assert.Nil(t, row.GoalieID)
	assert.Empty(t, row.ShotType)
	assert.True(t, row.Eligible)
	assert.False(t, row.Situation.EmptyNet, "empty net comes from the situation, not a missing player field")
	event.Situation = ptr(int32(651))
	row = singleFixtureRow(t, event)
	assert.True(t, row.Situation.EmptyNet)
	assert.True(t, row.Eligible)
}

func TestBuildValidSituationWithoutOwnerIsUnassigned(t *testing.T) {
	for _, owner := range []*int64{nil, ptr(int64(999))} {
		event := fixtureAttempt(1, "00:10", "goal")
		event.OwnerTeamID = owner
		row := singleFixtureRow(t, event)
		assert.Nil(t, row.Situation)
		assert.NotContains(t, row.Exclusions, ExcludeInvalidSituation)
		assert.Equal(t, ptr(int32(1551)), row.RawSituation)
	}
}
