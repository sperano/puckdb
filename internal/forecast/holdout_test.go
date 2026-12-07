package forecast

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

const fxWindowDays = 7

// fxSplit is a season with one game and one row of each kind on every day
// from the day before the cutoff to the day after the window's end, the
// game and rows of a day carrying that day's offset from the cutoff as ID.
func fxSplit() SeasonData {
	data := SeasonData{Season: fxSeason}
	for offset := -3; offset <= fxWindowDays+1; offset++ {
		date := fxCutoff.AddDate(0, 0, offset)
		id := int64(offset)
		data.Games = append(data.Games, Game{ID: id, Date: date, HomeTeamID: 1, AwayTeamID: 2})
		data.Skaters = append(data.Skaters, SkaterGame{PlayerID: 7, GameID: id, Date: date})
		data.Goalies = append(data.Goalies, GoalieGame{PlayerID: 8, GameID: id, Date: date})
	}
	return data
}

func fxGameIDs(games []Game) []int64 {
	var ids []int64
	for _, g := range games {
		ids = append(ids, g.ID)
	}
	return ids
}

func fxSkaterIDs(rows []SkaterGame) []int64 {
	var ids []int64
	for _, g := range rows {
		ids = append(ids, g.GameID)
	}
	return ids
}

func fxGoalieIDs(rows []GoalieGame) []int64 {
	var ids []int64
	for _, g := range rows {
		ids = append(ids, g.GameID)
	}
	return ids
}

func TestSeasonDataInputSplitsPlayedAndScheduledAtTheCutoff(t *testing.T) {
	prior := projection.Snapshot{TargetSeason: fxSeason}
	through := fxCutoff.AddDate(0, 0, fxWindowDays-1)
	in := fxSplit().Input(prior, fxCutoff, fxCutoff, through)

	require.Equal(t, fxSeason, in.Season)
	require.Equal(t, fxCutoff, in.Cutoff)
	require.Equal(t, fxCutoff, in.From)
	require.Equal(t, through, in.Through)
	require.Equal(t, prior, in.Prior)
	require.Equal(t, []int64{-3, -2, -1}, fxGameIDs(in.Played))
	require.Equal(t, []int64{0, 1, 2, 3, 4, 5, 6}, fxGameIDs(in.Schedule), "the cutoff day starts the window; day +7 is past it")
	require.Equal(t, []int64{-3, -2, -1}, fxSkaterIDs(in.Skaters), "a row on the cutoff day is the window's, not history")
	require.Equal(t, []int64{-3, -2, -1}, fxGoalieIDs(in.Goalies))
}

func TestSeasonDataInputLeavesGamesBeforeTheWindowOutOfBoth(t *testing.T) {
	from := fxCutoff.AddDate(0, 0, 2)
	in := fxSplit().Input(projection.Snapshot{}, fxCutoff, from, from.AddDate(0, 0, 1))
	require.Equal(t, []int64{2, 3}, fxGameIDs(in.Schedule))
	require.Equal(t, []int64{-3, -2, -1}, fxGameIDs(in.Played), "days 0 and 1 are neither played nor scheduled")
}

func TestSeasonDataHoldoutScoresTheWindowDays(t *testing.T) {
	c := fxSplit().Holdout(projection.Snapshot{}, fxCutoff, fxWindowDays)
	through := fxCutoff.AddDate(0, 0, fxWindowDays-1)
	require.Equal(t, fxCutoff, c.Input.From)
	require.Equal(t, through, c.Input.Through, "a window of seven days ends six days after the cutoff")
	require.Equal(t, []int64{0, 1, 2, 3, 4, 5, 6}, fxGameIDs(c.Input.Schedule))
	require.Equal(t, []int64{-3, -2, -1}, fxGameIDs(c.Input.Played))
	require.Equal(t, []int64{0, 1, 2, 3, 4, 5, 6}, fxSkaterIDs(c.Skaters), "outcome rows only from the window, the cutoff day included")
	require.Equal(t, []int64{0, 1, 2, 3, 4, 5, 6}, fxGoalieIDs(c.Goalies))
	require.Equal(t, []int64{-3, -2, -1}, fxSkaterIDs(c.Input.Skaters))
}

func TestSeasonDataHoldoutOfOneDayIsTheCutoffDay(t *testing.T) {
	c := fxSplit().Holdout(projection.Snapshot{}, fxCutoff, 1)
	require.Equal(t, fxCutoff, c.Input.Through)
	require.Equal(t, []int64{0}, fxGameIDs(c.Input.Schedule))
	require.Equal(t, []int64{0}, fxSkaterIDs(c.Skaters))
	require.Equal(t, []int64{0}, fxGoalieIDs(c.Goalies))
}

func TestCutoffs(t *testing.T) {
	day := func(d int) time.Time { return fxDate(time.November, d) }
	tests := []struct {
		name        string
		first, last time.Time
		step        int
		want        []time.Time
	}{
		{"steps from first to last inclusive", day(1), day(15), 7, []time.Time{day(1), day(8), day(15)}},
		{"stops before a last that no step reaches", day(1), day(14), 7, []time.Time{day(1), day(8)}},
		{"single cutoff", day(3), day(3), 7, []time.Time{day(3)}},
		{"daily", day(1), day(3), 1, []time.Time{day(1), day(2), day(3)}},
		{"first after last", day(5), day(4), 1, nil},
		{"zero step", day(1), day(15), 0, nil},
		{"negative step", day(1), day(15), -7, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, Cutoffs(tc.first, tc.last, tc.step))
		})
	}
}
