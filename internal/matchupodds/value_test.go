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

	values := StartValues(rules.Categories, players)

	assert.Greater(t, values.Of(1), values.Of(2))
	assert.Greater(t, values.Of(2), values.Of(3))
	assert.Greater(t, values.Of(5), values.Of(6), "fewer goals against, better GAA and SV%")
	for id := int64(1); id <= 6; id++ {
		assert.GreaterOrEqual(t, values.Of(id), forecastFloor, "player %d", id)
	}
	assert.Equal(t, forecastFloor, values.Of(6), "the below-reference goalie is the lowest: shifted to the floor")
	assert.Equal(t, unforecastValue, values.Of(99), "a player the forecast lacks")
	assert.Less(t, unforecastValue, forecastFloor)
}

func TestStartValuesWithoutSpreadGiveEveryoneTheFloor(t *testing.T) {
	values := StartValues(testRules(t).Categories, []forecast.PlayerForecast{
		forecastOf(1, projection.PlayerKindSkater, 1, map[projection.Stat]float64{projection.StatGoals: 1}),
	})
	assert.Equal(t, ValueTable{1: forecastFloor}, values)
}

func TestStartValuesKeepPlayersWithoutContributionAtTheFloor(t *testing.T) {
	skater := projection.PlayerKindSkater
	values := StartValues(testRules(t).Categories, []forecast.PlayerForecast{
		forecastOf(1, skater, 1, map[projection.Stat]float64{projection.StatGoals: 1}),
		forecastOf(2, skater, 1, map[projection.Stat]float64{projection.StatGoals: 2}),
		forecastOf(3, skater, 0, map[projection.Stat]float64{projection.StatGoals: 9}),
	})

	assert.Equal(t, forecastFloor, values.Of(3), "no club games: no contribution, the lowest sum")
	assert.Greater(t, values.Of(1), forecastFloor)
	assert.Greater(t, values.Of(2), values.Of(1))
}

func TestStartValuesWeighCategoriesByTheirSpread(t *testing.T) {
	skater := projection.PlayerKindSkater
	// Goals spread widely, PIM barely: player 1's PIM edge outweighs
	// player 2's goals edge only once each category is divided by its SD.
	values := StartValues(testRules(t).Categories, []forecast.PlayerForecast{
		forecastOf(1, skater, 1, map[projection.Stat]float64{projection.StatGoals: 1.0, projection.StatPenaltyMinutes: 0.2}),
		forecastOf(2, skater, 1, map[projection.Stat]float64{projection.StatGoals: 1.2, projection.StatPenaltyMinutes: 0.1}),
		forecastOf(3, skater, 1, map[projection.Stat]float64{projection.StatPenaltyMinutes: 0.15}),
	})

	assert.Greater(t, values.Of(1), values.Of(2))
}

func TestStartValuesCompareRatiosWithThePooledRate(t *testing.T) {
	goalie := projection.PlayerKindGoalie
	all := testRules(t)
	tests := []struct {
		name    string
		statID  int
		players []forecast.PlayerForecast
	}{
		{
			// Pooled SV% .9125: goalie 1 (.925 on 40 shots) saves 0.5 above
			// it, goalie 2 (.960 on 10) 0.475, goalie 3 (.880 on 30) is below.
			// Raw SV% would put 2 first, raw saves 3 above 2.
			name: "save percentage", statID: statSavePct,
			players: []forecast.PlayerForecast{
				forecastOf(1, goalie, 1, map[projection.Stat]float64{projection.StatShotsAgainst: 40, projection.StatSaves: 37}),
				forecastOf(2, goalie, 1, map[projection.Stat]float64{projection.StatShotsAgainst: 10, projection.StatSaves: 9.6}),
				forecastOf(3, goalie, 1, map[projection.Stat]float64{projection.StatShotsAgainst: 30, projection.StatSaves: 26.4}),
			},
		},
		{
			// Pooled 2.45 goals per 3600 s: goalie 1 (2.0 GAA over 7200 s)
			// allows 0.9 fewer, goalie 2 (1.8 over 3600 s) 0.65 fewer,
			// goalie 3 (4.0) more. Raw GAA would put 2 first.
			name: "goals against average", statID: statGAA,
			players: []forecast.PlayerForecast{
				forecastOf(1, goalie, 1, map[projection.Stat]float64{projection.StatTOISeconds: 7200, projection.StatGoalsAgainst: 4}),
				forecastOf(2, goalie, 1, map[projection.Stat]float64{projection.StatTOISeconds: 3600, projection.StatGoalsAgainst: 1.8}),
				forecastOf(3, goalie, 1, map[projection.Stat]float64{projection.StatTOISeconds: 3600, projection.StatGoalsAgainst: 4}),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rules := Rules{Categories: []Category{categoryByID(t, all, tt.statID)}}
			values := StartValues(rules.Categories, tt.players)

			assert.Greater(t, values.Of(1), values.Of(2))
			assert.Greater(t, values.Of(2), values.Of(3))
			assert.Equal(t, forecastFloor, values.Of(3))
		})
	}
}
