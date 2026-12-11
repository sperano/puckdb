package xgpublish

import (
	"testing"

	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/sperano/puckdb/internal/xgmodel"
	"github.com/stretchr/testify/require"
)

func TestBuildAggregatesShotsAndTreatsEmptyNetsAndMissingGoaliesExplicitly(t *testing.T) {
	team, shooter, goalie := int64(10), int64(20), int64(30)
	regular := xgfeature.Situation{ShootingSkaters: 5, DefendingSkaters: 5, ShootingGoaliePresent: true, Strength: xgfeature.StrengthEven}
	empty := regular
	empty.EmptyNet = true
	empty.Strength = xgfeature.StrengthEmptyNet
	row := func(event int64, goal bool, situation *xgfeature.Situation, goalieID *int64) xgfeature.Row {
		distance, angle := 20.0, 10.0
		return xgfeature.Row{GameID: 1, Season: 20202021, GameDate: "2020-10-01", GameType: "regular_season", EventID: event,
			Period: 1, Clock: "10:00", Type: "shot-on-goal", IsGoal: goal, TeamID: &team, ShooterID: &shooter, GoalieID: goalieID,
			ShotType: "wrist", Distance: &distance, Angle: &angle, Situation: situation, Eligible: true}
	}
	rows := []xgfeature.Row{row(1, true, &regular, &goalie), row(2, true, &empty, nil), row(3, false, &regular, nil),
		{GameID: 1, Season: 20202021, GameDate: "2020-10-01", GameType: "regular_season", EventID: 4, Period: 1,
			Exclusions: []xgfeature.Exclusion{xgfeature.ExcludeMissingCoordinate}}}
	model := xgmodel.Model{Version: xgmodel.Version, FeatureVersion: xgfeature.Version, Kind: "event_model",
		Coefficients: make([]float64, 28), TrainingSeasons: []int32{20192020}, Hash: "model", TrainingCutoff: "2020-04-01"}
	publication, err := Build(model, xgfeature.Dataset{Version: xgfeature.Version, SourceHash: "source", SourceMaxGameDate: "2020-10-01", Rows: rows}, 20202021, "regular_season")
	require.NoError(t, err)
	require.Equal(t, Coverage{Candidates: 4, Scored: 3, Goals: 2, EmptyNet: 1, MissingGoalie: 1,
		Exclusions: map[xgfeature.Exclusion]int{xgfeature.ExcludeMissingCoordinate: 1}}, publication.Metadata.Coverage)
	require.Len(t, publication.Shots, 4)
	require.Nil(t, publication.Shots[3].ExpectedGoal)
	require.Equal(t, []Quality{{GameID: 1, TeamID: &team, Role: "team", Attempts: 3, Goals: 2, ExpectedGoals: 1.5, GoalsAboveExpected: .5}}, publication.Games)
	require.Len(t, publication.Players, 2)
	require.Equal(t, "goalie", publication.Players[0].Role)
	require.Equal(t, -.5, publication.Players[0].GoalsAboveExpected)
	require.Equal(t, "shooter", publication.Players[1].Role)
}

func TestBuildRejectsModelTrainedOnScoringSeason(t *testing.T) {
	_, err := Build(xgmodel.Model{TrainingSeasons: []int32{20202021}}, xgfeature.Dataset{}, 20202021, "regular_season")
	require.ErrorIs(t, err, ErrTemporalLeakage)
}
