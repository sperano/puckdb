package forecast

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

func TestPaceRatesSkater(t *testing.T) {
	h := newHistory()
	h.kind = projection.PlayerKindSkater
	h.skater = skaterTotals{
		games: 4, goals: 2, assists: 3, plusMinus: -2, penalties: 8, powerPlay: 1,
		shots: 12, hits: 6, blocks: 2, faceoffsWon: 20, faceoffsLost: 10,
	}
	got := paceRates(h, availability{played: 3, missed: 1}, goaliePrior{})
	require.InDelta(t, 0.75, got.available, 1e-12)
	require.InDelta(t, 3, got.shots, 1e-12)
	require.InDelta(t, 0.5, got.goals, 1e-12)
	require.InDelta(t, 0.75, got.assists, 1e-12)
	require.InDelta(t, 0.25, got.powerPlay, 1e-12)
	require.InDelta(t, 2, got.penalties, 1e-12)
	require.InDelta(t, 1.5, got.hits, 1e-12)
	require.InDelta(t, 0.5, got.blocks, 1e-12)
	require.InDelta(t, 7.5, got.faceoffs, 1e-12)
	require.InDelta(t, 2.0/3, got.foWins, 1e-12)
	require.InDelta(t, -0.5, got.plusMinus, 1e-12)
	require.Equal(t, 0.0, got.startShare)
}

func TestPaceRatesSkaterWithoutGames(t *testing.T) {
	h := newHistory()
	h.kind = projection.PlayerKindSkater
	require.Equal(t, simpleRates{}, paceRates(h, availability{}, goaliePrior{}))
	// Club games he missed all: a zero share, zero rates.
	require.Equal(t, simpleRates{}, paceRates(h, availability{missed: 3}, goaliePrior{}))
}

func TestPaceRatesGoalie(t *testing.T) {
	h := newHistory()
	h.kind = projection.PlayerKindGoalie
	h.goalie = goalieTotals{starts: 2, toi: 7200, shotsAgainst: 50, saves: 46, wins: 1, shutouts: 1}
	got := paceRates(h, availability{played: 1, missed: 1}, goaliePrior{savePct: 0.91})
	require.Equal(t, simpleRates{startShare: 0.5, shotsAgainst: 25, savePct: 0.92, winRate: 0.5, shutoutRate: 0.5}, got)
}

func TestPaceRatesGoalieWithoutShotsTakesPriorSavePercentage(t *testing.T) {
	h := newHistory()
	h.kind = projection.PlayerKindGoalie
	got := paceRates(h, availability{played: 1, missed: 3}, goaliePrior{savePct: 0.91})
	require.Equal(t, simpleRates{startShare: 0.25, savePct: 0.91}, got)
}

func TestPreseasonRates(t *testing.T) {
	got := preseasonSkaterRates(skaterPrior{
		available: 0.8, shots: 2, shooting: 0.1, assists: 0.5, powerPlay: 0.3, penalties: 1,
		hits: 1.5, blocks: 0.5, faceoffs: 10, faceoffWins: 0.6, plusMinus: 0.1, toi: 1100,
	})
	require.InDelta(t, 0.8, got.available, 1e-12)
	require.InDelta(t, 2, got.shots, 1e-12)
	require.InDelta(t, 0.2, got.goals, 1e-12)
	require.InDelta(t, 0.5, got.assists, 1e-12)
	require.InDelta(t, 0.21, got.powerPlay, 1e-12, "share of points: 0.3 * (0.2 + 0.5)")
	require.InDelta(t, 1, got.penalties, 1e-12)
	require.InDelta(t, 1.5, got.hits, 1e-12)
	require.InDelta(t, 0.5, got.blocks, 1e-12)
	require.InDelta(t, 10, got.faceoffs, 1e-12)
	require.InDelta(t, 0.6, got.foWins, 1e-12)
	require.InDelta(t, 0.1, got.plusMinus, 1e-12)

	require.Equal(t,
		simpleRates{startShare: 0.6, shotsAgainst: 30, savePct: 0.92, winRate: 0.55, shutoutRate: 0.08},
		preseasonGoalieRates(goaliePrior{startShare: 0.6, shotsAgainst: 30, savePct: 0.92, winRate: 0.55, shutoutRate: 0.08}))
}

var testSkaterRates = simpleRates{
	available: 0.8, shots: 2.5, goals: 0.3, assists: 0.5, powerPlay: 0.2, penalties: 1,
	hits: 1, blocks: 0.5, faceoffs: 8, foWins: 0.5, plusMinus: 0.1,
}

func TestSimpleSkaterGamesInvariants(t *testing.T) {
	cfg := DefaultConfig()
	for _, games := range []int{1, 7, 82} {
		for stream := range uint64(300) {
			line := simpleSkaterGames(cfg, newSampler(21, stream), testSkaterRates, games)
			gp := int(line[lineGamesPlayed])
			require.LessOrEqual(t, gp, games)
			if gp == 0 {
				require.Equal(t, Line{}, line)
				continue
			}
			require.Equal(t, line[lineGoals]+line[lineAssists], line[linePoints])
			require.Zero(t, line[linePenaltyMinutes]%penaltyMinutes)
			for _, s := range []lineStat{lineShotsOnGoal, lineGoals, lineAssists, linePowerPlayPoints,
				lineHits, lineBlockedShots, lineFaceoffsWon, lineFaceoffsLost} {
				require.GreaterOrEqual(t, line[s], int32(0), "stat %d", s)
			}
			require.Zero(t, line[lineShotsAgainst], "a skater has no goalie counts")
		}
	}
}

func TestSimpleSkaterGamesZeroGamesAndZeroShare(t *testing.T) {
	cfg := DefaultConfig()
	s := newSampler(1, 1)
	require.Equal(t, Line{}, simpleSkaterGames(cfg, s, testSkaterRates, 0))
	never := testSkaterRates
	never.available = 0
	require.Equal(t, Line{}, simpleSkaterGames(cfg, s, never, 82))
}

func TestSimpleSkaterGamesAlwaysAvailableMeans(t *testing.T) {
	cfg := DefaultConfig()
	// Distinct rates, so a statistic drawn from another's rate is caught.
	rates := simpleRates{
		available: 1, shots: 2.5, goals: 0.3, assists: 0.5, powerPlay: 0.2, penalties: 0.9,
		hits: 1.5, blocks: 0.7, faceoffs: 8, foWins: 0.6, plusMinus: 0.1,
	}
	const draws = 2000
	const games = 82
	sums := map[lineStat]float64{}
	for stream := range uint64(draws) {
		line := simpleSkaterGames(cfg, newSampler(5, stream), rates, games)
		require.Equal(t, int32(games), line[lineGamesPlayed])
		for i := range lineStatCount {
			sums[i] += float64(line[i])
		}
	}
	mean := func(stat lineStat) float64 { return sums[stat] / draws }
	// Tolerances are about five standard errors of the mean over the draws.
	tests := []struct {
		stat      lineStat
		want, tol float64
	}{
		{lineShotsOnGoal, games * 2.5, 2},
		{lineGoals, games * 0.3, 0.6},
		{lineAssists, games * 0.5, 0.7},
		{linePowerPlayPoints, games * 0.2, 0.5},
		{linePenaltyMinutes, games * 0.9, 1.5},
		{lineHits, games * 1.5, 1.5},
		{lineBlockedShots, games * 0.7, 1},
		{lineFaceoffsWon, games * 8 * 0.6, 3},
		{lineFaceoffsLost, games * 8 * 0.4, 3},
		{linePlusMinus, games * 0.1, 1.5},
	}
	for _, tt := range tests {
		require.InDelta(t, tt.want, mean(tt.stat), tt.tol, lineStats[tt.stat])
	}
	require.InDelta(t, mean(lineGoals)+mean(lineAssists), mean(linePoints), 1e-9)
	require.Equal(t, float64(games), mean(lineGamesPlayed))
}

var testGoalieRates = simpleRates{startShare: 0.6, shotsAgainst: 30, savePct: 0.92, winRate: 0.5, shutoutRate: 0.1}

func TestSimpleGoalieGamesInvariants(t *testing.T) {
	for _, games := range []int{1, 7, 82} {
		for stream := range uint64(300) {
			line := simpleGoalieGames(newSampler(31, stream), testGoalieRates, games)
			starts := line[lineGamesStarted]
			require.LessOrEqual(t, int(starts), games)
			if starts == 0 {
				require.Equal(t, Line{}, line)
				continue
			}
			require.Equal(t, starts, line[lineGamesPlayed])
			require.Equal(t, starts*RegulationSeconds, line[lineTOISeconds])
			require.Equal(t, line[lineShotsAgainst], line[lineSaves]+line[lineGoalsAgainst])
			require.GreaterOrEqual(t, line[lineGoalsAgainst], int32(0))
			require.LessOrEqual(t, line[lineWins], starts)
			require.LessOrEqual(t, line[lineShutouts], starts)
		}
	}
}

func TestSimpleGoalieGamesBounds(t *testing.T) {
	s := newSampler(2, 2)
	require.Equal(t, Line{}, simpleGoalieGames(s, testGoalieRates, 0))
	never := testGoalieRates
	never.startShare = 0
	require.Equal(t, Line{}, simpleGoalieGames(s, never, 82))

	always := testGoalieRates
	always.startShare, always.savePct, always.winRate, always.shutoutRate = 1, 1, 1, 1
	line := simpleGoalieGames(s, always, 10)
	require.Equal(t, int32(10), line[lineGamesStarted], "a full start share starts every game")
	require.Equal(t, int32(10), line[lineWins])
	require.Equal(t, int32(10), line[lineShutouts])
	require.Equal(t, int32(0), line[lineGoalsAgainst])
	require.Equal(t, line[lineShotsAgainst], line[lineSaves])

	over := always
	over.startShare, over.winRate, over.shutoutRate = 1.7, -0.2, 3
	line = simpleGoalieGames(s, over, 10)
	require.Equal(t, int32(10), line[lineGamesStarted], "start share clamps to one")
	require.Equal(t, int32(0), line[lineWins], "win rate clamps to zero")
	require.Equal(t, int32(10), line[lineShutouts], "shutout rate clamps to one")
}
