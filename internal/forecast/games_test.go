package forecast

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

const fxGameDraws = 150

// fxUnknownPlayer is an NHL ID the synthetic season never mentions.
const fxUnknownPlayer int64 = 999

func TestSimulateGamesKeepsTheSameDrawsPerGame(t *testing.T) {
	f := fxSeasonOf(true)
	cfg := fxConfig(fxGameDraws)
	plain := fxSimulate(t, cfg, f)
	result, games, err := SimulateGames(cfg, f.input(), []int64{fxA1, fxGoalieA, fxUnknownPlayer})
	require.NoError(t, err)
	require.Equal(t, plain.Lines, result.Lines)
	require.Equal(t, plain.Players, result.Players)

	require.Equal(t, fxGameDraws, games.Draws)
	require.Len(t, games.Players, 2)
	require.NotContains(t, games.Players, fxUnknownPlayer)
	for _, id := range []int64{fxA1, fxGoalieA} {
		i, forecast := fxForecast(t, result, id)
		kept := games.Players[id]
		var dates []int64
		for _, date := range forecast.Dates {
			dates = append(dates, date.GameID)
		}
		require.Equal(t, dates, kept.GameIDs)
		for d := range fxGameDraws {
			var sum Line
			for g := range kept.GameIDs {
				sum.Add(kept.Lines[g][d])
			}
			require.Equal(t, result.Lines[i][d], sum, "player %d draw %d", id, d)
		}
	}
}

func TestSimulateGamesWithNoPlayerKeepsNone(t *testing.T) {
	_, games, err := SimulateGames(fxConfig(fxGameDraws), fxSeasonOf(true).input(), nil)
	require.NoError(t, err)
	require.Empty(t, games.Players)
	require.Equal(t, fxGameDraws, games.Draws)
}

func TestPlayerGameDrawsGame(t *testing.T) {
	var line Line
	require.True(t, line.Set(projection.StatGoals, 2))
	p := PlayerGameDraws{GameIDs: []int64{7, 9}, Lines: [][]Line{{{}}, {line}}}
	lines, ok := p.Game(9)
	require.True(t, ok)
	goals, _ := lines[0].Value(projection.StatGoals)
	require.Equal(t, int32(2), goals)
	_, ok = p.Game(8)
	require.False(t, ok)
}

func TestLineSetRefusesRatios(t *testing.T) {
	var line Line
	require.False(t, line.Set(projection.StatSavePercentage, 1))
	require.Equal(t, Line{}, line)
}

func TestSummarize(t *testing.T) {
	d := Summarize([]float64{4, 0, 2, 2, 2})
	require.Equal(t, Distribution{Mean: 2, SD: 1.2649110640673518, P10: 0.8, P50: 2, P90: 3.2}, d)
	require.Equal(t, Distribution{}, Summarize(nil))
}

func TestSimulateGamesInChunksReplaysSimulateGames(t *testing.T) {
	f := fxSeasonOf(true)
	cfg := fxConfig(fxGameDraws)
	keep := []int64{fxA1, fxGoalieA}
	want, games, err := SimulateGames(cfg, f.input(), keep)
	require.NoError(t, err)
	const chunk = 7 // does not divide fxGameDraws: the last chunk is short

	var firsts []int
	got, err := SimulateGamesInChunks(cfg, f.input(), keep, chunk, func(first int, part GameDraws) error {
		firsts = append(firsts, first)
		require.Equal(t, min(chunk, fxGameDraws-first), part.Draws)
		for _, id := range keep {
			whole, sub := games.Players[id], part.Players[id]
			require.Equal(t, whole.GameIDs, sub.GameIDs)
			for g := range whole.GameIDs {
				require.Equal(t, whole.Lines[g][first:first+part.Draws], sub.Lines[g], "player %d game %d from draw %d", id, g, first)
			}
		}
		return nil
	})

	require.NoError(t, err)
	require.Equal(t, want, got)
	var wantFirsts []int
	for first := 0; first < fxGameDraws; first += chunk {
		wantFirsts = append(wantFirsts, first)
	}
	require.Equal(t, wantFirsts, firsts)
}

func TestSimulateGamesInChunksStopsOnTheVisitError(t *testing.T) {
	stop := errors.New("stop")
	calls := 0
	_, err := SimulateGamesInChunks(fxConfig(fxGameDraws), fxSeasonOf(true).input(), nil, 1, func(int, GameDraws) error {
		calls++
		return stop
	})
	require.ErrorIs(t, err, stop)
	require.Equal(t, 1, calls)
}

func TestSimulateGamesInChunksRefusesAnEmptyChunk(t *testing.T) {
	_, err := SimulateGamesInChunks(fxConfig(fxGameDraws), fxSeasonOf(true).input(), nil, 0, func(int, GameDraws) error { return nil })
	require.ErrorIs(t, err, ErrInvalidChunk)
}
