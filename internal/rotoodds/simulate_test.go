package rotoodds

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
)

const (
	skaterA = 8001
	skaterB = 8002
	game1   = 101
	game2   = 102
)

// goalsOnly keeps the goals category alone.
func goalsOnly(t *testing.T, perSlot int) Rules {
	rules := testRules(t, perSlot)
	k, _ := category(t, rules, statGoals)
	rules.Categories = rules.Categories[k : k+1]
	return rules
}

func start(nhlID int64, slot string, game int64, d int) Start {
	return Start{Date: day(1, d), YahooPlayerID: int(nhlID - 8000), NHLPlayerID: nhlID, Kind: projection.PlayerKindSkater, Slot: slot, GameID: game}
}

func TestSimulateRanksTheTeamsInEachDraw(t *testing.T) {
	in := Input{Rules: goalsOnly(t, 0), Draws: 2, Teams: []Team{
		{TeamID: 1, Current: goals(10), Starts: []Start{start(skaterA, "C", game1, 5)}},
		{TeamID: 2, Current: goals(12)},
		{TeamID: 3, Current: goals(5)},
	}}
	games := forecast.GameDraws{Draws: 2, Players: map[int64]forecast.PlayerGameDraws{
		skaterA: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{{skaterLine(t, 3), skaterLine(t, 0)}}},
	}}

	odds, err := Simulate(in, games)

	require.NoError(t, err)
	assert.False(t, odds.Settled)
	team := odds.Teams[0]
	assert.Equal(t, 2.0, team.CurrentPoints)
	assert.Equal(t, Place{Better: 1}, team.CurrentPlace)
	assert.Equal(t, []float64{0.5, 0.5, 0}, team.Rank, "13 goals beat 12 in one draw, 10 do not in the other")
	assert.InDelta(t, 1.5, team.ExpectedRank, probDelta)
	assert.Equal(t, 2.5, team.Points.Mean)
	assert.Equal(t, []float64{0.5, 0.5, 0}, odds.Teams[1].Rank)
	assert.Equal(t, []float64{0, 0, 1}, odds.Teams[2].Rank)
	goalsOdds := team.Categories[0]
	assert.Equal(t, 10.0, goalsOdds.Current)
	assert.True(t, goalsOdds.CurrentDefined)
	assert.Equal(t, 11.5, goalsOdds.Final.Mean)
	assert.Equal(t, TeamCoverage{Starts: 1}, team.Coverage)
	assert.Equal(t, []PositionGames{
		{Position: "C", Final: forecast.Distribution{Mean: 1, P10: 1, P50: 1, P90: 1}},
		{Position: "Util"}, {Position: "G"},
	}, team.Games, "no limit: games are counted, none exhausted")

	again, err := Simulate(in, games)
	require.NoError(t, err)
	assert.Equal(t, odds, again)
}

func TestSimulateSharesTiedFinishes(t *testing.T) {
	in := Input{Rules: goalsOnly(t, 0), Draws: 1, Teams: []Team{
		{TeamID: 1, Current: goals(10), Starts: []Start{start(skaterA, "C", game1, 5)}},
		{TeamID: 2, Current: goals(12)},
	}}
	games := forecast.GameDraws{Draws: 1, Players: map[int64]forecast.PlayerGameDraws{
		skaterA: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{{skaterLine(t, 2)}}},
	}}

	odds, err := Simulate(in, games)

	require.NoError(t, err)
	for _, team := range odds.Teams {
		assert.Equal(t, []float64{0.5, 0.5}, team.Rank, "tied at 12: each holds half of first and half of second")
		assert.Equal(t, 1.0, team.Tied)
		assert.Equal(t, 1.5, team.Points.Mean)
	}
}

func TestSimulateDropsStartsOfAnExhaustedPosition(t *testing.T) {
	const perSlot = 3 // C: 2 slots, 6 games
	in := Input{Rules: goalsOnly(t, perSlot), Draws: 1, Teams: []Team{
		{TeamID: 1, Current: goals(10), Used: map[string]int64{"C": 5, "Util": 3}, Starts: []Start{
			start(skaterA, "C", game1, 5), start(skaterB, "C", game1, 5), // 5 of 6 used: the whole day counts
			start(skaterA, "C", game2, 6),    // 7 of 6 used: lost
			start(skaterB, "Util", game2, 6), // Util exhausted before the season's rest: lost
		}},
		{TeamID: 2, Current: goals(12)},
	}}
	games := forecast.GameDraws{Draws: 1, Players: map[int64]forecast.PlayerGameDraws{
		skaterA: {GameIDs: []int64{game1, game2}, Lines: [][]forecast.Line{{skaterLine(t, 1)}, {skaterLine(t, 4)}}},
		skaterB: {GameIDs: []int64{game1, game2}, Lines: [][]forecast.Line{{skaterLine(t, 1)}, {skaterLine(t, 4)}}},
	}}

	odds, err := Simulate(in, games)

	require.NoError(t, err)
	team := odds.Teams[0]
	assert.Equal(t, 12.0, team.Categories[0].Final.Mean, "only the day the limit is reached counts: 10 + 1 + 1")
	assert.Equal(t, 2.0, team.LostGames)
	assert.Equal(t, []float64{0.5, 0.5}, team.Rank, "tied with the other team's 12")
	c, util := team.Games[0], team.Games[1]
	assert.Equal(t, PositionGames{Position: "C", Limit: 6, Current: 5, Final: forecast.Distribution{Mean: 7, P10: 7, P50: 7, P90: 7}, Exhausted: 1}, c)
	assert.Equal(t, PositionGames{Position: "Util", Limit: 3, Current: 3, Final: forecast.Distribution{Mean: 3, P10: 3, P50: 3, P90: 3}, Exhausted: 1}, util)
}

func TestSimulateResetsGamesUsedInEachDraw(t *testing.T) {
	const perSlot = 3 // C: 2 slots, 6 games
	in := Input{Rules: goalsOnly(t, perSlot), Draws: 2, Teams: []Team{
		{TeamID: 1, Current: goals(10), Used: map[string]int64{"C": 5}, Starts: []Start{
			start(skaterA, "C", game1, 5), // draw 0 plays it (6 of 6 used), draw 1 does not (5 of 6)
			start(skaterB, "C", game2, 6), // lost in draw 0 only
		}},
		{TeamID: 2, Current: goals(12)},
	}}
	sitOut := line(t, map[projection.Stat]int32{projection.StatGamesPlayed: 0})
	games := forecast.GameDraws{Draws: 2, Players: map[int64]forecast.PlayerGameDraws{
		skaterA: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{{skaterLine(t, 1), sitOut}}},
		skaterB: {GameIDs: []int64{game2}, Lines: [][]forecast.Line{{skaterLine(t, 4), skaterLine(t, 4)}}},
	}}

	odds, err := Simulate(in, games)

	require.NoError(t, err)
	team := odds.Teams[0]
	// Draw 0: 10 + 1, skater B's game lost; draw 1 starts again from 5 used: 10 + 4.
	assert.Equal(t, 12.5, team.Categories[0].Final.Mean)
	assert.Equal(t, 0.5, team.LostGames, "one game lost in draw 0, none in draw 1")
	assert.Equal(t, 1.0, team.Games[0].Exhausted, "both draws reach 6 of 6")
}

func TestSimulateOfACompletedSeasonIsTheCurrentStandings(t *testing.T) {
	in := Input{Rules: goalsOnly(t, 0), Draws: 1, Teams: []Team{
		{TeamID: 1, Current: goals(10)}, {TeamID: 2, Current: goals(20)}, {TeamID: 3, Current: goals(10)},
	}}

	odds, err := Simulate(in, forecast.GameDraws{Draws: 1})

	require.NoError(t, err)
	assert.True(t, odds.Settled)
	assert.Equal(t, []float64{0, 0.5, 0.5}, odds.Teams[0].Rank)
	assert.Equal(t, []float64{1, 0, 0}, odds.Teams[1].Rank)
	assert.Equal(t, Place{Better: 1, Tied: 1}, odds.Teams[0].CurrentPlace)
	for _, team := range odds.Teams {
		assert.Equal(t, Leverage{}, team.Categories[0].Leverage, "nothing left to gain or lose")
		assert.Equal(t, team.CurrentPoints, team.Points.Mean)
	}
}

func TestSimulateLeverageIsOneStandingsGapEitherWay(t *testing.T) {
	// Final goals 10, 11, 20: the average gap is 5.
	in := Input{Rules: goalsOnly(t, 0), Draws: 1, Teams: []Team{
		{TeamID: 1, Current: goals(10), Starts: []Start{start(skaterA, "C", game1, 5)}},
		{TeamID: 2, Current: goals(11)},
		{TeamID: 3, Current: goals(20)},
	}}
	games := forecast.GameDraws{Draws: 1, Players: map[int64]forecast.PlayerGameDraws{
		skaterA: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{{skaterLine(t, 0)}}},
	}}

	odds, err := Simulate(in, games)

	require.NoError(t, err)
	assert.Equal(t, Leverage{Gain: 1}, odds.Teams[0].Categories[0].Leverage, "15 passes 11; 5 stays last")
	assert.Equal(t, Leverage{Loss: 1}, odds.Teams[1].Categories[0].Leverage, "16 stays second; 6 falls last")
	assert.Equal(t, Leverage{}, odds.Teams[2].Categories[0].Leverage)
}

func TestSimulateReportsStartsTheForecastCannotPlay(t *testing.T) {
	unmatched := Start{Date: day(1, 5), YahooPlayerID: 77, Slot: "C", GameID: game1}
	otherGame := start(skaterA, "C", game2, 6)
	in := Input{Rules: goalsOnly(t, 0), Draws: 1, Teams: []Team{
		{TeamID: 1, Current: goals(10), Starts: []Start{start(skaterA, "C", game1, 5), unmatched, otherGame}},
		{TeamID: 2},
	}}
	games := forecast.GameDraws{Draws: 1, Players: map[int64]forecast.PlayerGameDraws{
		skaterA: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{{skaterLine(t, 2)}}},
	}}

	odds, err := Simulate(in, games)

	require.NoError(t, err)
	assert.Equal(t, TeamCoverage{Starts: 3, UnforecastStarts: []Start{unmatched, otherGame}}, odds.Teams[0].Coverage)
	assert.Equal(t, 12.0, odds.Teams[0].Categories[0].Final.Mean)
}

func TestSimulateCountsUndefinedRatios(t *testing.T) {
	rules := testRules(t, 0)
	k, _ := category(t, rules, statGAA)
	in := Input{Rules: rules, Draws: 1, Teams: []Team{{TeamID: 1, Current: goalie(1, 1, 27, 30, 3, 3600)}, {TeamID: 2}}}

	odds, err := Simulate(in, forecast.GameDraws{Draws: 1})

	require.NoError(t, err)
	assert.Equal(t, 3.0, odds.Teams[0].Categories[k].Final.Mean)
	assert.Equal(t, 1, odds.Teams[1].Categories[k].Undefined)
	assert.False(t, odds.Teams[1].Categories[k].CurrentDefined)
	assert.Equal(t, 1.0, odds.Teams[1].Categories[k].CurrentPoints, "no goalie time ranks last")
}

func TestSimulateRefusesInvalidInput(t *testing.T) {
	rules := goalsOnly(t, 0)
	teams := []Team{{TeamID: 1}, {TeamID: 2}}
	tests := map[string]struct {
		in    Input
		games forecast.GameDraws
	}{
		"no draws":       {Input{Rules: rules, Teams: teams}, forecast.GameDraws{}},
		"no category":    {Input{Rules: Rules{Starting: rules.Starting}, Teams: teams, Draws: 1}, forecast.GameDraws{Draws: 1}},
		"one team":       {Input{Rules: rules, Teams: teams[:1], Draws: 1}, forecast.GameDraws{Draws: 1}},
		"a team twice":   {Input{Rules: rules, Teams: []Team{{TeamID: 1}, {TeamID: 1}}, Draws: 1}, forecast.GameDraws{Draws: 1}},
		"a bench start":  {Input{Rules: rules, Teams: []Team{{TeamID: 1, Starts: []Start{start(skaterA, "BN", game1, 5)}}, {TeamID: 2}}, Draws: 1}, forecast.GameDraws{Draws: 1}},
		"too many draws": {Input{Rules: rules, Teams: teams, Draws: 1}, forecast.GameDraws{Draws: 2}},
		"too few draws":  {Input{Rules: rules, Teams: teams, Draws: 2}, forecast.GameDraws{Draws: 1}},
		"short game draws": {Input{Rules: rules, Teams: teams, Draws: 2}, forecast.GameDraws{Draws: 2, Players: map[int64]forecast.PlayerGameDraws{
			skaterA: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{{{}}}},
		}}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Simulate(tt.in, tt.games)
			require.ErrorIs(t, err, ErrInvalidInput)
		})
	}
}

func TestSimulationPlaysChunksAsOneRun(t *testing.T) {
	in := Input{Rules: goalsOnly(t, 0), Draws: 3, Teams: []Team{
		{TeamID: 1, Current: goals(10), Starts: []Start{start(skaterA, "C", game1, 5)}},
		{TeamID: 2, Current: goals(11)},
	}}
	lines := []forecast.Line{skaterLine(t, 0), skaterLine(t, 2), skaterLine(t, 1)}
	chunk := func(from, to int) forecast.GameDraws {
		return forecast.GameDraws{Draws: to - from, Players: map[int64]forecast.PlayerGameDraws{
			skaterA: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{lines[from:to]}},
		}}
	}
	whole, err := Simulate(in, chunk(0, 3))
	require.NoError(t, err)

	sim, err := newSimulation(in)
	require.NoError(t, err)
	require.NoError(t, sim.addChunk(chunk(0, 2)))
	require.NoError(t, sim.addChunk(chunk(2, 3)))
	chunked, err := sim.finish()

	require.NoError(t, err)
	assert.Equal(t, whole, chunked)
	assert.Equal(t, []float64{0.5, 0.5}, whole.Teams[0].Rank, "10 loses to 11, 12 wins, 11 ties: 0 + 1 + 1/2 of first in 3 draws")
}
