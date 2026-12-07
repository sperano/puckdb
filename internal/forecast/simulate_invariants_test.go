package forecast

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

func fxRequireSkaterDraw(t *testing.T, p PlayerForecast, l Line, d int) {
	t.Helper()
	msg := func() []any { return []any{"player %d draw %d", p.PlayerID, d} }
	require.LessOrEqual(t, l[lineGoals], l[lineShotsOnGoal], msg()...)
	require.Equal(t, l[lineGoals]+l[lineAssists], l[linePoints], msg()...)
	require.LessOrEqual(t, l[linePowerPlayPoints], l[linePoints], msg()...)
	require.LessOrEqual(t, l[lineGamesPlayed], int32(p.ClubGames), msg()...)
	for _, stat := range []lineStat{lineGoals, lineAssists, lineHits, lineBlockedShots, linePenaltyMinutes,
		lineFaceoffsWon, lineFaceoffsLost, linePowerPlayPoints, lineShotsOnGoal, lineTOISeconds} {
		require.GreaterOrEqual(t, l[stat], int32(0), msg()...)
	}
	require.Zero(t, l[lineGamesStarted]+l[lineWins]+l[lineShutouts]+l[lineShotsAgainst], msg()...)
	if l[lineGamesPlayed] == 0 {
		require.Equal(t, Line{}, l, msg()...)
	}
	if p.Prior == PriorProjection && p.Position != "C" {
		require.Zero(t, l[lineFaceoffsWon]+l[lineFaceoffsLost], "projected non-centre %d takes no faceoffs", p.PlayerID)
	}
}

func fxRequireGoalieDraw(t *testing.T, p PlayerForecast, l Line, d int) {
	t.Helper()
	msg := func() []any { return []any{"goalie %d draw %d", p.PlayerID, d} }
	require.Equal(t, l[lineShotsAgainst], l[lineSaves]+l[lineGoalsAgainst], msg()...)
	require.LessOrEqual(t, l[lineGamesStarted], int32(p.ClubGames), msg()...)
	require.Equal(t, l[lineGamesStarted], l[lineGamesPlayed], msg()...)
	require.LessOrEqual(t, l[lineShutouts], l[lineGamesStarted], msg()...)
	require.LessOrEqual(t, l[lineWins], l[lineGamesStarted], msg()...)
	require.Equal(t, int32(RegulationSeconds)*l[lineGamesStarted], l[lineTOISeconds], msg()...)
	require.Zero(t, l[lineGoals]+l[lineAssists]+l[linePoints]+l[lineShotsOnGoal], msg()...)
}

// fxClubTotals sums a club's skaters' goals and assists, and its goalies'
// starts, in one draw.
type fxClubTotals struct {
	goals, assists, starts int32
}

func fxTotalsByClub(r Result, d int) map[int64]*fxClubTotals {
	totals := map[int64]*fxClubTotals{}
	for i, p := range r.Players {
		if totals[p.TeamID] == nil {
			totals[p.TeamID] = &fxClubTotals{}
		}
		l := r.Lines[i][d]
		totals[p.TeamID].goals += l[lineGoals]
		totals[p.TeamID].assists += l[lineAssists]
		totals[p.TeamID].starts += l[lineGamesStarted]
	}
	return totals
}

func TestSimulateDrawsKeepEveryLineInvariant(t *testing.T) {
	for name, backupStarts := range map[string]bool{"backup never starts": false, "goalies share starts": true} {
		t.Run(name, func(t *testing.T) {
			r := fxSimulate(t, fxConfig(fxInvariantDraws), fxSeasonOf(backupStarts))
			for d := range fxInvariantDraws {
				for i, p := range r.Players {
					if p.Kind == projection.PlayerKindGoalie {
						fxRequireGoalieDraw(t, p, r.Lines[i][d], d)
					} else {
						fxRequireSkaterDraw(t, p, r.Lines[i][d], d)
					}
				}
				for club, totals := range fxTotalsByClub(r, d) {
					require.LessOrEqual(t, totals.assists, 2*totals.goals, "club %d draw %d", club, d)
				}
			}
		})
	}
}

func TestSimulateGivesEveryClubGameExactlyOneStarter(t *testing.T) {
	for name, backupStarts := range map[string]bool{"backup never starts": false, "goalies share starts": true} {
		t.Run(name, func(t *testing.T) {
			r := fxSimulate(t, fxConfig(fxInvariantDraws), fxSeasonOf(backupStarts))
			shared := 0
			for d := range fxInvariantDraws {
				totals := fxTotalsByClub(r, d)
				// Clubs A and B have a forecast goalie and play 3 games each;
				// club C has none, so its games start nobody.
				require.Equal(t, int32(3), totals[fxClubA].starts, "club A draw %d", d)
				require.Equal(t, int32(3), totals[fxClubB].starts, "club B draw %d", d)
				require.Zero(t, totals[fxClubC].starts, "club C draw %d", d)
				if i, _ := fxForecast(t, r, fxBackupA); r.Lines[i][d][lineGamesStarted] > 0 {
					shared++
				}
			}
			if backupStarts {
				require.Positive(t, shared, "the backup starts in some draw")
			} else {
				require.Zero(t, shared, "a backup with share zero never starts")
			}
		})
	}
}

func TestSimulateSingleGameDecidesShutoutAndWin(t *testing.T) {
	f := fxSeasonOf(true)
	f.Schedule = []Game{fxSchedule[0]}
	r := fxSimulate(t, fxConfig(fxInvariantDraws), f)
	for _, id := range []int64{fxGoalieA, fxBackupA, fxGoalieB} {
		i, _ := fxForecast(t, r, id)
		for d, l := range r.Lines[i] {
			if l[lineGamesStarted] == 0 {
				require.Equal(t, Line{}, l, "goalie %d draw %d without a start has no line", id, d)
				continue
			}
			require.Equal(t, l[lineGoalsAgainst] == 0, l[lineShutouts] == 1, "goalie %d draw %d", id, d)
		}
	}
	// Club B's goalie wins some of the single game's draws and loses others.
	i, _ := fxForecast(t, r, fxGoalieB)
	wins := 0
	for _, l := range r.Lines[i] {
		wins += int(l[lineWins])
	}
	require.Positive(t, wins)
	require.Less(t, wins, fxInvariantDraws)
}

func TestSimulateDateForecastsSumToTheWindow(t *testing.T) {
	r := fxSimulate(t, fxConfig(fxInvariantDraws), fxSeasonOf(true))
	byClub := map[int64][]Game{
		fxClubA: {fxSchedule[0], fxSchedule[1], fxSchedule[3]},
		fxClubB: {fxSchedule[0], fxSchedule[2], fxSchedule[3]},
		fxClubC: {fxSchedule[1], fxSchedule[2]},
	}
	for _, p := range r.Players {
		games := byClub[p.TeamID]
		require.Len(t, p.Dates, len(games), "player %d", p.PlayerID)
		sums := map[projection.Stat]float64{}
		for k, date := range p.Dates {
			require.Equal(t, games[k].ID, date.GameID, "player %d", p.PlayerID)
			require.Equal(t, games[k].Date, date.Date, "player %d", p.PlayerID)
			require.GreaterOrEqual(t, date.PlayProb, 0.0)
			require.LessOrEqual(t, date.PlayProb, 1.0)
			for stat, mean := range date.Means {
				sums[stat] += mean
			}
		}
		for stat, sum := range sums {
			require.InDelta(t, p.Stats[stat].Mean, sum, fxSumTolerance, "player %d %s", p.PlayerID, stat)
		}
		require.NotEmpty(t, sums)
	}
}

func TestSimulateSoleGoalieStartsEveryDate(t *testing.T) {
	r := fxSimulate(t, fxConfig(fxInvariantDraws), fxSeasonOf(false))
	_, goalie := fxForecast(t, r, fxGoalieB)
	require.Len(t, goalie.Dates, 3)
	for _, date := range goalie.Dates {
		require.Equal(t, 1.0, date.PlayProb)
		require.Equal(t, 1.0, date.Means[projection.StatGamesStarted])
		require.Equal(t, 1.0, date.Means[projection.StatGamesPlayed])
		require.Equal(t, float64(RegulationSeconds), date.Means[projection.StatTOISeconds])
	}
	require.Equal(t, Distribution{Mean: 3, P10: 3, P50: 3, P90: 3}, goalie.Stats[projection.StatGamesStarted])

	_, backup := fxForecast(t, r, fxBackupA)
	for _, date := range backup.Dates {
		require.Zero(t, date.PlayProb)
	}
}

func TestSimulateGoalieRatiosAreUndefinedWithoutStarts(t *testing.T) {
	const draws = fxInvariantDraws
	r := fxSimulate(t, fxConfig(draws), fxSeasonOf(false))
	_, backup := fxForecast(t, r, fxBackupA)
	require.Equal(t, map[projection.Stat]int{projection.StatSavePercentage: draws, projection.StatGoalsAgainstAvg: draws}, backup.Undefined)
	require.Equal(t, Distribution{}, backup.Stats[projection.StatSavePercentage])
	require.Equal(t, Distribution{}, backup.Stats[projection.StatGoalsAgainstAvg])

	_, starter := fxForecast(t, r, fxGoalieA)
	require.Zero(t, starter.Undefined[projection.StatGoalsAgainstAvg], "three starts always have ice time")
	require.Less(t, starter.Undefined[projection.StatSavePercentage], draws/10)
	sv := starter.Stats[projection.StatSavePercentage]
	require.Greater(t, sv.Mean, 0.85)
	require.Less(t, sv.Mean, 0.95)
	require.LessOrEqual(t, sv.P10, sv.P50)
	require.LessOrEqual(t, sv.P50, sv.P90)
	gaa := starter.Stats[projection.StatGoalsAgainstAvg]
	require.Greater(t, gaa.Mean, 1.0)
	require.Less(t, gaa.Mean, 4.0)

	_, skater := fxForecast(t, r, fxA1)
	require.Nil(t, skater.Undefined)
	require.NotContains(t, skater.Stats, projection.StatSavePercentage)
	require.False(t, math.IsNaN(sv.SD))
}
