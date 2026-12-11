package xgpublish

import (
	"testing"

	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/sperano/puckdb/internal/xgmodel"
	"github.com/stretchr/testify/require"
)

const xgTestTolerance = 1e-12

func TestBuildAggregatesShotsAndTreatsEmptyNetsAndMissingGoaliesExplicitly(t *testing.T) {
	const (
		firstXG  = 0.52497918747894
		secondXG = 0.549833997312478
		thirdXG  = 0.574442516811659
	)
	team, shooter, goalie := int64(10), int64(20), int64(30)
	regular := xgfeature.Situation{ShootingSkaters: 5, DefendingSkaters: 5, ShootingGoaliePresent: true, Strength: xgfeature.StrengthEven}
	empty := regular
	empty.EmptyNet = true
	empty.Strength = xgfeature.StrengthEmptyNet
	row := func(event int64, distance float64, goal bool, situation *xgfeature.Situation, goalieID *int64) xgfeature.Row {
		angle := 10.0
		return xgfeature.Row{GameID: 1, Season: 20202021, GameDate: "2020-10-01", GameType: "regular_season", EventID: event,
			Period: 1, Clock: "10:00", Type: "shot-on-goal", IsGoal: goal, TeamID: &team, ShooterID: &shooter, GoalieID: goalieID,
			ShotType: "wrist", Distance: &distance, Angle: &angle, Situation: situation, Eligible: true}
	}
	rows := []xgfeature.Row{row(1, 20, true, &regular, &goalie), row(2, 40, true, &empty, nil), row(3, 60, false, &regular, nil),
		{GameID: 1, Season: 20202021, GameDate: "2020-10-01", GameType: "regular_season", EventID: 4, Period: 1,
			Exclusions: []xgfeature.Exclusion{xgfeature.ExcludeMissingCoordinate}}}
	coefficients := make([]float64, 28)
	coefficients[1] = 1
	model := xgmodel.Model{Version: xgmodel.Version, FeatureVersion: xgfeature.Version, Kind: "event_model",
		Coefficients: coefficients, TrainingSeasons: []int32{20192020}, Hash: "model", TrainingCutoff: "2020-04-01"}
	publication, err := Build(model, xgfeature.Dataset{Version: xgfeature.Version, SourceHash: "source", SourceMaxGameDate: "2020-10-01", Rows: rows}, 20202021, "regular_season")
	require.NoError(t, err)
	require.Equal(t, Coverage{Candidates: 4, Scored: 3, Goals: 2, EmptyNet: 1, MissingGoalie: 1,
		Exclusions: map[xgfeature.Exclusion]int{xgfeature.ExcludeMissingCoordinate: 1}}, publication.Metadata.Coverage)
	require.Len(t, publication.Shots, 4)
	require.InDelta(t, firstXG, *publication.Shots[0].ExpectedGoal, xgTestTolerance)
	require.InDelta(t, secondXG, *publication.Shots[1].ExpectedGoal, xgTestTolerance)
	require.InDelta(t, thirdXG, *publication.Shots[2].ExpectedGoal, xgTestTolerance)
	require.Nil(t, publication.Shots[3].ExpectedGoal)
	totalXG := firstXG + secondXG + thirdXG
	assertQuality(t, publication.Games[0], Quality{GameID: 1, TeamID: &team, Role: "team", Attempts: 3, Goals: 2,
		ExpectedGoals: totalXG, GoalsAboveExpected: 2 - totalXG})
	require.Len(t, publication.Players, 2)
	assertQuality(t, publication.Players[0], Quality{GameID: 1, PlayerID: &goalie, Role: "goalie", Attempts: 1, Goals: 1,
		ExpectedGoals: firstXG, GoalsAboveExpected: firstXG - 1})
	assertQuality(t, publication.Players[1], Quality{GameID: 1, PlayerID: &shooter, TeamID: &team, Role: "shooter", Attempts: 3, Goals: 2,
		ExpectedGoals: totalXG, GoalsAboveExpected: 2 - totalXG})
}

func assertQuality(t *testing.T, got, want Quality) {
	t.Helper()
	require.Equal(t, want.GameID, got.GameID)
	require.Equal(t, want.PlayerID, got.PlayerID)
	require.Equal(t, want.TeamID, got.TeamID)
	require.Equal(t, want.Role, got.Role)
	require.Equal(t, want.Attempts, got.Attempts)
	require.Equal(t, want.Goals, got.Goals)
	require.InDelta(t, want.ExpectedGoals, got.ExpectedGoals, xgTestTolerance)
	require.InDelta(t, want.GoalsAboveExpected, got.GoalsAboveExpected, xgTestTolerance)
}

func TestBuildRejectsModelTrainedOnScoringSeason(t *testing.T) {
	_, err := Build(xgmodel.Model{TrainingSeasons: []int32{20202021}}, xgfeature.Dataset{}, 20202021, "regular_season")
	require.ErrorIs(t, err, ErrTemporalLeakage)
}
