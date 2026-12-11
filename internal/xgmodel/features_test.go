package xgmodel

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFeaturesIgnoreOutcomeAndIdentities(t *testing.T) {
	goal := testRow(20222023, 3, true)
	nonGoal := goal
	prior := *goal.Prior
	nonGoal.Prior = &prior
	nonGoal.IsGoal = false
	otherTeam, otherShooter, otherGoalie := int64(99), int64(88), int64(77)
	nonGoal.TeamID, nonGoal.ShooterID, nonGoal.GoalieID = &otherTeam, &otherShooter, &otherGoalie
	nonGoal.Prior.TeamID = &otherTeam

	goalFeatures, err := features(goal, modelFull)
	require.NoError(t, err)
	nonGoalFeatures, err := features(nonGoal, modelFull)
	require.NoError(t, err)
	require.Equal(t, goalFeatures, nonGoalFeatures)
	require.Equal(t, len(fullFeatureNames()), len(goalFeatures))
}

func TestFeaturesGiveMissingAndUnknownShotTypesNeutralEncoding(t *testing.T) {
	missing := testRow(20222023, 1, false)
	missing.ShotType = ""
	other := missing
	other.ShotType = "lacrosse"

	missingFeatures, err := features(missing, modelFull)
	require.NoError(t, err)
	otherFeatures, err := features(other, modelFull)
	require.NoError(t, err)
	require.Equal(t, missingFeatures, otherFeatures)
	for _, value := range missingFeatures[5 : 5+len(encodedShotTypes)] {
		require.Zero(t, value)
	}
}

func TestFeaturesEncodeKnownShotTypeAndUseWristAsReference(t *testing.T) {
	slap := testRow(20222023, 1, false)
	slap.ShotType = " Slap "
	wrist := slap
	wrist.ShotType = "wrist"

	slapFeatures, err := features(slap, modelFull)
	require.NoError(t, err)
	wristFeatures, err := features(wrist, modelFull)
	require.NoError(t, err)
	shotTypeStart := slices.Index(fullFeatureNames(), "shot_type_backhand")
	slapIndex := slices.Index(fullFeatureNames(), "shot_type_slap")
	require.NotEqual(t, -1, shotTypeStart)
	require.NotEqual(t, -1, slapIndex)
	for index := shotTypeStart; index < shotTypeStart+len(encodedShotTypes); index++ {
		require.Equal(t, boolFloat(index == slapIndex), slapFeatures[index])
		require.Zero(t, wristFeatures[index])
	}
}

func TestFeaturesRejectIneligibleRow(t *testing.T) {
	row := testRow(20222023, 1, false)
	row.Eligible = false
	_, err := features(row, modelFull)
	require.ErrorIs(t, err, ErrIneligibleRow)
}
