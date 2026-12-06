package similarityfeature

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagefeature"
)

func TestSkaterRowEligibilityBoundaries(t *testing.T) {
	player := Player{ID: 1, Position: "C"}
	eligible := skaterRow(20242025, player, PositionCenter, playerfeature.SkaterLine{
		Span: playerfeature.Span{GamesPlayed: MinSkaterGames}, TOISeconds: MinSkaterTOISeconds,
	})
	assert.True(t, eligible.Eligible)
	assert.Empty(t, eligible.Exclusions)

	belowTOI := skaterRow(20242025, player, PositionCenter, playerfeature.SkaterLine{
		Span: playerfeature.Span{GamesPlayed: MinSkaterGames}, TOISeconds: MinSkaterTOISeconds - 1,
	})
	assert.False(t, belowTOI.Eligible)
	assert.Equal(t, []string{"fewer than 18000 TOI seconds"}, belowTOI.Exclusions)
}

func TestGoalieRowEligibilityBoundary(t *testing.T) {
	row := goalieRow(20242025, Player{ID: 1, Position: "G"}, playerfeature.GoalieLine{
		Span: playerfeature.Span{GamesPlayed: MinGoalieAppearances}, ShotsAgainst: MinGoalieShots,
	})
	assert.True(t, row.Eligible)
	assert.Empty(t, row.Exclusions)
}

func TestPositionGroup(t *testing.T) {
	tests := map[string]PositionGroup{
		"C": PositionCenter, "LW": PositionWing, "RW": PositionWing, "F": PositionWing,
		"W": PositionWing, "D": PositionDefense, "G": PositionGoalie, "X": "",
	}
	for position, want := range tests {
		t.Run(position, func(t *testing.T) { assert.Equal(t, want, positionGroup(position)) })
	}
}

func TestAgeValueBeforeBirthday(t *testing.T) {
	value := ageValue(time.Date(1993, time.June, 1, 0, 0, 0, 0, time.UTC), 20202021)
	require.NotNil(t, value)
	assert.Equal(t, float64(27), *value)
	assert.Equal(t, float64(0), *fixedNormalization(fixedFeature(FeatureAge, SourceProfile, value)))
}

func TestFeatureCoverageAndReadability(t *testing.T) {
	validRate := rateFeature(FeaturePointsPer60, SourceProduction, 2, true, 30)
	assert.Equal(t, 30, validRate.coveredGames)
	assert.Equal(t, 30, validRate.sampleGames)

	missingRate := rateFeature(FeaturePointsPer60, SourceProduction, 0, false, 30)
	assert.Nil(t, missingRate.value)
	assert.Equal(t, 0, missingRate.coveredGames)
	assert.Equal(t, 30, missingRate.sampleGames)

	partial := metricFeature(FeatureTOIPerGame, usagefeature.Metric{
		Status: usagefeature.StatusPartial, Value: 17, CoveredGames: 20, Games: 30,
	})
	require.NotNil(t, partial.value)
	assert.Equal(t, float64(17), *partial.value)
	assert.Equal(t, 20, partial.coveredGames)
	assert.Equal(t, 30, partial.sampleGames)
}

func TestBuildUsesOnlySeasonWindows(t *testing.T) {
	season := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20}, {id: 3, position: "C", points: 30},
	})
	season.Production.Skaters = append(season.Production.Skaters, playerfeature.SkaterLine{
		PlayerID: 1, Span: playerfeature.Span{Window: playerfeature.WindowLast5, GamesPlayed: 5},
		TOISeconds: 3000, Points: 999,
	})
	season.Usage.Skaters = append(season.Usage.Skaters, usagefeature.SkaterUsage{
		PlayerID: 1, Span: playerfeature.Span{Window: playerfeature.WindowLast5, GamesPlayed: 5},
		TOIPerGame: metric(99, 5),
	})

	set, err := Build(testInput(season))
	require.NoError(t, err)
	require.Len(t, set.Rows, 3)
	row := findRow(t, set, 1)
	assert.Equal(t, testGames, row.Games)
	assert.Equal(t, float64(2), *findFeature(t, row, FeaturePointsPer60).Raw)
	assert.Equal(t, float64(18), *findFeature(t, row, FeatureTOIPerGame).Raw)
}

func TestBuildNormalizesEligibleGoaliesAndGoalieEdge(t *testing.T) {
	season := testSeason(20242025, nil)
	for i, saves := range []int{160, 180, 200} {
		id := int64(i + 1)
		season.Players = append(season.Players, Player{ID: id, Position: "G"})
		season.Production.Goalies = append(season.Production.Goalies, playerfeature.GoalieLine{
			PlayerID: id, Span: playerfeature.Span{Window: playerfeature.WindowSeason, GamesPlayed: MinGoalieAppearances},
			GamesStarted: MinGoalieAppearances, TOISeconds: 18000, ShotsAgainst: MinGoalieShots,
			Saves: saves, GoalsAgainst: MinGoalieShots - saves,
		})
		season.Usage.Goalies = append(season.Usage.Goalies, usagefeature.GoalieUsage{
			PlayerID: id, Window: playerfeature.WindowSeason, Appearances: MinGoalieAppearances,
			StartShare:        metric(float64(i+2)/10, MinGoalieAppearances),
			ShotsAgainstPer60: metric(float64(i+20), MinGoalieAppearances),
		})
	}
	season.Production.Goalies = append(season.Production.Goalies, playerfeature.GoalieLine{
		PlayerID: 1, Span: playerfeature.Span{Window: playerfeature.WindowLast5, GamesPlayed: 5},
		TOISeconds: 9000, ShotsAgainst: 100, Saves: 100,
	})
	season.Usage.Goalies = append(season.Usage.Goalies, usagefeature.GoalieUsage{
		PlayerID: 1, Window: playerfeature.WindowLast5, StartShare: metric(1, 5),
	})
	season.GoalieEdge = []GoalieEdge{
		{PlayerID: 1, ImportedAt: testAsOf.Add(time.Hour), RegularSeasonComplete: true, GoalDiffPer60Percentile: pointer(90)},
		{PlayerID: 2, ImportedAt: testAsOf.Add(-time.Hour), RegularSeasonComplete: false, GoalDiffPer60Percentile: pointer(70)},
		{PlayerID: 3, ImportedAt: testAsOf.Add(-time.Hour), RegularSeasonComplete: true,
			GoalDiffPer60Percentile: pointer(80), GamesAbove900Percentile: pointer(25)},
	}

	set, err := Build(testInput(season))
	require.NoError(t, err)
	require.Len(t, set.Rows, 3)
	low := findRow(t, set, 1)
	high := findRow(t, set, 3)
	assert.True(t, low.Eligible)
	assert.Equal(t, 0.8, *findFeature(t, low, FeatureSavePercentage).Raw)
	assert.Equal(t, 0.2, *findFeature(t, low, FeatureStartShare).Raw)
	assert.InDelta(t, -1.224744871391589, *findFeature(t, low, FeatureSavePercentage).Normalized, 1e-12)
	assert.InDelta(t, -1.224744871391589, *findFeature(t, low, FeatureStartShare).Normalized, 1e-12)
	assert.Equal(t, StatusMissing, findFeature(t, low, FeatureGoalDiffPer60Percentile).Status)
	assert.Equal(t, StatusMissing, findFeature(t, findRow(t, set, 2), FeatureGoalDiffPer60Percentile).Status)
	assert.InDelta(t, 1.2, *findFeature(t, high, FeatureGoalDiffPer60Percentile).Normalized, 1e-12)
	assert.InDelta(t, -1, *findFeature(t, high, FeatureGamesAbove900Percentile).Normalized, 1e-12)
}
