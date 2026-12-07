package forecast

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

const (
	fxInvariantDraws = 300
	fxSumTolerance   = 1e-9
)

func fxConfig(draws int) Config {
	cfg := DefaultConfig()
	cfg.Draws = draws
	return cfg
}

func fxSimulate(t *testing.T, cfg Config, f fxSeasonData) Result {
	t.Helper()
	result, err := Simulate(cfg, f.input())
	require.NoError(t, err)
	return result
}

func fxForecast(t *testing.T, r Result, id int64) (int, PlayerForecast) {
	t.Helper()
	for i, p := range r.Players {
		if p.PlayerID == id {
			return i, p
		}
	}
	require.Failf(t, "player not forecast", "player %d", id)
	return 0, PlayerForecast{}
}

func TestSimulateRefusesInvalidInput(t *testing.T) {
	t.Run("invalid config", func(t *testing.T) {
		cfg := fxConfig(0)
		_, err := Simulate(cfg, fxSeasonOf(false).input())
		require.ErrorContains(t, err, "forecast config: draws must be in [1, 20000], got 0")
	})
	t.Run("skater row on the cutoff", func(t *testing.T) {
		f := fxSeasonOf(false)
		f.Skaters = append(f.Skaters, SkaterGame{PlayerID: fxA1, GameID: 11, TeamID: fxClubA, Date: fxCutoff})
		_, err := Simulate(fxConfig(10), f.input())
		require.ErrorIs(t, err, ErrLeakage)
	})
	t.Run("goalie row after the cutoff", func(t *testing.T) {
		f := fxSeasonOf(false)
		f.Goalies = append(f.Goalies, GoalieGame{PlayerID: fxGoalieA, GameID: 11, TeamID: fxClubA, Date: fxDate(11, 3)})
		_, err := Simulate(fxConfig(10), f.input())
		require.ErrorIs(t, err, ErrLeakage)
	})
	t.Run("played game on the cutoff", func(t *testing.T) {
		f := fxSeasonOf(false)
		f.Played = append(append([]Game{}, f.Played...), Game{ID: 99, Date: fxCutoff, HomeTeamID: fxClubA, AwayTeamID: fxClubB})
		_, err := Simulate(fxConfig(10), f.input())
		require.ErrorIs(t, err, ErrLeakage)
	})
	t.Run("window starting before the cutoff", func(t *testing.T) {
		in := fxSeasonOf(false).input()
		in.From = fxDate(10, 31)
		_, err := Simulate(fxConfig(10), in)
		require.ErrorIs(t, err, ErrWindow)
	})
}

func TestSimulateIsDeterministicInSeed(t *testing.T) {
	f := fxSeasonOf(true)
	a := fxSimulate(t, fxConfig(200), f)
	b := fxSimulate(t, fxConfig(200), f)
	require.Equal(t, a.Lines, b.Lines)
	require.Equal(t, a.Players, b.Players)

	other := fxConfig(200)
	other.Seed = 2
	c := fxSimulate(t, other, f)
	require.NotEqual(t, a.Lines, c.Lines)
}

func TestSimulateEchoesWindowAndCoverage(t *testing.T) {
	r := fxSimulate(t, fxConfig(20), fxSeasonOf(false))
	require.Equal(t, fxSeason, r.Season)
	require.Equal(t, fxCutoff, r.Cutoff)
	require.Equal(t, fxCutoff, r.From)
	require.Equal(t, fxThrough, r.Through)
	require.Len(t, r.Lines, 12)
	require.Len(t, r.Lines[0], 20)
	require.Equal(t, Coverage{
		Players: 12, ProjectionPrior: 9, CohortPrior: 3, Sparse: 12,
		PlayedGames: 6, ScheduledGames: 4,
	}, r.Coverage)
	ids := make([]int64, len(r.Players))
	for i, p := range r.Players {
		ids[i] = p.PlayerID
	}
	require.Equal(t, []int64{101, 102, 103, 104, 191, 192, 201, 202, 203, 291, 301, 302}, ids)
}

func TestSimulateForecastsClubGamesAndPriorSource(t *testing.T) {
	r := fxSimulate(t, fxConfig(20), fxSeasonOf(false))
	clubGames := map[int64]int{fxClubA: 3, fxClubB: 3, fxClubC: 2}
	for _, p := range r.Players {
		require.Equal(t, clubGames[p.TeamID], p.ClubGames, "player %d", p.PlayerID)
	}
	_, projected := fxForecast(t, r, fxA1)
	require.Equal(t, PriorProjection, projected.Prior)
	_, unprojected := fxForecast(t, r, fxA3)
	require.Equal(t, PriorCohort, unprojected.Prior)
	_, goalie := fxForecast(t, r, fxGoalieA)
	require.Equal(t, PriorProjection, goalie.Prior)
	require.Equal(t, projection.PlayerKindGoalie, goalie.Kind)
	require.Equal(t, "C", projected.Position)
	require.Equal(t, fxClubA, projected.TeamID)
}

func TestSimulateFlagsSparseHistories(t *testing.T) {
	f := fxSeasonOf(false)
	// 101 played all 5 of club A's games; 102 missed one, 104 played one.
	for _, tc := range []struct {
		sparseGames int
		sparse      map[int64]bool
		count       int
	}{
		{0, map[int64]bool{fxA1: false, fxA2: false, fxA4: false}, 0},
		{1, map[int64]bool{fxA1: false, fxA2: false, fxA4: false}, 0},
		{2, map[int64]bool{fxA1: false, fxA2: false, fxA4: true}, 1},
		{5, map[int64]bool{fxA1: false, fxA2: true, fxA4: true}, 8},
		{6, map[int64]bool{fxA1: true, fxA2: true, fxA4: true}, 12},
	} {
		cfg := fxConfig(20)
		cfg.SparseGames = tc.sparseGames
		r := fxSimulate(t, cfg, f)
		for id, want := range tc.sparse {
			_, p := fxForecast(t, r, id)
			require.Equal(t, want, p.Sparse, "sparse games %d, player %d (%d games)", tc.sparseGames, id, p.InSeasonGames)
		}
		require.Equal(t, tc.count, r.Coverage.Sparse, "sparse games %d", tc.sparseGames)
	}
	_, p := fxForecast(t, fxSimulate(t, fxConfig(20), f), fxA1)
	require.Equal(t, 5, p.InSeasonGames)
}
