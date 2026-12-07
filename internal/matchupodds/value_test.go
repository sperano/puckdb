package matchupodds

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
)

func forecastOf(id int64, kind projection.PlayerKind, clubGames int, means map[projection.Stat]float64) forecast.PlayerForecast {
	stats := map[projection.Stat]forecast.Distribution{}
	for stat, mean := range means {
		stats[stat] = forecast.Distribution{Mean: mean}
	}
	return forecast.PlayerForecast{PlayerID: id, Kind: kind, ClubGames: clubGames, Stats: stats}
}

func TestStartValuesOrderPlayersByWeightedPerGameContribution(t *testing.T) {
	rules := testRules(t)
	skater := projection.PlayerKindSkater
	goalie := projection.PlayerKindGoalie
	players := []forecast.PlayerForecast{
		// Per club game: 1 goal and 1 PIM, 0.5 and 0.5, 0.5 and 0 (over two games).
		forecastOf(1, skater, 2, map[projection.Stat]float64{projection.StatGoals: 2, projection.StatPenaltyMinutes: 2}),
		forecastOf(2, skater, 2, map[projection.Stat]float64{projection.StatGoals: 1, projection.StatPenaltyMinutes: 1}),
		forecastOf(3, skater, 2, map[projection.Stat]float64{projection.StatGoals: 1}),
		forecastOf(4, skater, 0, map[projection.Stat]float64{projection.StatGoals: 9}),
		// Equal starts and shots; goalie 5 saves more (fewer goals against).
		forecastOf(5, goalie, 1, map[projection.Stat]float64{projection.StatGamesPlayed: 1, projection.StatWins: 0.5,
			projection.StatShotsAgainst: 30, projection.StatSaves: 28, projection.StatGoalsAgainst: 2, projection.StatTOISeconds: 3600}),
		forecastOf(6, goalie, 1, map[projection.Stat]float64{projection.StatGamesPlayed: 1, projection.StatWins: 0.5,
			projection.StatShotsAgainst: 30, projection.StatSaves: 26, projection.StatGoalsAgainst: 4, projection.StatTOISeconds: 3600}),
	}

	values := startValues(rules, players)

	assert.Greater(t, values.of(1), values.of(2))
	assert.Greater(t, values.of(2), values.of(3))
	assert.Greater(t, values.of(5), values.of(6), "fewer goals against, better GAA and SV%")
	for id := int64(1); id <= 6; id++ {
		assert.GreaterOrEqual(t, values.of(id), forecastFloor, "player %d", id)
	}
	assert.Equal(t, forecastFloor, values.of(6), "the below-reference goalie is the lowest: shifted to the floor")
	assert.Equal(t, unforecastValue, values.of(99), "a player the forecast lacks")
	assert.Less(t, unforecastValue, forecastFloor)
}

func TestStartValuesWithoutSpreadGiveEveryoneTheFloor(t *testing.T) {
	values := startValues(testRules(t), []forecast.PlayerForecast{
		forecastOf(1, projection.PlayerKindSkater, 1, map[projection.Stat]float64{projection.StatGoals: 1}),
	})
	assert.Equal(t, valueTable{1: forecastFloor}, values)
}
