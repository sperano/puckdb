package forecast

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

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
