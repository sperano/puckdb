package forecast

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGammaAndBetaPosterior(t *testing.T) {
	require.Equal(t, gammaParam{shape: 17, rate: 8}, gammaPosterior(2, 5, 7, 3))
	got := betaPosterior(0.25, 8, 3, 2)
	require.InDelta(t, 5, got.a, 1e-12)
	require.InDelta(t, 8, got.b, 1e-12)
}

func TestGammaParamDraw(t *testing.T) {
	s := newSampler(1, 1)
	require.Equal(t, 0.0, gammaParam{shape: 0, rate: 3}.draw(s))
	require.Equal(t, 0.0, gammaParam{shape: 2, rate: 0}.draw(s))
	require.Greater(t, gammaParam{shape: 2, rate: 3}.draw(s), 0.0)
}

func TestBetaParamDraw(t *testing.T) {
	s := newSampler(1, 1)
	v := betaParam{a: 2, b: 3}.draw(s)
	require.Greater(t, v, 0.0)
	require.Less(t, v, 1.0)
}

func testSkaterPrior(source PriorSource) skaterPrior {
	return skaterPrior{
		source: source, available: 0.8, toi: 1000, shots: 2, assists: 0.5, penalties: 1,
		hits: 1, blocks: 0.5, faceoffs: 10, plusMinus: 0.1, shooting: 0.1, powerPlay: 0.3, faceoffWins: 0.5,
	}
}

func testSkaterTotals() skaterTotals {
	return skaterTotals{
		games: 4, toi: 4400, goals: 1, assists: 3, plusMinus: -2, penalties: 6, powerPlay: 2,
		shots: 12, hits: 4, blocks: 2, faceoffsWon: 20, faceoffsLost: 10,
	}
}

func requireGamma(t *testing.T, shape, rate float64, got gammaParam, msg string) {
	t.Helper()
	require.InDelta(t, shape, got.shape, 1e-9, msg+" shape")
	require.InDelta(t, rate, got.rate, 1e-9, msg+" rate")
}

func requireBeta(t *testing.T, a, b float64, got betaParam, msg string) {
	t.Helper()
	require.InDelta(t, a, got.a, 1e-9, msg+" a")
	require.InDelta(t, b, got.b, 1e-9, msg+" b")
}

func TestNewSkaterPosteriorProjectionPrior(t *testing.T) {
	got := newSkaterPosterior(DefaultConfig(), testSkaterPrior(PriorProjection),
		testSkaterTotals(), availability{played: 2.5, missed: 1.5})
	requireGamma(t, 52, 24, got.shots, "shots")
	requireGamma(t, 13, 24, got.assists, "assists")
	requireGamma(t, 26, 24, got.penalties, "penalties")
	requireGamma(t, 24, 24, got.hits, "hits")
	requireGamma(t, 12, 24, got.blocks, "blocks")
	requireGamma(t, 230, 24, got.faceoffs, "faceoffs")
	requireBeta(t, 31, 281, got.shooting, "shooting")
	requireBeta(t, 17, 37, got.powerPlay, "power play")
	requireBeta(t, 120, 110, got.faceoffWins, "faceoff wins")
	requireBeta(t, 4.1, 1.9, got.available, "available")
	require.InDelta(t, (1000*20+4400)/24.0, got.toi, 1e-9)
	require.InDelta(t, 0.0, got.plusMinus, 1e-12)
}

func TestNewSkaterPosteriorCohortPriorUsesCohortGames(t *testing.T) {
	got := newSkaterPosterior(DefaultConfig(), testSkaterPrior(PriorCohort),
		testSkaterTotals(), availability{})
	requireGamma(t, 22, 9, got.shots, "shots")
	require.InDelta(t, (1000*5+4400)/9.0, got.toi, 1e-9)
	require.InDelta(t, (0.1*5-2)/9, got.plusMinus, 1e-12)
	requireBeta(t, 1.6, 0.4, got.available, "available without games")
}

func TestNewSkaterPosteriorClamps(t *testing.T) {
	t.Run("power-play points above points", func(t *testing.T) {
		tot := testSkaterTotals()
		tot.powerPlay = 10 // points are 4
		got := newSkaterPosterior(DefaultConfig(), testSkaterPrior(PriorProjection), tot, availability{})
		requireBeta(t, 15+4, 35, got.powerPlay, "power play")
	})
	t.Run("goals above shots", func(t *testing.T) {
		tot := testSkaterTotals()
		tot.shots = 1 // goals are 1; make goals exceed
		tot.goals = 3
		got := newSkaterPosterior(DefaultConfig(), testSkaterPrior(PriorProjection), tot, availability{})
		requireBeta(t, 30+3, 270, got.shooting, "shooting")
	})
}

func TestNewGoaliePosterior(t *testing.T) {
	prior := goaliePrior{source: PriorProjection, startShare: 0.6, shotsAgainst: 30, savePct: 0.92}
	totals := goalieTotals{toi: 7200, shotsAgainst: 50, saves: 46, goalsAgainst: 4}
	starts := availability{played: 1.2, missed: 0.8}

	got := newGoaliePosterior(DefaultConfig(), prior, totals, starts)
	requireGamma(t, 650, 22, got.shotsAgainst, "shots against")
	requireBeta(t, 966, 84, got.savePct, "save percentage")
	requireBeta(t, 2.4, 1.6, got.startShare, "start share")

	prior.source = PriorCohort
	got = newGoaliePosterior(DefaultConfig(), prior, totals, starts)
	requireGamma(t, 200, 7, got.shotsAgainst, "cohort shots against")
}

func TestGoalieTotalsAdd(t *testing.T) {
	var tot goalieTotals
	for _, g := range []GoalieGame{
		{Started: true, TOISeconds: 3600, ShotsAgainst: 20, Saves: 20},
		{Started: true, TOISeconds: 3500, ShotsAgainst: 10, Saves: 10},
		{Started: true, Won: true, TOISeconds: 3600, ShotsAgainst: 30, Saves: 29, GoalsAgainst: 1},
		{TOISeconds: 600, ShotsAgainst: 5, Saves: 4, GoalsAgainst: 1},
		{}, // dressed backup, never entered
		{Started: true, TOISeconds: shutoutMinTOI, ShotsAgainst: 1, Saves: 1},
	} {
		tot.add(g)
	}
	require.Equal(t, goalieTotals{
		appearances: 5, starts: 4, toi: 3600 + 3500 + 3600 + 600 + shutoutMinTOI,
		shotsAgainst: 66, saves: 64, goalsAgainst: 2, wins: 1, shutouts: 2,
	}, tot)
}

func TestSkaterTotalsAdd(t *testing.T) {
	var tot skaterTotals
	tot.add(SkaterGame{TOISeconds: 1000, Goals: 1, Assists: 2, PlusMinus: -1, PenaltyMinutes: 2,
		PowerPlayPoints: 1, ShotsOnGoal: 4, Hits: 3, BlockedShots: 1, FaceoffsWon: 5, FaceoffsLost: 6})
	tot.add(SkaterGame{TOISeconds: 500, Goals: 1, PlusMinus: 2, ShotsOnGoal: 1, Hits: 1, FaceoffsWon: 1})
	require.Equal(t, skaterTotals{
		games: 2, toi: 1500, goals: 2, assists: 2, plusMinus: 1, penalties: 2, powerPlay: 1,
		shots: 5, hits: 4, blocks: 1, faceoffsWon: 6, faceoffsLost: 6,
	}, tot)
}
