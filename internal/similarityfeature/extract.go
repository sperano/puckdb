package similarityfeature

import (
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagefeature"
)

func buildSkaters(season Season, players map[int64]Player, usage map[int64]usagefeature.SkaterUsage, edge map[int64]SkaterEdge) []rawRow {
	var rows []rawRow
	for _, line := range season.Production.Skaters {
		if line.Window != playerfeature.WindowSeason {
			continue
		}
		player, ok := players[line.PlayerID]
		if !ok {
			player = Player{ID: line.PlayerID}
		}
		group := positionGroup(player.Position)
		row := skaterRow(season.ID, player, group, line)
		features := skaterFeatures(season.ID, player, line, usage[line.PlayerID], edge[line.PlayerID])
		rows = append(rows, rawRow{row: row, features: features})
	}
	return rows
}

func buildGoalies(season Season, players map[int64]Player, usage map[int64]usagefeature.GoalieUsage, edge map[int64]GoalieEdge) []rawRow {
	var rows []rawRow
	for _, line := range season.Production.Goalies {
		if line.Window != playerfeature.WindowSeason {
			continue
		}
		player, ok := players[line.PlayerID]
		if !ok {
			player = Player{ID: line.PlayerID, Position: "G"}
		}
		row := goalieRow(season.ID, player, line)
		features := goalieFeatures(season.ID, player, line, usage[line.PlayerID], edge[line.PlayerID])
		rows = append(rows, rawRow{row: row, features: features})
	}
	return rows
}

func skaterRow(season int, player Player, group PositionGroup, line playerfeature.SkaterLine) PlayerSeason {
	exclusions := []string{}
	if group == "" || group == PositionGoalie {
		exclusions = append(exclusions, "unknown skater position")
	}
	if line.GamesPlayed < MinSkaterGames {
		exclusions = append(exclusions, fmt.Sprintf("fewer than %d games", MinSkaterGames))
	}
	if line.TOISeconds < MinSkaterTOISeconds {
		exclusions = append(exclusions, fmt.Sprintf("fewer than %d TOI seconds", MinSkaterTOISeconds))
	}
	return PlayerSeason{PlayerID: player.ID, Season: season, PositionGroup: group,
		Games: line.GamesPlayed, Exposure: line.TOISeconds, Eligible: len(exclusions) == 0, Exclusions: exclusions}
}

func goalieRow(season int, player Player, line playerfeature.GoalieLine) PlayerSeason {
	exclusions := []string{}
	appearances := line.GamesPlayed
	if appearances < MinGoalieAppearances {
		exclusions = append(exclusions, fmt.Sprintf("fewer than %d appearances", MinGoalieAppearances))
	}
	if line.ShotsAgainst < MinGoalieShots {
		exclusions = append(exclusions, fmt.Sprintf("fewer than %d shots against", MinGoalieShots))
	}
	return PlayerSeason{PlayerID: player.ID, Season: season, PositionGroup: PositionGoalie,
		Games: appearances, Exposure: line.ShotsAgainst, Eligible: len(exclusions) == 0, Exclusions: exclusions}
}

func skaterFeatures(season int, player Player, line playerfeature.SkaterLine, usage usagefeature.SkaterUsage, edge SkaterEdge) []rawFeature {
	points, pointsOK := line.Per60(line.Points)
	goals, goalsOK := line.Per60(line.Goals)
	shots, shotsOK := line.Per60(line.ShotsOnGoal)
	return []rawFeature{
		fixedFeature(FeatureAge, SourceProfile, ageValue(player.BirthDate, season)),
		rateFeature(FeaturePointsPer60, SourceProduction, points, pointsOK, line.GamesPlayed),
		rateFeature(FeatureGoalsPer60, SourceProduction, goals, goalsOK, line.GamesPlayed),
		rateFeature(FeatureShotsPer60, SourceProduction, shots, shotsOK, line.GamesPlayed),
		metricFeature(FeatureTOIPerGame, usage.TOIPerGame),
		metricFeature(FeaturePowerPlayShare, usage.PowerPlayShare),
		metricFeature(FeatureShortHandedShare, usage.ShortHandedShare),
		metricFeature(FeatureShotAttemptsPer60, usage.ShotAttemptsPer60),
		percentileFeature(FeatureTopSpeedPercentile, edge.TopSpeedPercentile),
		percentileFeature(FeatureTopShotSpeedPercentile, edge.TopShotSpeedPercentile),
		percentileFeature(FeatureOffensiveZonePercentile, edge.OffensiveZonePercentile),
	}
}

func goalieFeatures(season int, player Player, line playerfeature.GoalieLine, usage usagefeature.GoalieUsage, edge GoalieEdge) []rawFeature {
	savePercentage, savePercentageOK := line.SavePercentage()
	gaa, gaaOK := line.GoalsAgainstAverage()
	return []rawFeature{
		fixedFeature(FeatureAge, SourceProfile, ageValue(player.BirthDate, season)),
		rateFeature(FeatureSavePercentage, SourceProduction, savePercentage, savePercentageOK, line.GamesPlayed),
		rateFeature(FeatureGoalsAgainstAverage, SourceProduction, gaa, gaaOK, line.GamesPlayed),
		metricFeature(FeatureStartShare, usage.StartShare),
		metricFeature(FeatureShotsAgainstPer60, usage.ShotsAgainstPer60),
		percentileFeature(FeatureGoalDiffPer60Percentile, edge.GoalDiffPer60Percentile),
		percentileFeature(FeatureGamesAbove900Percentile, edge.GamesAbove900Percentile),
	}
}

func rateFeature(name Name, source Source, value float64, ok bool, games int) rawFeature {
	if !ok {
		return rawFeature{name: name, source: source, sampleGames: games}
	}
	return rawFeature{name: name, source: source, value: floatPointer(value), coveredGames: games, sampleGames: games}
}

func metricFeature(name Name, metric usagefeature.Metric) rawFeature {
	feature := rawFeature{name: name, source: SourceUsage, coveredGames: metric.CoveredGames, sampleGames: metric.Games}
	if metric.Status.Readable() {
		feature.value = floatPointer(metric.Value)
	}
	return feature
}

func fixedFeature(name Name, source Source, value *float64) rawFeature {
	return rawFeature{name: name, source: source, value: value, fixed: true}
}

func percentileFeature(name Name, value *float64) rawFeature {
	return rawFeature{name: name, source: SourceEdge, value: value, fixed: true}
}

func ageValue(birthDate time.Time, season int) *float64 {
	if birthDate.IsZero() {
		return nil
	}
	reference := time.Date(season/10_000+1, time.January, 1, 0, 0, 0, 0, time.UTC)
	age := reference.Year() - birthDate.Year()
	if birthDate.AddDate(age, 0, 0).After(reference) {
		age--
	}
	value := float64(age)
	return &value
}

func positionGroup(position string) PositionGroup {
	switch position {
	case "C":
		return PositionCenter
	case "LW", "RW", "F", "W":
		return PositionWing
	case "D":
		return PositionDefense
	case "G":
		return PositionGoalie
	default:
		return ""
	}
}

func floatPointer(value float64) *float64 { return &value }
