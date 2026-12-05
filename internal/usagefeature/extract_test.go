package usagefeature

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/playerfeature"
)

func TestExtract_RecordsSeasonCutoffAndVersion(t *testing.T) {
	in := skaterInput(1)
	in.Cutoff = day(1).Add(15 * time.Hour)

	f, err := Extract(in)
	require.NoError(t, err)

	assert.Equal(t, testSeason, f.Season)
	assert.Equal(t, day(1), f.Cutoff, "the cutoff is a date")
	assert.Equal(t, "usage-features-v1", f.CalculationVersion)
}

func TestExtract_IgnoresInputOrder(t *testing.T) {
	in := goalieInput()
	more := skaterInput(6)
	in.Skaters, in.SkaterStrength, in.ClubStrength = more.Skaters, more.SkaterStrength, more.ClubStrength
	in.Pairs, in.ShotAttempts = more.Pairs, more.ShotAttempts
	want, err := Extract(in)
	require.NoError(t, err)

	slices.Reverse(in.Games)
	slices.Reverse(in.Skaters)
	slices.Reverse(in.SkaterStrength)
	slices.Reverse(in.ClubStrength)
	slices.Reverse(in.Pairs)
	slices.Reverse(in.ShotAttempts)
	slices.Reverse(in.Goalies)
	got, err := Extract(in)
	require.NoError(t, err)

	assert.Equal(t, want, got)
}

func TestExtract_DropsRowsOfGamesNotFinal(t *testing.T) {
	in := skaterInput(3)
	in.Games[2].State = playerfeature.GameUnfinished

	u := extractSkater(t, in, playerfeature.WindowSeason)

	assert.Equal(t, 2, u.GamesPlayed)
	assert.Equal(t, day(2), u.LastGameDate)
	assert.Equal(t, 2*s1WithS2, u.Linemates.Top[0].SharedSeconds)
}

func TestExtract_RejectsInconsistentInput(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*Input)
		want string
	}{
		"game listed twice": {
			func(in *Input) { in.Games = append(in.Games, in.Games[0]) }, "game 1 listed twice",
		},
		"game after the cutoff": {
			func(in *Input) { in.Cutoff = day(1) }, "game 2 dated 2025-10-02 after the cutoff 2025-10-01",
		},
		"skater row of unknown game": {
			func(in *Input) { in.Skaters[0].GameID = 99 }, "skater row of unknown game 99",
		},
		"duplicate skater row": {
			func(in *Input) { in.Skaters = append(in.Skaters, in.Skaters[0]) }, "skater row of 101 listed twice in game 1",
		},
		"duplicate goalie row": {
			func(in *Input) {
				row := goalieRow(1, g1, homeClub, starter(true), 3600, 30)
				in.Goalies = []GoalieGame{row, row}
			}, "goalie row of 201 listed twice in game 1",
		},
		"strength row of unknown game": {
			func(in *Input) { in.SkaterStrength[0].GameID = 99 }, "skater strength row of unknown game 99",
		},
		"duplicate club strength": {
			func(in *Input) { in.ClubStrength = append(in.ClubStrength, in.ClubStrength[0]) }, "club strength row of 1 listed twice in game 1",
		},
		"duplicate shot attempts": {
			func(in *Input) { in.ShotAttempts = append(in.ShotAttempts, in.ShotAttempts[0]) }, "shot attempts row of 101 listed twice in game 1",
		},
		"pair of unknown game": {
			func(in *Input) { in.Pairs[0].GameID = 99 }, "pair row of unknown game 99",
		},
		"duplicate pair": {
			func(in *Input) { in.Pairs = append(in.Pairs, in.Pairs[0]) }, "pair 101-102 listed twice in game 1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := skaterInput(2)
			tc.edit(&in)
			_, err := Extract(in)
			assert.EqualError(t, err, tc.want)
		})
	}
}
