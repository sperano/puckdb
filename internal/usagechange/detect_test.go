package usagechange

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/usagefeature"
)

// Hand-derived standard errors of a mean over games alternating ±j: the
// spread is j², so the variance of the mean is j²·n/((n-1)·n) = j²/(n-1).
func alternatingStdErr(j float64, baseGames, recentGames int) float64 {
	return math.Sqrt(j*j/float64(baseGames-1) + j*j/float64(recentGames-1))
}

const (
	toiJitterMinutes = float64(jitterSeconds) / secondsPerMinute
	ppJitterMinutes  = toiJitterMinutes / 2
)

func TestDetect_StableUsageHasNoChange(t *testing.T) {
	r := detect(t, seriesOf(40, skaterSeries(1, 40, thirdLine)))

	assert.Equal(t, testSeason, r.Season)
	assert.Equal(t, day(40), r.Cutoff)
	assert.Equal(t, DetectionVersion, r.DetectionVersion)
	assert.Equal(t, usagefeature.CalculationVersion, r.CalculationVersion)
	assert.Equal(t, testConfig(), r.Config)
	assert.Empty(t, r.Changes(CategoryUsage))
	assert.Empty(t, r.Changes(CategoryProduction))

	toi := comparison(t, r, skaterID, MetricTOIPerGame)
	assert.Equal(t, StatusStable, toi.Status)
	assert.Equal(t, Window{
		Games: 30, CoveredGames: 30, FirstGameDate: day(1), LastGameDate: day(30),
		Numerator: 30 * 15 * 60, Denominator: 30, Value: 15,
	}, toi.Baseline)
	assert.Equal(t, Window{
		Games: 10, CoveredGames: 10, FirstGameDate: day(31), LastGameDate: day(40),
		Numerator: 10 * 15 * 60, Denominator: 10, Value: 15,
	}, toi.Recent)
	assert.InDelta(t, 0, toi.Delta, delta)
	assert.InDelta(t, alternatingStdErr(toiJitterMinutes, 30, 10), toi.StdErr, delta)
	assert.Equal(t, DirectionNone, toi.Direction)
	assert.Nil(t, toi.Evidence)
	assert.Nil(t, toi.Break)
}

func TestDetect_BreakoutPromotionIsAUsageChangeWithEvidence(t *testing.T) {
	games := append(skaterSeries(1, 30, thirdLine), skaterSeries(31, 40, topLine)...)
	r := detect(t, seriesOf(40, games))

	toi := comparison(t, r, skaterID, MetricTOIPerGame)
	assert.Equal(t, StatusChange, toi.Status)
	assert.Equal(t, CategoryUsage, toi.Category)
	assert.Equal(t, RoleSkater, toi.Role)
	assert.Equal(t, int64(homeClub), toi.TeamID)
	assert.Equal(t, DirectionUp, toi.Direction)
	assert.InDelta(t, 15, toi.Baseline.Value, delta)
	assert.InDelta(t, 19, toi.Recent.Value, delta)
	assert.InDelta(t, 4, toi.Delta, delta)
	se := alternatingStdErr(toiJitterMinutes, 30, 10)
	assert.InDelta(t, se, toi.StdErr, delta)
	assert.InDelta(t, 4/se, toi.Z, delta)
	assert.InDelta(t, 4-ConfidenceZ*se, toi.CILow, delta)
	assert.InDelta(t, 4+ConfidenceZ*se, toi.CIHigh, delta)
	assert.Equal(t, 10, toi.SupportingGames)
	assert.Equal(t, 10, toi.GamesWithValue)
	require.Len(t, toi.Evidence, 10)
	assert.Equal(t, EvidenceGame{
		GameID: 31, Date: day(31), TeamID: homeClub,
		Numerator: 19*60 + jitterSeconds, Denominator: 1, Value: 19.5, Supports: true,
	}, toi.Evidence[0])
	assert.Equal(t, int64(40), toi.Evidence[9].GameID)

	pp := comparison(t, r, skaterID, MetricPowerPlayTOIPerGame)
	assert.Equal(t, StatusChange, pp.Status)
	assert.InDelta(t, 3, pp.Delta, delta)
	// A ±15 s spread gives an error under the resolution: floored.
	assert.Less(t, alternatingStdErr(ppJitterMinutes, 30, 10), resolutionMinutes)
	assert.InDelta(t, resolutionMinutes, pp.StdErr, delta)
	share := comparison(t, r, skaterID, MetricPowerPlayShare)
	assert.Equal(t, StatusChange, share.Status)
	assert.InDelta(t, 30.0/clubPPSeconds, share.Baseline.Value, delta)
	assert.InDelta(t, 210.0/clubPPSeconds, share.Recent.Value, delta)

	// Even-strength time rose by one minute, precisely measured but under
	// the minimum effect.
	even := comparison(t, r, skaterID, MetricEvenTOIPerGame)
	assert.Equal(t, StatusStable, even.Status)
	assert.InDelta(t, 1, even.Delta, delta)
	assert.Greater(t, even.Z, DefaultMinZ)
	// Unchanged short-handed time: zero spread, so the error is the floor.
	sh := comparison(t, r, skaterID, MetricShortHandedTOIPerGame)
	assert.Equal(t, StatusStable, sh.Status)
	assert.InDelta(t, resolutionMinutes, sh.StdErr, delta)

	var changed []MetricName
	for _, c := range r.Changes(CategoryUsage) {
		changed = append(changed, c.Metric)
	}
	assert.Equal(t, []MetricName{MetricTOIPerGame, MetricPowerPlayTOIPerGame, MetricPowerPlayShare}, changed)
	// Same shots, more minutes: the shot rate fell by under its minimum
	// effect, and stays a production comparison.
	shots := comparison(t, r, skaterID, MetricShotsPer60)
	assert.Equal(t, CategoryProduction, shots.Category)
	assert.Equal(t, StatusStable, shots.Status)
	assert.InDelta(t, 2.0/(19*60)*secondsPerHour-8, shots.Delta, delta)
}

func TestDetect_ProductionStreakIsNotAUsageChange(t *testing.T) {
	hot := thirdLine
	hot.ppp = 1
	r := detect(t, seriesOf(40, append(skaterSeries(1, 30, thirdLine), skaterSeries(31, 40, hot)...)))

	assert.Empty(t, r.Changes(CategoryUsage))
	production := r.Changes(CategoryProduction)
	require.Len(t, production, 1)
	assert.Equal(t, MetricPowerPlayPointsPerGame, production[0].Metric)
	assert.InDelta(t, 1, production[0].Delta, delta)
	// Zero spread on both sides: the error is the per-game resolution.
	assert.InDelta(t, resolutionPerGame, production[0].StdErr, delta)
}

func TestDetect_SmallSamplesAreInsufficient(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		games                      int
		baselineGames, recentGames int
	}{
		{"short baseline", testRecentGames + DefaultMinBaselineGames - 1, DefaultMinBaselineGames - 1, testRecentGames},
		{"no baseline, short recent", DefaultMinRecentGames - 1, 0, DefaultMinRecentGames - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A breakout-sized jump, still not read.
			split := tc.games - tc.recentGames
			games := append(skaterSeries(1, split, thirdLine), skaterSeries(split+1, tc.games, topLine)...)
			r := detect(t, seriesOf(tc.games, games))
			for _, c := range r.Comparisons {
				assert.Equal(t, StatusInsufficientSample, c.Status, c.Metric)
				assert.Equal(t, tc.baselineGames, c.Baseline.Games, c.Metric)
				assert.Equal(t, tc.recentGames, c.Recent.Games, c.Metric)
				assert.Zero(t, c.Recent.Value, c.Metric)
				assert.Zero(t, c.Delta, c.Metric)
				assert.Equal(t, DirectionNone, c.Direction, c.Metric)
				assert.Nil(t, c.Evidence, c.Metric)
			}
		})
	}
}

func TestDetect_DefaultRecentWindowIsFifteenGames(t *testing.T) {
	const games = 50
	r, err := Detect(seriesOf(games, skaterSeries(1, games, thirdLine)), DefaultConfig())
	require.NoError(t, err)
	toi := comparison(t, r, skaterID, MetricTOIPerGame)
	assert.Equal(t, 15, toi.Recent.Games)
	assert.Equal(t, day(36), toi.Recent.FirstGameDate)
	assert.Equal(t, DefaultBaselineGames, toi.Baseline.Games)
}

func TestDetect_ExactMinimumSamplesAreRead(t *testing.T) {
	n := testRecentGames + DefaultMinBaselineGames
	r := detect(t, seriesOf(n, skaterSeries(1, n, thirdLine)))
	toi := comparison(t, r, skaterID, MetricTOIPerGame)
	assert.Equal(t, StatusStable, toi.Status)
	assert.Equal(t, DefaultMinBaselineGames, toi.Baseline.Games)
}

func TestDetect_OnOffPromotionIsNotSustained(t *testing.T) {
	games := skaterSeries(1, 30, thirdLine)
	for g := 31; g <= 40; g++ {
		toi := 15.0 * 60 // exactly the baseline: does not support
		if g%3 == 1 {    // 31, 34, 37, 40
			toi = 24 * 60
		}
		sg := skaterGame(g, thirdLine)
		sg.TOI = obs(toi, 1)
		games = append(games, sg)
	}
	toi := comparison(t, detect(t, seriesOf(40, games)), skaterID, MetricTOIPerGame)

	assert.InDelta(t, 3.6, toi.Delta, delta)
	assert.GreaterOrEqual(t, toi.Z, DefaultMinZ, "large and significant enough")
	assert.Equal(t, 4, toi.SupportingGames)
	assert.Equal(t, 10, toi.GamesWithValue)
	assert.Equal(t, StatusStable, toi.Status, "only 4 of 10 recent games are above the baseline")
	assert.Nil(t, toi.Evidence)
}

func TestDetect_MissingInputIsNeverRead(t *testing.T) {
	games := append(skaterSeries(1, 30, thirdLine), skaterSeries(31, 40, topLine)...)
	for i := 37; i < 40; i++ { // 3 of the 10 recent games: no shift chart
		games[i].Even, games[i].PowerPlay, games[i].ShortHanded = usagefeature.Observation{}, usagefeature.Observation{}, usagefeature.Observation{}
		games[i].PowerPlayShare, games[i].ShortHandedShare = usagefeature.Observation{}, usagefeature.Observation{}
	}
	games[35].PowerPlayPoints = usagefeature.Observation{} // 9 of 10: partial, still read
	for i := 0; i < 7; i++ {                               // 23 of 30 baseline games: below 80 %
		games[i].ShotAttempts = usagefeature.Observation{}
	}
	r := detect(t, seriesOf(40, games))

	for _, m := range []MetricName{
		MetricEvenTOIPerGame, MetricPowerPlayTOIPerGame, MetricShortHandedTOIPerGame,
		MetricPowerPlayShare, MetricShortHandedShare,
	} {
		c := comparison(t, r, skaterID, m)
		assert.Equal(t, StatusMissing, c.Status, m)
		assert.Equal(t, 7, c.Recent.CoveredGames, m)
		assert.Zero(t, c.Recent.Value, m)
	}
	assert.Equal(t, StatusChange, comparison(t, r, skaterID, MetricTOIPerGame).Status)
	ppp := comparison(t, r, skaterID, MetricPowerPlayPointsPerGame)
	assert.Equal(t, StatusStable, ppp.Status)
	assert.Equal(t, 9, ppp.Recent.CoveredGames)
	assert.Equal(t, 9, ppp.GamesWithValue)
	attempts := comparison(t, r, skaterID, MetricShotAttemptsPer60)
	assert.Equal(t, StatusMissing, attempts.Status)
	assert.Equal(t, 23, attempts.Baseline.CoveredGames)
}

func TestDetect_ZeroClubTimeIsNotApplicable(t *testing.T) {
	games := skaterSeries(1, 40, thirdLine)
	for i := range games {
		games[i].ShortHanded = obs(0, 1)
		games[i].ShortHandedShare = obs(0, 0)
	}
	r := detect(t, seriesOf(40, games))
	assert.Equal(t, StatusNotApplicable, comparison(t, r, skaterID, MetricShortHandedShare).Status)
	sh := comparison(t, r, skaterID, MetricShortHandedTOIPerGame)
	assert.Equal(t, StatusStable, sh.Status)
	assert.Zero(t, sh.Recent.Value)
}

func TestDetect_ChangeEvidenceKeepsGamesWithoutDenominatorUnsupported(t *testing.T) {
	games := append(skaterSeries(1, 30, thirdLine), skaterSeries(31, 40, topLine)...)
	games[39].PowerPlayShare = obs(0, 0) // the club had no power play
	share := comparison(t, detect(t, seriesOf(40, games)), skaterID, MetricPowerPlayShare)

	assert.Equal(t, StatusChange, share.Status)
	assert.Equal(t, 9, share.GamesWithValue)
	assert.Equal(t, 9, share.SupportingGames)
	require.Len(t, share.Evidence, 10)
	assert.Equal(t, EvidenceGame{GameID: 40, Date: day(40), TeamID: homeClub}, share.Evidence[9])
}

func TestDetect_ComparisonsAreOrderedByPlayerRoleAndMetric(t *testing.T) {
	s := seriesOf(40, skaterSeries(1, 40, thirdLine))
	s.Skaters = append([]usagefeature.SkaterSeries{{PlayerID: skaterID + 1, Games: skaterSeries(1, 40, thirdLine)}}, s.Skaters...)
	s.Goalies = []usagefeature.GoalieSeries{goalieSeries(starterID, func(int) bool { return true })}
	r := detect(t, s)

	var got []MetricName
	var players []int64
	for _, c := range r.Comparisons {
		got = append(got, c.Metric)
		players = append(players, c.PlayerID)
	}
	var want []MetricName
	for range 2 {
		for _, d := range skaterMetrics {
			want = append(want, d.name)
		}
	}
	want = append(want, MetricStartShare, MetricShotsAgainstPer60)
	assert.Equal(t, want, got)
	assert.Equal(t, int64(skaterID), players[0])
	assert.Equal(t, int64(skaterID+1), players[len(skaterMetrics)])
	assert.Equal(t, int64(starterID), players[len(players)-1])
}

func TestDetect_RefusesAnInvalidConfig(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinZ = 0
	_, err := Detect(seriesOf(1, nil), cfg)
	require.EqualError(t, err, "usage change config: min z 0 must be positive and finite")
}

func TestDetect_SkaterWithoutGamesHasNoComparison(t *testing.T) {
	r := detect(t, seriesOf(5, nil))
	assert.Empty(t, r.Comparisons)
}

// recentTOI is a third-line skater (15 min a game over games 1-30) whose
// games 31-40 have the given minutes, in order.
func recentTOI(t *testing.T, minutes ...float64) Comparison {
	t.Helper()
	require.Len(t, minutes, testRecentGames)
	games := skaterSeries(1, 30, thirdLine)
	for i, m := range minutes {
		g := skaterGame(31+i, thirdLine)
		g.TOI = obs(m*secondsPerMinute, 1)
		games = append(games, g)
	}
	return comparison(t, detect(t, seriesOf(40, games)), skaterID, MetricTOIPerGame)
}

func TestDetect_TooUncertainIsStable(t *testing.T) {
	toi := recentTOI(t, 20, 20, 20, 20, 20, 20, 20, 20, 5, 5)
	assert.InDelta(t, MinEffectTOIMinutes, toi.Delta, delta, "the minimum effect")
	assert.Equal(t, 8, toi.SupportingGames, "sustained")
	assert.Less(t, math.Abs(toi.Z), DefaultMinZ)
	assert.Equal(t, StatusStable, toi.Status, "only |Z| keeps it from a change")
}

func TestDetect_SustainedShareBoundary(t *testing.T) {
	seven := recentTOI(t, 19, 19, 19, 19, 19, 19, 19, 14, 14, 14)
	assert.Equal(t, 7, seven.SupportingGames)
	assert.GreaterOrEqual(t, seven.Z, DefaultMinZ)
	assert.Equal(t, StatusChange, seven.Status, "7 of 10 is the sustained share")

	six := recentTOI(t, 19, 19, 19, 19, 19, 19, 14, 14, 14, 14)
	assert.Equal(t, 6, six.SupportingGames)
	assert.GreaterOrEqual(t, six.Delta, MinEffectTOIMinutes)
	assert.GreaterOrEqual(t, six.Z, DefaultMinZ)
	assert.Equal(t, StatusStable, six.Status, "6 of 10 is under it")
}

func TestDetect_MinimumEffectBoundary(t *testing.T) {
	at := 15 + MinEffectTOIMinutes
	exact := recentTOI(t, at, at, at, at, at, at, at, at, at, at)
	assert.InDelta(t, MinEffectTOIMinutes, exact.Delta, delta)
	assert.Equal(t, StatusChange, exact.Status, "an effect of exactly the minimum is a change")

	below := at - 1.0/secondsPerMinute // one second a game less
	under := recentTOI(t, below, below, below, below, below, below, below, below, below, below)
	assert.Less(t, under.Delta, MinEffectTOIMinutes)
	assert.GreaterOrEqual(t, under.Z, DefaultMinZ)
	assert.Equal(t, StatusStable, under.Status)
}
