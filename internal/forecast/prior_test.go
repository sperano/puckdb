package forecast

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

const testSeasonGames = 82

func est(mean float64) projection.Estimate { return projection.Estimate{Mean: mean} }

func projConfig() projection.Config {
	c := projection.Config{}
	c.MaxGames = testSeasonGames
	return c
}

// projLine builds a projection line from stat means.
func projLine(id int64, kind projection.PlayerKind, position string, values map[projection.Stat]float64) projection.PlayerProjection {
	p := projection.PlayerProjection{Kind: kind, Position: position, Values: map[projection.Stat]projection.Estimate{}}
	pid := id
	p.PlayerID = &pid
	for stat, mean := range values {
		p.Values[stat] = est(mean)
	}
	return p
}

// simpleSkaterLine projects games played at toiPerGame seconds, nothing else.
func simpleSkaterLine(id int64, position string, games, toiPerGame float64) projection.PlayerProjection {
	return projLine(id, projection.PlayerKindSkater, position, map[projection.Stat]float64{
		projection.StatGamesPlayed: games,
		projection.StatTOISeconds:  games * toiPerGame,
	})
}

func fullSkaterLine() projection.PlayerProjection {
	return projLine(1, projection.PlayerKindSkater, "C", map[projection.Stat]float64{
		projection.StatGamesPlayed:     60,
		projection.StatTOISeconds:      72000,
		projection.StatGoals:           15,
		projection.StatAssists:         25,
		projection.StatShotsOnGoal:     150,
		projection.StatPenaltyMinutes:  30,
		projection.StatHits:            60,
		projection.StatBlockedShots:    30,
		projection.StatFaceoffsWon:     300,
		projection.StatFaceoffsLost:    200,
		projection.StatPlusMinus:       6,
		projection.StatPowerPlayPoints: 12,
	})
}

func fullGoalieLine() projection.PlayerProjection {
	return projLine(2, projection.PlayerKindGoalie, "G", map[projection.Stat]float64{
		projection.StatGamesPlayed:  52,
		projection.StatGamesStarted: 50,
		projection.StatTOISeconds:   180000,
		projection.StatShotsAgainst: 1500,
		projection.StatSaves:        1380,
		projection.StatWins:         30,
		projection.StatShutouts:     5,
	})
}

func TestSkaterPriorFrom(t *testing.T) {
	got, ok := skaterPriorFrom(fullSkaterLine(), testSeasonGames)
	require.True(t, ok)
	require.Equal(t, PriorProjection, got.source)
	require.InDelta(t, 60.0/82, got.available, 1e-12)
	require.InDelta(t, 1200, got.toi, 1e-9)
	require.InDelta(t, 2.5, got.shots, 1e-12)
	require.InDelta(t, 25.0/60, got.assists, 1e-12)
	require.InDelta(t, 0.5, got.penalties, 1e-12)
	require.InDelta(t, 1.0, got.hits, 1e-12)
	require.InDelta(t, 0.5, got.blocks, 1e-12)
	require.InDelta(t, 500.0/60, got.faceoffs, 1e-12)
	require.InDelta(t, 0.1, got.plusMinus, 1e-12)
	require.InDelta(t, 0.1, got.shooting, 1e-12)
	require.InDelta(t, 0.3, got.powerPlay, 1e-12)
	require.InDelta(t, 0.6, got.faceoffWins, 1e-12)
}

func TestSkaterPriorFromEdgeCases(t *testing.T) {
	t.Run("no games projected", func(t *testing.T) {
		p := fullSkaterLine()
		p.Values[projection.StatGamesPlayed] = est(0)
		_, ok := skaterPriorFrom(p, testSeasonGames)
		require.False(t, ok)
	})
	t.Run("no faceoffs gives the neutral rate", func(t *testing.T) {
		got, ok := skaterPriorFrom(simpleSkaterLine(3, "W", 41, 1000), testSeasonGames)
		require.True(t, ok)
		require.Equal(t, 0.5, got.faceoffWins)
		require.Equal(t, 0.0, got.faceoffs)
		require.Equal(t, 0.0, got.shooting, "no shots: no shooting percentage")
		require.Equal(t, 0.0, got.powerPlay)
		require.Equal(t, 0.5, got.available)
	})
	t.Run("shares clamp to one", func(t *testing.T) {
		p := fullSkaterLine()
		p.Values[projection.StatGamesPlayed] = est(100)
		p.Values[projection.StatGoals] = est(200)
		p.Values[projection.StatPowerPlayPoints] = est(1000)
		got, ok := skaterPriorFrom(p, testSeasonGames)
		require.True(t, ok)
		require.Equal(t, 1.0, got.available)
		require.Equal(t, 1.0, got.shooting)
		require.Equal(t, 1.0, got.powerPlay)
	})
}

func TestGoaliePriorFrom(t *testing.T) {
	got, ok := goaliePriorFrom(fullGoalieLine(), testSeasonGames)
	require.True(t, ok)
	require.Equal(t, PriorProjection, got.source)
	require.InDelta(t, 50.0/82, got.startShare, 1e-12)
	require.InDelta(t, 30.0, got.shotsAgainst, 1e-9)
	require.InDelta(t, 0.92, got.savePct, 1e-12)
	require.InDelta(t, 0.6, got.winRate, 1e-12)
	require.InDelta(t, 0.1, got.shutoutRate, 1e-12)
}

func TestGoaliePriorFromEdgeCases(t *testing.T) {
	t.Run("no time on ice", func(t *testing.T) {
		p := fullGoalieLine()
		p.Values[projection.StatTOISeconds] = est(0)
		_, ok := goaliePriorFrom(p, testSeasonGames)
		require.False(t, ok)
	})
	t.Run("no starts or shots", func(t *testing.T) {
		got, ok := goaliePriorFrom(projLine(4, projection.PlayerKindGoalie, "G",
			map[projection.Stat]float64{projection.StatTOISeconds: 3600}), testSeasonGames)
		require.True(t, ok)
		require.Equal(t, 0.0, got.startShare)
		require.Equal(t, 0.0, got.savePct)
		require.Equal(t, 0.0, got.winRate)
		require.Equal(t, 0.0, got.shutoutRate)
	})
}

func TestCohortOf(t *testing.T) {
	tests := []struct {
		kind     projection.PlayerKind
		position string
		want     cohort
	}{
		{projection.PlayerKindSkater, "C", cohortForward},
		{projection.PlayerKindSkater, "L", cohortForward},
		{projection.PlayerKindSkater, "R", cohortForward},
		{projection.PlayerKindSkater, "", cohortForward},
		{projection.PlayerKindSkater, "D", cohortDefense},
		{projection.PlayerKindSkater, "G", cohortGoalie},
		{projection.PlayerKindGoalie, "G", cohortGoalie},
		{projection.PlayerKindGoalie, "", cohortGoalie},
		{projection.PlayerKindGoalie, "D", cohortGoalie},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, cohortOf(tt.kind, tt.position), "%s %q", tt.kind, tt.position)
	}
}

func TestMedian(t *testing.T) {
	id := func(v float64) float64 { return v }
	require.Equal(t, 0.0, median(nil, id))
	require.Equal(t, 7.0, median([]float64{7}, id))
	require.Equal(t, 3.0, median([]float64{9, 1, 3}, id))
	require.Equal(t, 2.5, median([]float64{4, 1, 3, 2}, id))
}

func TestBuildCohortPriors(t *testing.T) {
	snapshot := projection.Snapshot{Config: projConfig(), Players: []projection.PlayerProjection{
		simpleSkaterLine(1, "C", 82, 1000),
		simpleSkaterLine(2, "L", 60, 1200),
		simpleSkaterLine(3, "R", 40, 1400),
		simpleSkaterLine(4, "C", 19, 9000), // below cohortMinGames: ignored
		simpleSkaterLine(5, "D", 82, 1500),
		simpleSkaterLine(6, "D", 20, 1700), // exactly cohortMinGames: kept
		fullGoalieLine(),
		projLine(7, projection.PlayerKindGoalie, "G", map[projection.Stat]float64{
			projection.StatGamesPlayed: 30, // no time on ice: no prior
		}),
	}}
	got := buildCohortPriors(snapshot)

	f := got.skaters[cohortForward]
	require.Equal(t, PriorCohort, f.source)
	require.InDelta(t, 60.0/82, f.available, 1e-12)
	require.InDelta(t, 1200, f.toi, 1e-9)
	require.Equal(t, 0.5, f.faceoffWins)

	d := got.skaters[cohortDefense]
	require.InDelta(t, (1500+1700)/2.0, d.toi, 1e-9)
	require.InDelta(t, (1.0+20.0/82)/2, d.available, 1e-12)

	g := got.goalie
	require.Equal(t, PriorCohort, g.source)
	require.InDelta(t, 50.0/82, g.startShare, 1e-12)
	require.InDelta(t, 30.0, g.shotsAgainst, 1e-9)
	require.InDelta(t, 0.92, g.savePct, 1e-12)
}

func TestBuildCohortPriorsGoalieMinimumGames(t *testing.T) {
	goalie := func(id int64, games, shotsPer60 float64) projection.PlayerProjection {
		return projLine(id, projection.PlayerKindGoalie, "G", map[projection.Stat]float64{
			projection.StatGamesPlayed:  games,
			projection.StatGamesStarted: games,
			projection.StatTOISeconds:   games * RegulationSeconds,
			projection.StatShotsAgainst: games * shotsPer60,
			projection.StatSaves:        games * shotsPer60 * 0.9,
		})
	}
	got := buildCohortPriors(projection.Snapshot{Config: projConfig(), Players: []projection.PlayerProjection{
		fullGoalieLine(),                // 30 shots against per 60
		goalie(8, cohortMinGames-1, 60), // below cohortMinGames: ignored
		goalie(9, cohortMinGames, 40),   // exactly cohortMinGames: kept
	}})
	require.InDelta(t, (30.0+40.0)/2, got.goalie.shotsAgainst, 1e-9)
}

func TestBuildCohortPriorsEmpty(t *testing.T) {
	got := buildCohortPriors(projection.Snapshot{Config: projConfig()})
	for _, c := range []cohort{cohortForward, cohortDefense} {
		p, ok := got.skaters[c]
		require.True(t, ok)
		require.Equal(t, skaterPrior{source: PriorCohort, faceoffWins: 0.5}, p)
	}
	require.Equal(t, goaliePrior{source: PriorCohort}, got.goalie)
}
