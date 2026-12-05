package usagealert

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagechange"
	"github.com/sperano/puckdb/internal/usagefeature"
)

const (
	testSeason       = 20262027
	homeClub         = int64(8)
	awayClub         = int64(10)
	riser            = int64(8_000_001) // TOI 13 -> 19 min after testGames/2 games
	steady           = int64(8_000_002) // TOI 15 min throughout
	newcomer         = int64(8_000_003) // a few games only
	testGames        = 30
	lowTOI, highTOI  = 13 * 60, 19 * 60
	steadyTOI        = 15 * 60
	newcomerGames    = 3
	expectedRiseMins = float64(highTOI-lowTOI) / 60
)

func day(d int) time.Time {
	return time.Date(2026, time.October, d, 0, 0, 0, 0, time.UTC)
}

// jitter varies a game's minutes by a few seconds so a window's spread is
// not zero.
func jitter(g int) int { return g%3*5 - 5 }

// testInput is testGames final games of homeClub: riser's minutes rise
// after the first half with the same two shots a game (so his shots per 60
// fall), steady's stay, newcomer plays the last few. Every game has play
// by play; games 1-2 lack a shift chart, game 3's logs are missing and
// game 4's are unverifiable.
func testInput() usagefeature.Input {
	in := usagefeature.Input{Season: testSeason, Cutoff: day(testGames), InputRevision: 4}
	for g := 1; g <= testGames; g++ {
		logs := usagefeature.LogsImported
		switch g {
		case 3:
			logs = usagefeature.LogsMissing
		case 4:
			logs = usagefeature.LogsUnverifiable
		}
		in.Games = append(in.Games, usagefeature.Game{
			Game: playerfeature.Game{
				ID: int64(g), Date: day(g), State: playerfeature.GameFinal, HomeTeamID: homeClub, AwayTeamID: awayClub,
			},
			ShiftChart: g > 2, PlayByPlay: true, Logs: logs,
		})
		toi := lowTOI
		if g > testGames/2 {
			toi = highTOI
		}
		in.Skaters = append(in.Skaters,
			usagefeature.SkaterGame{GameID: int64(g), PlayerID: riser, TeamID: homeClub, TOISeconds: toi + jitter(g), ShotsOnGoal: 2},
			usagefeature.SkaterGame{GameID: int64(g), PlayerID: steady, TeamID: homeClub, TOISeconds: steadyTOI + jitter(g), ShotsOnGoal: 2})
		if g > testGames-newcomerGames {
			in.Skaters = append(in.Skaters, usagefeature.SkaterGame{GameID: int64(g), PlayerID: newcomer, TeamID: homeClub, TOISeconds: steadyTOI})
		}
	}
	return in
}

func computeTestSet(t *testing.T, in usagefeature.Input) Set {
	t.Helper()
	series, err := usagefeature.ExtractSeries(in)
	require.NoError(t, err)
	set, err := Compute(series, in.InputRevision, usagechange.DefaultConfig())
	require.NoError(t, err)
	return set
}

func findAlert(t *testing.T, set Set, player int64, metric usagechange.MetricName) Alert {
	t.Helper()
	for _, a := range set.Alerts {
		if a.PlayerID == player && a.Metric == metric {
			return a
		}
	}
	require.Failf(t, "no alert", "player %d %s", player, metric)
	return Alert{}
}

func TestCompute_AlertsTheRiseWithItsWindowsAndExpiry(t *testing.T) {
	set := computeTestSet(t, testInput())

	assert.Equal(t, testSeason, set.Season)
	assert.Equal(t, day(testGames), set.Cutoff)
	assert.Equal(t, CalculationVersion, set.CalculationVersion)
	assert.Equal(t, usagefeature.CalculationVersion, set.FeatureVersion)
	assert.Equal(t, usagechange.DetectionVersion, set.DetectionVersion)
	assert.Equal(t, int64(4), set.InputRevision)
	require.Len(t, set.Alerts, 2, "riser's TOI, and his shots per 60 (same shots over more minutes)")
	a := findAlert(t, set, riser, usagechange.MetricTOIPerGame)
	assert.Equal(t, 1, a.Rank, "usage ranks before production")
	shots := findAlert(t, set, riser, usagechange.MetricShotsPer60)
	assert.Equal(t, 2, shots.Rank)
	assert.Equal(t, usagechange.CategoryProduction, shots.Category)
	assert.Equal(t, usagechange.DirectionDown, shots.Direction)
	assert.Equal(t, usagechange.StatusChange, a.Status)
	assert.Equal(t, usagechange.DirectionUp, a.Direction)
	assert.Equal(t, usagechange.CategoryUsage, a.Category)
	assert.InDelta(t, expectedRiseMins, a.Delta, 0.1)
	assert.Equal(t, testGames/2, a.Recent.Games)
	assert.Equal(t, day(testGames/2+1), a.Recent.FirstGameDate)
	assert.Equal(t, day(testGames), a.Recent.LastGameDate)
	assert.Len(t, a.Evidence, testGames/2)
	assert.Equal(t, day(testGames).AddDate(0, 0, AlertLifetimeDays), a.ExpiresOn)
}

func TestCompute_CoverageCountsGamesByInputAndPlayers(t *testing.T) {
	set := computeTestSet(t, testInput())

	c := set.Coverage
	assert.Equal(t, testGames, c.FinalGames)
	assert.Equal(t, testGames-2, c.ShiftChartGames)
	assert.Equal(t, testGames, c.PlayByPlayGames)
	assert.Equal(t, testGames-2, c.LogsImportedGames)
	assert.Equal(t, 1, c.LogsMissingGames)
	assert.Equal(t, 1, c.LogsUnverifiableGames)
	assert.Equal(t, day(testGames), c.LatestGameDate)
	assert.Equal(t, 3, c.Skaters)
	assert.Zero(t, c.Goalies)
	assert.Contains(t, c.Statuses, StatusCount{Metric: usagechange.MetricTOIPerGame, Status: usagechange.StatusChange, Count: 1})
	assert.Contains(t, c.Statuses, StatusCount{Metric: usagechange.MetricShotsPer60, Status: usagechange.StatusChange, Count: 1})
	assert.Contains(t, c.Statuses, StatusCount{Metric: usagechange.MetricTOIPerGame, Status: usagechange.StatusStable, Count: 1})
	assert.Contains(t, c.Statuses, StatusCount{Metric: usagechange.MetricTOIPerGame, Status: usagechange.StatusInsufficientSample, Count: 1})
}

func TestCompute_PlayersCarryEveryMetricStatus(t *testing.T) {
	set := computeTestSet(t, testInput())

	require.Len(t, set.Players, 3)
	assert.Equal(t, []int64{riser, steady, newcomer}, []int64{set.Players[0].PlayerID, set.Players[1].PlayerID, set.Players[2].PlayerID})
	r := set.Players[0]
	assert.Equal(t, usagechange.RoleSkater, r.Role)
	assert.Equal(t, homeClub, r.TeamID)
	assert.Equal(t, usagechange.StatusChange, r.Metrics[usagechange.MetricTOIPerGame])
	assert.Equal(t, usagechange.StatusMissing, r.Metrics[usagechange.MetricEvenTOIPerGame],
		"no strength rows were loaded: the shift-chart metrics read missing, not stable")
	assert.Equal(t, usagechange.StatusStable, set.Players[1].Metrics[usagechange.MetricTOIPerGame])
	assert.Equal(t, usagechange.StatusInsufficientSample, set.Players[2].Metrics[usagechange.MetricTOIPerGame])
}

func TestCompute_IsDeterministicAndHashesTheContent(t *testing.T) {
	first := computeTestSet(t, testInput())
	second := computeTestSet(t, testInput())
	assert.Equal(t, first.ContentHash, second.ContentHash)
	assert.Regexp(t, `^`+CalculationVersion+`:[0-9a-f]{64}$`, first.ContentHash)

	bumped := testInput()
	bumped.InputRevision = 9
	assert.Equal(t, first.ContentHash, computeTestSet(t, bumped).ContentHash, "the revision is not content")

	corrected := testInput()
	corrected.Skaters[len(corrected.Skaters)-1].TOISeconds++ // newcomer's last game: changes no alert, but the statuses' input
	assert.Equal(t, first.ContentHash, computeTestSet(t, corrected).ContentHash,
		"a correction that changes no served value keeps the content")

	changed := testInput()
	for i := range changed.Skaters {
		if changed.Skaters[i].PlayerID == riser && changed.Skaters[i].GameID == testGames {
			changed.Skaters[i].TOISeconds += 60
		}
	}
	assert.NotEqual(t, first.ContentHash, computeTestSet(t, changed).ContentHash, "a corrected alert value is new content")
}

func comparison(player int64, metric usagechange.MetricName, category usagechange.Category, z float64, last time.Time) usagechange.Comparison {
	return usagechange.Comparison{
		PlayerID: player, Role: usagechange.RoleSkater, TeamID: homeClub, Metric: metric, Category: category,
		Status: usagechange.StatusChange, Direction: usagechange.DirectionUp, Z: z,
		Recent: usagechange.Window{Games: 15, CoveredGames: 15, FirstGameDate: day(1), LastGameDate: last},
	}
}

func TestFromReport_RanksUsageFirstThenByZ(t *testing.T) {
	r := usagechange.Report{
		Season: testSeason, Cutoff: day(20), CalculationVersion: usagefeature.CalculationVersion,
		DetectionVersion: usagechange.DetectionVersion,
		Comparisons: []usagechange.Comparison{
			comparison(1, usagechange.MetricShotsPer60, usagechange.CategoryProduction, 9, day(20)),
			comparison(2, usagechange.MetricTOIPerGame, usagechange.CategoryUsage, 2.5, day(20)),
			comparison(3, usagechange.MetricPowerPlayShare, usagechange.CategoryUsage, -4, day(12)),
			{PlayerID: 4, Role: usagechange.RoleSkater, Metric: usagechange.MetricTOIPerGame, Status: usagechange.StatusStable, Z: 50},
		},
	}

	set, err := FromReport(r, nil, 0)
	require.NoError(t, err)

	require.Len(t, set.Alerts, 3, "a stable comparison is no alert")
	assert.Equal(t, []int64{3, 2, 1}, []int64{set.Alerts[0].PlayerID, set.Alerts[1].PlayerID, set.Alerts[2].PlayerID},
		"usage by |Z| (4 before 2.5), then production")
	assert.Equal(t, []int{1, 2, 3}, []int{set.Alerts[0].Rank, set.Alerts[1].Rank, set.Alerts[2].Rank})
	assert.Equal(t, day(12).AddDate(0, 0, AlertLifetimeDays), set.Alerts[0].ExpiresOn,
		"expiry follows the alert's own last recent game, not the cutoff")
}

func TestFromReport_RefusesAReportWithoutSeasonOrCutoff(t *testing.T) {
	_, err := FromReport(usagechange.Report{Cutoff: day(1)}, nil, 0)
	require.ErrorContains(t, err, "no season (0) or cutoff")
	_, err = FromReport(usagechange.Report{Season: testSeason}, nil, 0)
	require.ErrorContains(t, err, "no season (20262027) or cutoff")
}

func TestAlertExpired_ActiveThroughItsExpiryDay(t *testing.T) {
	a := Alert{ExpiresOn: day(20)}
	assert.False(t, a.Expired(day(19)))
	assert.False(t, a.Expired(day(20).Add(23*time.Hour)), "the whole expiry day is active")
	assert.True(t, a.Expired(day(21)))
}

func TestCompute_RefusesAnInvalidConfig(t *testing.T) {
	series, err := usagefeature.ExtractSeries(testInput())
	require.NoError(t, err)
	cfg := usagechange.DefaultConfig()
	cfg.MinZ = 0
	_, err = Compute(series, 0, cfg)
	require.ErrorContains(t, err, "min z 0 must be positive")
}

func TestFromReport_GoaliesCountApart(t *testing.T) {
	r := usagechange.Report{Season: testSeason, Cutoff: day(5), Comparisons: []usagechange.Comparison{
		{PlayerID: 30, Role: usagechange.RoleGoalie, TeamID: homeClub, Metric: usagechange.MetricStartShare, Status: usagechange.StatusStable},
		{PlayerID: 30, Role: usagechange.RoleGoalie, TeamID: homeClub, Metric: usagechange.MetricShotsAgainstPer60, Status: usagechange.StatusNotApplicable},
	}}
	set, err := FromReport(r, nil, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, set.Coverage.Goalies)
	assert.Zero(t, set.Coverage.Skaters)
	assert.Equal(t, map[usagechange.MetricName]usagechange.Status{
		usagechange.MetricStartShare: usagechange.StatusStable, usagechange.MetricShotsAgainstPer60: usagechange.StatusNotApplicable,
	}, set.Players[0].Metrics)
	assert.True(t, set.Coverage.LatestGameDate.IsZero(), "no games: no latest date")
}

func TestFromReport_EqualZBreaksTiesByRoleBeforeMetric(t *testing.T) {
	const player, z = int64(5), 3.0
	skater := comparison(player, usagechange.MetricPowerPlayPointsPerGame, usagechange.CategoryProduction, z, day(20))
	goalie := comparison(player, usagechange.MetricShotsAgainstPer60, usagechange.CategoryProduction, -z, day(20))
	goalie.Role = usagechange.RoleGoalie
	r := usagechange.Report{
		Season: testSeason, Cutoff: day(20), CalculationVersion: usagefeature.CalculationVersion,
		DetectionVersion: usagechange.DetectionVersion, Comparisons: []usagechange.Comparison{skater, goalie},
	}

	set, err := FromReport(r, nil, 0)
	require.NoError(t, err)

	require.Len(t, set.Alerts, 2)
	assert.Equal(t, []usagechange.Role{usagechange.RoleGoalie, usagechange.RoleSkater},
		[]usagechange.Role{set.Alerts[0].Role, set.Alerts[1].Role},
		"same category, |Z| and player: goalie before skater though the skater's metric sorts first")
}
