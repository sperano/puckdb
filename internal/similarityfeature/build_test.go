package similarityfeature

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagefeature"
)

func TestBuildNormalizesWithinSeasonAndPosition(t *testing.T) {
	input := testInput(testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10},
		{id: 2, position: "C", points: 20},
		{id: 3, position: "C", points: 30},
		{id: 4, position: "D", points: 100},
		{id: 5, position: "D", points: 200},
		{id: 6, position: "D", points: 300},
	}))

	set, err := Build(input)
	require.NoError(t, err)
	require.Len(t, set.Rows, 6)

	center := findRow(t, set, 2)
	defense := findRow(t, set, 5)
	lowCenter := findFeature(t, findRow(t, set, 1), FeaturePointsPer60)
	highCenter := findFeature(t, findRow(t, set, 3), FeaturePointsPer60)
	assert.Equal(t, PositionCenter, center.PositionGroup)
	assert.Equal(t, PositionDefense, defense.PositionGroup)
	assert.Equal(t, StatusAvailable, findFeature(t, center, FeaturePointsPer60).Status)
	assert.InDelta(t, -1.224744871391589, *lowCenter.Normalized, 1e-12)
	assert.InDelta(t, 1.224744871391589, *highCenter.Normalized, 1e-12)
	assert.Equal(t, testGames, lowCenter.CoveredGames)
	assert.Equal(t, testGames, lowCenter.SampleGames)
	assert.InDelta(t, 0, *findFeature(t, center, FeaturePointsPer60).Normalized, 1e-12)
	assert.InDelta(t, 0, *findFeature(t, defense, FeaturePointsPer60).Normalized, 1e-12)
	assert.Equal(t, 3, findFeature(t, center, FeaturePointsPer60).CohortSize)
}

func TestBuildEraAdjustsRatesAndKeepsAgeOnAFixedScale(t *testing.T) {
	first := testSeason(20202021, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20}, {id: 3, position: "C", points: 30},
	})
	second := testSeason(20242025, []testSkater{
		{id: 4, position: "C", points: 100}, {id: 5, position: "C", points: 200}, {id: 6, position: "C", points: 300},
	})
	for i := range first.Players {
		first.Players[i].BirthDate = time.Date(1993, time.January, 1, 0, 0, 0, 0, time.UTC)
	}
	for i := range second.Players {
		second.Players[i].BirthDate = time.Date(1997, time.January, 1, 0, 0, 0, 0, time.UTC)
	}

	set, err := Build(testInput(first, second))
	require.NoError(t, err)
	oldRate := findFeature(t, findRow(t, set, 3), FeaturePointsPer60)
	newRate := findFeature(t, findRow(t, set, 6), FeaturePointsPer60)
	assert.InDelta(t, *oldRate.Normalized, *newRate.Normalized, 1e-12)
	assert.InDelta(t, 0.2, *findFeature(t, findRow(t, set, 3), FeatureAge).Normalized, 1e-12)
	assert.InDelta(t, 0.2, *findFeature(t, findRow(t, set, 6), FeatureAge).Normalized, 1e-12)
}

func TestBuildPreservesMixedCoverageWithoutZeroImputation(t *testing.T) {
	season := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20}, {id: 3, position: "C", points: 30},
	})
	season.Usage.Skaters[1].PowerPlayShare = usagefeature.Metric{Status: usagefeature.StatusMissing, Games: testGames}
	season.SkaterEdge = []SkaterEdge{{
		PlayerID: 1, ImportedAt: testAsOf.Add(-time.Hour), RegularSeasonComplete: true,
		TopSpeedPercentile: pointer(75),
	}}

	set, err := Build(testInput(season))
	require.NoError(t, err)
	missing := findFeature(t, findRow(t, set, 2), FeaturePowerPlayShare)
	assert.Equal(t, StatusMissing, missing.Status)
	assert.Nil(t, missing.Raw)
	assert.Equal(t, testGames, missing.SampleGames)
	assert.Equal(t, StatusAvailable, findFeature(t, findRow(t, set, 1), FeatureTopSpeedPercentile).Status)
	assert.Equal(t, StatusMissing, findFeature(t, findRow(t, set, 2), FeatureTopSpeedPercentile).Status)
	assert.Equal(t, StatusInsufficientCohort, findFeature(t, findRow(t, set, 1), FeaturePowerPlayShare).Status)
}

func TestBuildMarksSparsePlayersAndCohorts(t *testing.T) {
	season := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20},
		{id: 3, position: "C", points: 30, games: MinSkaterGames - 1},
	})

	set, err := Build(testInput(season))
	require.NoError(t, err)
	sparse := findRow(t, set, 3)
	assert.False(t, sparse.Eligible)
	assert.Contains(t, sparse.Exclusions, "fewer than 20 games")
	assert.Equal(t, StatusInsufficientSample, findFeature(t, sparse, FeaturePointsPer60).Status)
	eligible := findRow(t, set, 1)
	assert.True(t, eligible.Eligible)
	assert.Equal(t, StatusInsufficientCohort, findFeature(t, eligible, FeaturePointsPer60).Status)
}

func TestBuildEnforcesTemporalCutoffsForCoreAndEdgeInputs(t *testing.T) {
	season := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20}, {id: 3, position: "C", points: 30},
	})
	season.SkaterEdge = []SkaterEdge{
		{PlayerID: 1, ImportedAt: testAsOf.Add(time.Hour), RegularSeasonComplete: true, TopSpeedPercentile: pointer(90)},
		{PlayerID: 2, ImportedAt: testAsOf.Add(-time.Hour), RegularSeasonComplete: false, TopSpeedPercentile: pointer(80)},
		{PlayerID: 3, ImportedAt: testAsOf.Add(-time.Hour), RegularSeasonComplete: true, TopSpeedPercentile: pointer(70)},
	}

	set, err := Build(testInput(season))
	require.NoError(t, err)
	assert.Equal(t, StatusMissing, findFeature(t, findRow(t, set, 1), FeatureTopSpeedPercentile).Status)
	assert.Equal(t, StatusMissing, findFeature(t, findRow(t, set, 2), FeatureTopSpeedPercentile).Status)
	assert.Equal(t, StatusAvailable, findFeature(t, findRow(t, set, 3), FeatureTopSpeedPercentile).Status)

	season.Cutoff = testAsOf.AddDate(0, 0, 1)
	season.Production.Cutoff = season.Cutoff
	season.Usage.Cutoff = season.Cutoff
	_, err = Build(testInput(season))
	assert.EqualError(t, err, "similarity features season 20242025: cutoff 2025-07-02 is after as-of 2025-07-01")
}

func TestBuildSeparatesGoaliesAndAppliesGoalieMinimums(t *testing.T) {
	season := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20}, {id: 3, position: "C", points: 30},
	})
	season.Players = append(season.Players, Player{ID: 10, Position: "G"})
	season.Production.Goalies = []playerfeature.GoalieLine{{
		PlayerID: 10, Span: playerfeature.Span{Window: playerfeature.WindowSeason, GamesPlayed: MinGoalieAppearances - 1},
		TOISeconds: 18000, ShotsAgainst: MinGoalieShots - 1, Saves: 180, GoalsAgainst: 19,
	}}

	set, err := Build(testInput(season))
	require.NoError(t, err)
	goalie := findRow(t, set, 10)
	assert.Equal(t, PositionGoalie, goalie.PositionGroup)
	assert.False(t, goalie.Eligible)
	assert.Equal(t, []string{"fewer than 10 appearances", "fewer than 200 shots against"}, goalie.Exclusions)
	assert.Equal(t, StatusInsufficientSample, findFeature(t, goalie, FeatureSavePercentage).Status)
}

func TestBuildIsOrderIndependent(t *testing.T) {
	season := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20}, {id: 3, position: "C", points: 30},
	})
	want, err := Build(testInput(season))
	require.NoError(t, err)
	slices.Reverse(season.Players)
	slices.Reverse(season.Production.Skaters)
	slices.Reverse(season.Usage.Skaters)
	got, err := Build(testInput(season))
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestBuildRejectsMismatchedInputs(t *testing.T) {
	valid := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20}, {id: 3, position: "C", points: 30},
	})
	tests := map[string]struct {
		input Input
		want  string
	}{
		"missing as-of": {
			input: Input{Seasons: []Season{valid}},
			want:  "similarity features: as-of date is required",
		},
		"missing season": {
			input: testInput(Season{}),
			want:  "similarity features: season 0 and cutoff are required",
		},
		"missing cutoff": {
			input: func() Input { changed := valid; changed.Cutoff = time.Time{}; return testInput(changed) }(),
			want:  "similarity features: season 20242025 and cutoff are required",
		},
		"production mismatch": {
			input: func() Input { changed := valid; changed.Production.Season = 20232024; return testInput(changed) }(),
			want:  "similarity features season 20242025: production snapshot does not match its season and cutoff",
		},
		"usage mismatch": {
			input: func() Input {
				changed := valid
				changed.Usage.Cutoff = testCutoff.AddDate(0, 0, -1)
				return testInput(changed)
			}(),
			want: "similarity features season 20242025: usage snapshot does not match its season and cutoff",
		},
		"duplicate player": {
			input: func() Input {
				changed := valid
				changed.Players = append(changed.Players, changed.Players[0])
				return testInput(changed)
			}(),
			want: "similarity features season 20242025: player 1 listed twice",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Build(test.input)
			assert.EqualError(t, err, test.want)
		})
	}
}

func TestBuildReportsUnknownPositionsAndConstantCohorts(t *testing.T) {
	season := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 10},
		{id: 3, position: "C", points: 10}, {id: 4, position: "X", points: 20},
	})

	set, err := Build(testInput(season))
	require.NoError(t, err)
	unknown := findRow(t, set, 4)
	assert.False(t, unknown.Eligible)
	assert.Equal(t, []string{"unknown skater position"}, unknown.Exclusions)
	assert.Equal(t, StatusInsufficientCohort, findFeature(t, findRow(t, set, 1), FeaturePointsPer60).Status)
	assert.Equal(t, StatusInsufficientCohort, findFeature(t, findRow(t, set, 1), FeatureShortHandedShare).Status)
}

func TestBuildDropsInvalidEdgePercentiles(t *testing.T) {
	season := testSeason(20242025, []testSkater{
		{id: 1, position: "C", points: 10}, {id: 2, position: "C", points: 20}, {id: 3, position: "C", points: 30},
	})
	nan := math.NaN()
	season.SkaterEdge = []SkaterEdge{
		{PlayerID: 1, ImportedAt: testAsOf.Add(-time.Hour), RegularSeasonComplete: true,
			TopSpeedPercentile: pointer(101), TopShotSpeedPercentile: pointer(-1), OffensiveZonePercentile: pointer(0)},
		{PlayerID: 2, ImportedAt: testAsOf.Add(-time.Hour), RegularSeasonComplete: true,
			TopSpeedPercentile: pointer(100), TopShotSpeedPercentile: &nan},
	}

	set, err := Build(testInput(season))
	require.NoError(t, err)
	row := findRow(t, set, 1)
	assert.Equal(t, StatusMissing, findFeature(t, row, FeatureTopSpeedPercentile).Status)
	assert.Equal(t, StatusMissing, findFeature(t, row, FeatureTopShotSpeedPercentile).Status)
	assert.Equal(t, StatusAvailable, findFeature(t, row, FeatureOffensiveZonePercentile).Status)
	assert.InDelta(t, -2, *findFeature(t, row, FeatureOffensiveZonePercentile).Normalized, 1e-12)
	boundary := findRow(t, set, 2)
	assert.InDelta(t, 2, *findFeature(t, boundary, FeatureTopSpeedPercentile).Normalized, 1e-12)
	assert.Equal(t, StatusMissing, findFeature(t, boundary, FeatureTopShotSpeedPercentile).Status)
}

const testGames = 30

var (
	testAsOf   = time.Date(2025, time.July, 1, 12, 0, 0, 0, time.UTC)
	testCutoff = time.Date(2025, time.April, 20, 0, 0, 0, 0, time.UTC)
)

type testSkater struct {
	id       int64
	position string
	points   int
	games    int
}

func testInput(seasons ...Season) Input { return Input{AsOf: testAsOf, Seasons: seasons} }

func testSeason(id int, skaters []testSkater) Season {
	season := Season{ID: id, Cutoff: testCutoff}
	season.Production = playerfeature.Features{Season: id, Cutoff: testCutoff}
	season.Usage = usagefeature.Features{Season: id, Cutoff: testCutoff}
	for _, skater := range skaters {
		games := skater.games
		if games == 0 {
			games = testGames
		}
		season.Players = append(season.Players, Player{ID: skater.id, Position: skater.position})
		season.Production.Skaters = append(season.Production.Skaters, playerfeature.SkaterLine{
			PlayerID: skater.id, Span: playerfeature.Span{Window: playerfeature.WindowSeason, GamesPlayed: games},
			TOISeconds: MinSkaterTOISeconds, Points: skater.points, Goals: skater.points / 2, ShotsOnGoal: skater.points * 3,
		})
		season.Usage.Skaters = append(season.Usage.Skaters, usagefeature.SkaterUsage{
			PlayerID: skater.id, Span: playerfeature.Span{Window: playerfeature.WindowSeason, GamesPlayed: games},
			TOIPerGame: metric(18, games), PowerPlayShare: metric(float64(skater.points)/100, games),
			ShortHandedShare: metric(0.1, games), ShotAttemptsPer60: metric(float64(skater.points), games),
		})
	}
	return season
}

func metric(value float64, games int) usagefeature.Metric {
	return usagefeature.Metric{Status: usagefeature.StatusOK, Value: value, CoveredGames: games, Games: games}
}

func findRow(t *testing.T, set Set, playerID int64) PlayerSeason {
	t.Helper()
	for _, row := range set.Rows {
		if row.PlayerID == playerID {
			return row
		}
	}
	t.Fatalf("player %d not found", playerID)
	return PlayerSeason{}
}

func findFeature(t *testing.T, row PlayerSeason, name Name) Feature {
	t.Helper()
	for _, feature := range row.Features {
		if feature.Name == name {
			return feature
		}
	}
	t.Fatalf("feature %s not found", name)
	return Feature{}
}

func pointer(value float64) *float64 { return &value }
