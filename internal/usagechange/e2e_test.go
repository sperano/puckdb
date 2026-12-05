package usagechange

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagefeature"
)

// From box-score rows through usagefeature.ExtractSeries: a skater misses
// five of his club's games and returns with fewer minutes; no shift chart
// was imported, so the strength metrics are missing, never zero.
func TestDetect_FromExtractedSeries(t *testing.T) {
	const games, firstMissed, lastMissed = 41, 31, 35
	in := usagefeature.Input{Season: testSeason, Cutoff: day(games)}
	for g := 1; g <= games; g++ {
		in.Games = append(in.Games, usagefeature.Game{
			Game: playerfeature.Game{
				ID: int64(g), Date: day(g), State: playerfeature.GameFinal, HomeTeamID: homeClub, AwayTeamID: awayClub,
			},
			PlayByPlay: true, Logs: usagefeature.LogsImported,
		})
		if g >= firstMissed && g <= lastMissed {
			continue
		}
		toi := 18 * 60
		if g > lastMissed {
			toi = 13 * 60
		}
		in.Skaters = append(in.Skaters, usagefeature.SkaterGame{
			GameID: int64(g), PlayerID: skaterID, TeamID: homeClub, TOISeconds: toi + int(jitter(g)), ShotsOnGoal: 2,
		})
	}
	series, err := usagefeature.ExtractSeries(in)
	require.NoError(t, err)
	r := detect(t, series)

	toi := comparison(t, r, skaterID, MetricTOIPerGame)
	assert.Equal(t, StatusChange, toi.Status)
	assert.InDelta(t, -5, toi.Delta, delta)
	require.NotNil(t, toi.Break)
	assert.Equal(t, BreakAbsence, toi.Break.Kind)
	assert.Equal(t, lastMissed-firstMissed+1, toi.Break.MissedGames)
	assert.Len(t, toi.Evidence, games-lastMissed)
	for _, m := range []MetricName{MetricEvenTOIPerGame, MetricPowerPlayTOIPerGame, MetricPowerPlayShare} {
		c := comparison(t, r, skaterID, m)
		assert.Equal(t, StatusMissing, c.Status, m)
		assert.Zero(t, c.Recent.CoveredGames, m)
	}
	assert.Equal(t, StatusStable, comparison(t, r, skaterID, MetricShotAttemptsPer60).Status)
}
