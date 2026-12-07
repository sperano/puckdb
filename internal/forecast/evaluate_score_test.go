package forecast

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

// constantDraws is draws copies of a line with goals goals.
func constantDraws(draws int, goals int32) []Line {
	lines := make([]Line, draws)
	for d := range lines {
		lines[d][lineGoals] = goals
	}
	return lines
}

func TestScorePlayersAndClubsScoreEachModelOnItsOwnDraws(t *testing.T) {
	const draws = 3
	// Each model forecasts constant goals, distinct per model and player,
	// so a model scored on another's draws, or a club summed over the
	// wrong rows, changes a value. A constant forecast's CRPS is its
	// absolute error.
	goals := map[string][2]int32{
		ModelJoint:        {1, 0},
		ModelNoClubFactor: {2, 3},
		BaselinePace:      {3, 4},
		BaselinePreseason: {5, 6},
	}
	cd := caseDraws{
		players: []PlayerForecast{
			{PlayerID: 1, Kind: projection.PlayerKindSkater, TeamID: 10, ClubGames: 2},
			{PlayerID: 2, Kind: projection.PlayerKindSkater, TeamID: 10, ClubGames: 2},
		},
		models: map[string][][]Line{},
	}
	for model, g := range goals {
		cd.models[model] = [][]Line{constantDraws(draws, g[0]), constantDraws(draws, g[1])}
	}
	// Player 1 scores once for club 10, then once for club 20 after a
	// trade: two goals of his own, one in club 10's total.
	outcomes, err := windowOutcomes(HoldoutCase{
		Input: Input{From: fxCutoff, Through: fxThrough},
		Skaters: []SkaterGame{
			{PlayerID: 1, TeamID: 10, Date: fxCutoff, Goals: 1},
			{PlayerID: 1, TeamID: 20, Date: fxThrough, Goals: 1},
			{PlayerID: 2, TeamID: 10, Date: fxCutoff},
		},
	})
	require.NoError(t, err)

	scores := map[scoreKey]*score{}
	pit := newSampler(1, 1)
	scorePlayers(cd, outcomes, scores, pit)
	require.Equal(t, 1, scoreClubs(cd, outcomes, scores, pit))

	tests := []struct {
		model                string
		player, club         float64
		playerFcst, clubFcst float64
	}{
		{ModelJoint, (1 + 0) / 2.0, 0, 0.5, 1},
		{ModelNoClubFactor, (0 + 3) / 2.0, 4, 2.5, 5},
		{BaselinePace, (1 + 4) / 2.0, 6, 3.5, 7},
		{BaselinePreseason, (3 + 6) / 2.0, 10, 5.5, 11},
	}
	for _, tt := range tests {
		p := scores[scoreKey{tt.model, ScopePlayer, projection.StatGoals}].metric(tt.model, ScopePlayer, "goals")
		require.Equal(t, 2, p.N, tt.model)
		require.InDelta(t, tt.player, p.MAE, 1e-12, tt.model)
		require.InDelta(t, tt.player, p.CRPS, 1e-12, tt.model)
		require.InDelta(t, tt.playerFcst, p.MeanFcst, 1e-12, tt.model)
		require.InDelta(t, 1.0, p.MeanOutcome, 1e-12, tt.model)

		c := scores[scoreKey{tt.model, ScopeClub, projection.StatGoals}].metric(tt.model, ScopeClub, "goals")
		require.Equal(t, 1, c.N, tt.model)
		require.InDelta(t, tt.club, c.MAE, 1e-12, tt.model)
		require.InDelta(t, tt.club, c.CRPS, 1e-12, tt.model)
		require.InDelta(t, tt.clubFcst, c.MeanFcst, 1e-12, tt.model)
		require.InDelta(t, 1.0, c.MeanOutcome, 1e-12, "only the club-10 row counts (%s)", tt.model)
	}
}
