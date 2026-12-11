package xgmodel

import (
	"fmt"

	"github.com/sperano/puckdb/internal/xgfeature"
)

func testRow(season int32, index int, goal bool) xgfeature.Row {
	distance := float64(5 + index%80)
	angle := float64((index * 7) % 90)
	team, priorTeam := int64(1), int64(1)
	priorDistance := float64(10 + index%30)
	shotType := shotTypes[index%len(shotTypes)]
	if index%17 == 0 {
		shotType = ""
	}
	if index%19 == 0 {
		shotType = "scoop"
	}
	return xgfeature.Row{
		GameID: int64(index/4 + 1), Season: season, GameDate: fmt.Sprintf("%d-10-%02d", season/10000, index%28+1),
		GameType: "regular_season", EventID: int64(index + 1), Period: int32(index%3 + 1), PeriodType: "REG",
		Type: "shot-on-goal", IsGoal: goal, TeamID: &team, ShooterID: &team,
		ShotType: shotType, Distance: &distance, Angle: &angle,
		Situation: &xgfeature.Situation{ShootingSkaters: 5, DefendingSkaters: 5,
			ShootingGoaliePresent: true, Strength: xgfeature.StrengthEven},
		Prior:    &xgfeature.Prior{Type: "pass", TeamID: &priorTeam, Seconds: 3, Distance: &priorDistance},
		Eligible: true, Exclusions: []xgfeature.Exclusion{},
	}
}

func testDataset(season int32, count int) SeasonDataset {
	dataset := xgfeature.Dataset{Version: xgfeature.Version, SourceHash: fmt.Sprintf("source-%d", season),
		SourceMaxGameDate: fmt.Sprintf("%d-04-15", season/10000)}
	for i := range count {
		goal := i%7 == 0 || (i%11 == 0 && i < count/2)
		dataset.Rows = append(dataset.Rows, testRow(season, i, goal))
	}
	return SeasonDataset{Season: season, Dataset: dataset}
}
