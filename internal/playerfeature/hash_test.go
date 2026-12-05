package playerfeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// goldenInputHash is the stored identity of seasonInput(2) under
// player-features-v1. A change here changes every stored snapshot's
// identity: bump CalculationVersion with it.
const goldenInputHash = "player-features-v1:329d23aeb582b7cf6b2596bd4767c3e838f92bc25b415fee883410b4ad994c55"

func TestInputHashGolden(t *testing.T) {
	f, err := Compute(seasonInput(2))
	require.NoError(t, err)
	assert.Equal(t, goldenInputHash, f.InputHash)
	assert.Equal(t, CalculationVersion, f.CalculationVersion)
}

func TestInputHashIsStableAcrossRepeatCalculations(t *testing.T) {
	first, err := Compute(seasonInput(8))
	require.NoError(t, err)
	second, err := Compute(seasonInput(8))
	require.NoError(t, err)
	assert.Equal(t, first, second)
}

func TestInputHashFollowsEveryInputItReads(t *testing.T) {
	base, err := Compute(seasonInput(3))
	require.NoError(t, err)
	tests := map[string]func(*Input){
		"corrected skater stat":    func(in *Input) { in.Skaters[0].Assists++ },
		"corrected goalie stat":    func(in *Input) { in.Goalies[0].Saves-- },
		"corrected decision":       func(in *Input) { in.Goalies[0].Decision = DecisionOvertimeLoss },
		"missing skater row":       func(in *Input) { in.Skaters = in.Skaters[1:] },
		"game no longer final":     func(in *Input) { in.Games[2].State = GameUnfinished },
		"game moved to a new day":  func(in *Input) { in.Games[0].Date = day(0) },
		"later cutoff":             func(in *Input) { in.Cutoff = day(4) },
		"other home club":          func(in *Input) { in.Games[0].HomeTeamID = otherClub },
		"other away club":          func(in *Input) { in.Games[0].AwayTeamID = otherClub },
		"skater row of a trade":    func(in *Input) { in.Skaters[0].TeamID = otherClub },
		"skater row of a player":   func(in *Input) { in.Skaters[0].PlayerID = testSkater + 100 },
		"goalie no longer starter": func(in *Input) { in.Goalies[0].Starter = false },
		"other season":             func(in *Input) { in.Season++ },
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			in := seasonInput(3)
			edit(&in)
			f, err := Compute(in)
			require.NoError(t, err)
			assert.NotEqual(t, base.InputHash, f.InputHash)
		})
	}
}

func TestInputHashIgnoresRowsOfGamesThatAreNotFinal(t *testing.T) {
	in := seasonInput(3)
	in.Games[2].State = GameUnfinished
	before, err := Compute(in)
	require.NoError(t, err)

	in.Skaters[4].Goals += 2 // a live game's running score
	after, err := Compute(in)
	require.NoError(t, err)
	assert.Equal(t, before.InputHash, after.InputHash)
}
