package matchupodds

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

func TestStartsOfResolvesEachStartersGameAndKind(t *testing.T) {
	day1, day2 := testDay, testDay.AddDate(0, 0, 1)
	in := planner.StartsInput{
		Roster: []planner.RosterPlayer{
			{YahooPlayerID: 1, EligiblePositions: []string{"C"}, NHLTeamID: 10},
			{YahooPlayerID: 2, EligiblePositions: []string{"G"}, NHLTeamID: 10},
			{YahooPlayerID: 3, EligiblePositions: []string{"G"}, NHLTeamID: 20},
		},
		Games: []planner.Game{
			{ID: 500, Day: day1, HomeTeamID: 10, AwayTeamID: 20, Playable: false},
			{ID: 501, Day: day1, HomeTeamID: 20, AwayTeamID: 10, Playable: true},
			{ID: 502, Day: day2, HomeTeamID: 30, AwayTeamID: 10, Playable: true},
		},
	}
	lineups := []Lineup{{Date: day1, Started: []int{1, 2, 3}}, {Date: day2, Started: []int{1}}}
	players := map[int]rosterPlayer{1: {nhlID: 8001}, 2: {nhlID: 8002}}
	forecasts := map[int64]forecast.PlayerForecast{8001: {PlayerID: 8001, Kind: projection.PlayerKindSkater}, 8002: {PlayerID: 8002, Kind: projection.PlayerKindGoalie}}

	starts := startsOf(lineups, in.Roster, in.Games, players, forecasts)

	assert.Equal(t, []Start{
		{Date: day1, YahooPlayerID: 1, NHLPlayerID: 8001, Kind: projection.PlayerKindSkater, GameID: 501},
		{Date: day1, YahooPlayerID: 2, NHLPlayerID: 8002, Kind: projection.PlayerKindGoalie, GameID: 501},
		{Date: day1, YahooPlayerID: 3, Kind: projection.PlayerKindGoalie, GameID: 501},
		{Date: day2, YahooPlayerID: 1, NHLPlayerID: 8001, Kind: projection.PlayerKindSkater, GameID: 502},
	}, starts, "the postponed game is skipped; an unmatched goalie is a goalie by his Yahoo position")
}

func TestScheduleOfMergesBothTeamsPlayableGamesOnce(t *testing.T) {
	game := func(id int64, playable bool) planner.Game {
		return planner.Game{ID: id, Day: testDay, HomeTeamID: 10, AwayTeamID: 20, Playable: playable}
	}
	weeks := [2]planner.TeamWeek{
		{Input: planner.StartsInput{Games: []planner.Game{game(1, true), game(2, false)}}},
		{Input: planner.StartsInput{Games: []planner.Game{game(1, true), game(3, true)}}},
	}

	assert.Equal(t, []forecast.Game{
		{ID: 1, Date: testDay, HomeTeamID: 10, AwayTeamID: 20},
		{ID: 3, Date: testDay, HomeTeamID: 10, AwayTeamID: 20},
	}, scheduleOf(weeks))
}

func TestValidateRequestRefusesUnusableRequests(t *testing.T) {
	valid := Request{Season: 2026, LeagueID: 1, TeamID: 3, Now: testDay, Draws: 10}
	require.NoError(t, validateRequest(valid))
	week := func(opponent int, start, end time.Time) *Week {
		return &Week{OpponentTeamID: opponent, Start: start, End: end}
	}
	tests := []struct {
		name   string
		mutate func(*Request)
	}{
		{"no league", func(r *Request) { r.LeagueID = 0 }},
		{"no clock", func(r *Request) { r.Now = time.Time{} }},
		{"no draw", func(r *Request) { r.Draws = 0 }},
		{"too many draws", func(r *Request) { r.Draws = forecast.MaxDraws + 1 }},
		{"no opponent", func(r *Request) { r.Week = week(0, testDay, testDay) }},
		{"the team itself", func(r *Request) { r.Week = week(3, testDay, testDay) }},
		{"no week start", func(r *Request) { r.Week = week(7, time.Time{}, testDay) }},
		{"reversed week", func(r *Request) { r.Week = week(7, testDay, testDay.AddDate(0, 0, -1)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := valid
			tt.mutate(&req)
			require.ErrorIs(t, validateRequest(req), ErrInvalidRequest)
		})
	}
}

func TestDailyLineupsSetsEveryDayOfTheWindow(t *testing.T) {
	c := planner.ConstraintsFor(testSnapshot("head"))
	require.NoError(t, c.Err())
	day1, day2, day3 := testDay, testDay.AddDate(0, 0, 1), testDay.AddDate(0, 0, 2)
	evening := func(id int64, day time.Time, home, away int64) planner.Game {
		return planner.Game{ID: id, Day: day, Start: day.Add(25 * time.Hour), HomeTeamID: home, AwayTeamID: away, Playable: true}
	}
	in := planner.StartsInput{
		From: day1, To: day3, Now: day1.Add(16 * time.Hour),
		Roster: []planner.RosterPlayer{
			{YahooPlayerID: 1, EligiblePositions: []string{"C"}, Slot: "BN", Availability: planner.AvailableHealthy, NHLTeamID: 10},
			{YahooPlayerID: 2, EligiblePositions: []string{"C"}, Slot: "C", Availability: planner.AvailableHealthy, NHLTeamID: 20},
			{YahooPlayerID: 3, EligiblePositions: []string{"C"}, Slot: "C", Availability: planner.AvailableHealthy, NHLTeamID: 30},
		},
		Games: []planner.Game{evening(1, day1, 10, 20), evening(2, day1, 30, 40), evening(3, day2, 20, 40)},
	}
	values := map[int]float64{1: 3, 2: 2, 3: 1}

	lineups := dailyLineups(c, in, func(id int) float64 { return values[id] })

	require.Len(t, lineups, 3)
	assert.Equal(t, day1, lineups[0].Date)
	assert.ElementsMatch(t, []int{1, 2}, lineups[0].Started, "two C seats: the two most valuable centres")
	assert.Equal(t, []int{2}, lineups[1].Started)
	assert.Empty(t, lineups[2].Started)
}
