package usagechange

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagefeature"
)

const (
	testSeason          = 20252026
	homeClub, awayClub  = 1, 2
	thirdClub           = 3
	skaterID            = 101
	starterID, backupID = 201, 202
	jitterSeconds       = 30 // every game alternates base - jitter, base + jitter
	clubPPSeconds       = 360
	clubSHSeconds       = 240
	fullGameSeconds     = 3600
	delta               = 1e-9
)

func day(n int) time.Time {
	return time.Date(2025, time.October, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
}

// schedule is n final games, game i (1-based) on day i, home against away.
func schedule(n int) []usagefeature.Game {
	games := make([]usagefeature.Game, n)
	for i := range games {
		games[i] = usagefeature.Game{
			Game: playerfeature.Game{
				ID: int64(i + 1), Date: day(i + 1), State: playerfeature.GameFinal,
				HomeTeamID: homeClub, AwayTeamID: awayClub,
			},
			ShiftChart: true, PlayByPlay: true, Logs: usagefeature.LogsImported,
		}
	}
	return games
}

func obs(num, den float64) usagefeature.Observation {
	return usagefeature.Observation{Numerator: num, Denominator: den, Covered: true}
}

// jitter alternates -jitterSeconds and +jitterSeconds by game, so a window
// of an even number of games averages exactly its base.
func jitter(game int) float64 {
	if game%2 == 0 {
		return -jitterSeconds
	}
	return jitterSeconds
}

// role is a skater's deployment per game, in seconds.
type role struct {
	toi, powerPlay, shortHanded float64
	shots, ppp                  float64
}

// skaterGame is game number game (its ID and day) of a skater with role r
// on the home club, every input covered.
func skaterGame(game int, r role) usagefeature.SkaterGameUsage {
	toi := r.toi + jitter(game)
	pp := r.powerPlay + jitter(game)/2
	return usagefeature.SkaterGameUsage{
		GameID: int64(game), TeamID: homeClub, Date: day(game),
		TOI:              obs(toi, 1),
		Even:             obs(toi-pp-r.shortHanded, 1),
		PowerPlay:        obs(pp, 1),
		ShortHanded:      obs(r.shortHanded, 1),
		PowerPlayShare:   obs(pp, clubPPSeconds),
		ShortHandedShare: obs(r.shortHanded, clubSHSeconds),
		Shots:            obs(r.shots, toi),
		ShotAttempts:     obs(2*r.shots, toi),
		PowerPlayPoints:  obs(r.ppp, 1),
	}
}

var (
	thirdLine = role{toi: 15 * 60, powerPlay: 30, shortHanded: 60, shots: 2}
	topLine   = role{toi: 19 * 60, powerPlay: 210, shortHanded: 60, shots: 2}
)

// skaterSeries plays games first..last (inclusive) with r.
func skaterSeries(first, last int, r role) []usagefeature.SkaterGameUsage {
	var out []usagefeature.SkaterGameUsage
	for g := first; g <= last; g++ {
		out = append(out, skaterGame(g, r))
	}
	return out
}

func seriesOf(games int, skater []usagefeature.SkaterGameUsage) usagefeature.Series {
	return usagefeature.Series{
		Season: testSeason, Cutoff: day(games), CalculationVersion: usagefeature.CalculationVersion,
		Games:   schedule(games),
		Skaters: []usagefeature.SkaterSeries{{PlayerID: skaterID, Games: skater}},
	}
}

// testRecentGames is the recent window of the scenario tests: shorter than
// the default, so the hand-derived values stay small.
const testRecentGames = 10

func testConfig() Config {
	c := DefaultConfig()
	c.RecentGames = testRecentGames
	return c
}

func detect(t testing.TB, s usagefeature.Series) Report {
	t.Helper()
	r, err := Detect(s, testConfig())
	require.NoError(t, err)
	return r
}

func comparison(t testing.TB, r Report, player int64, m MetricName) Comparison {
	t.Helper()
	for _, c := range r.Comparisons {
		if c.PlayerID == player && c.Metric == m {
			return c
		}
	}
	t.Fatalf("no %s comparison for %d", m, player)
	return Comparison{}
}
