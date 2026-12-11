package xgpublish

import (
	"fmt"
	"sort"
	"time"

	"github.com/sperano/puckdb/internal/xgfeature"
	"github.com/sperano/puckdb/internal/xgmodel"
)

// Build scores every eligible attempt and keeps excluded attempts as explicit
// unscored shot-map rows. Empty-net attempts count for shooters and teams but
// never for goalies.
func Build(model xgmodel.Model, dataset xgfeature.Dataset, season int32, gameType string) (Publication, error) {
	if len(model.TrainingSeasons) == 0 || model.TrainingSeasons[len(model.TrainingSeasons)-1] >= season {
		return Publication{}, ErrTemporalLeakage
	}
	p := Publication{Model: model, Metadata: Metadata{Season: season, GameType: gameType,
		Version: Version, FeatureVersion: dataset.Version, FeatureHash: dataset.SourceHash,
		ModelVersion: model.Version, ModelHash: model.Hash, TrainingCutoff: model.TrainingCutoff,
		SourceMaxGameDate: dataset.SourceMaxGameDate, BuiltAt: time.Now().UTC(),
		Coverage: Coverage{Exclusions: map[xgfeature.Exclusion]int{}}}}
	game := map[string]*Quality{}
	player := map[string]*Quality{}
	for _, row := range dataset.Rows {
		if row.Season != season || row.GameType != gameType {
			return Publication{}, fmt.Errorf("row %d is outside publication", row.EventID)
		}
		shot := Shot{GameID: row.GameID, EventID: row.EventID, GameDate: row.GameDate, Period: row.Period,
			Clock: row.Clock, TeamID: row.TeamID, ShooterID: row.ShooterID, GoalieID: row.GoalieID,
			ShotType: row.ShotType, Location: row.Location, Goal: row.IsGoal, Exclusions: row.Exclusions}
		p.Metadata.Coverage.Candidates++
		for _, reason := range row.Exclusions {
			p.Metadata.Coverage.Exclusions[reason]++
		}
		if row.Situation != nil {
			shot.EmptyNet = row.Situation.EmptyNet
		}
		if shot.EmptyNet {
			p.Metadata.Coverage.EmptyNet++
		}
		if !row.Eligible {
			p.Shots = append(p.Shots, shot)
			continue
		}
		xg, err := model.Predict(dataset.Version, row)
		if err != nil {
			return Publication{}, err
		}
		shot.ExpectedGoal = &xg
		p.Metadata.Coverage.Scored++
		if row.IsGoal {
			p.Metadata.Coverage.Goals++
		}
		addQuality(game, fmt.Sprintf("%d/%d", row.GameID, value(row.TeamID)), row.GameID, nil, row.TeamID, "team", row.IsGoal, xg)
		if row.ShooterID != nil {
			addQuality(player, fmt.Sprintf("s/%d/%d", row.GameID, *row.ShooterID), row.GameID, row.ShooterID, row.TeamID, "shooter", row.IsGoal, xg)
		}
		if !shot.EmptyNet {
			if row.GoalieID == nil {
				p.Metadata.Coverage.MissingGoalie++
			} else {
				addQuality(player, fmt.Sprintf("g/%d/%d", row.GameID, *row.GoalieID), row.GameID, row.GoalieID, nil, "goalie", row.IsGoal, xg)
			}
		}
		p.Shots = append(p.Shots, shot)
	}
	p.Games = qualityValues(game)
	p.Players = qualityValues(player)
	return p, nil
}

func value(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
func addQuality(m map[string]*Quality, key string, gameID int64, playerID, teamID *int64, role string, goal bool, xg float64) {
	q := m[key]
	if q == nil {
		q = &Quality{GameID: gameID, PlayerID: playerID, TeamID: teamID, Role: role}
		m[key] = q
	}
	q.Attempts++
	q.ExpectedGoals += xg
	if goal {
		q.Goals++
	}
	q.GoalsAboveExpected = float64(q.Goals) - q.ExpectedGoals
	if role == "goalie" {
		q.GoalsAboveExpected = q.ExpectedGoals - float64(q.Goals)
	}
}
func qualityValues(m map[string]*Quality) []Quality {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	rows := make([]Quality, 0, len(keys))
	for _, key := range keys {
		rows = append(rows, *m[key])
	}
	return rows
}
