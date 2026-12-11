package matchupodds

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

const probabilityDelta = 1e-12

func TestCompareAggregatesRatiosAsRatiosOfSums(t *testing.T) {
	rules := testRules(t)
	savePct := categoryByID(t, rules, statSavePct)
	// Home: a 10-for-10 start and a 90-for-100 start: 100/110 = .909, while
	// the mean of the two save percentages would be .950. Away: 92/100.
	home := goalieTotals(2, 10, 10, 0, 7200)
	home.Add(goalieTotals(0, 90, 100, 10, 0))
	away := goalieTotals(2, 92, 100, 8, 7200)

	assert.Equal(t, Loss, Compare(rules, savePct, [2]Totals{home, away}))
	value, ok := savePct.Value(home)
	require.True(t, ok)
	assert.InDelta(t, 100.0/110.0, value, probabilityDelta)

	gaa := categoryByID(t, rules, statGAA)
	// 10 goals over 7200 s = 5.00, against 8 over 7200 s = 4.00.
	assert.Equal(t, Loss, Compare(rules, gaa, [2]Totals{home, away}))
}

func TestCompareTiesAtTheDisplayedPrecision(t *testing.T) {
	rules := testRules(t)
	tests := []struct {
		name       string
		stat       int
		home, away Totals
		want       Result
	}{
		// .9154 and .9148 both show .915.
		{"save percentage rounds to three decimals", statSavePct,
			goalieTotals(3, 9154, 10000, 846, 10800), goalieTotals(3, 9148, 10000, 852, 10800), Tie},
		{"save percentage a displayed point apart", statSavePct,
			goalieTotals(3, 9155, 10000, 845, 10800), goalieTotals(3, 9144, 10000, 856, 10800), Win},
		// 6 goals over 10790 s = 2.0019 and 6 over 10811 s = 1.998 both show 2.00.
		{"goals-against average rounds to two decimals", statGAA,
			goalieTotals(3, 80, 86, 6, 10790), goalieTotals(3, 80, 86, 6, 10811), Tie},
		{"lower goals-against average wins", statGAA,
			goalieTotals(3, 80, 85, 5, 10800), goalieTotals(3, 80, 86, 6, 10800), Win},
		{"equal counts tie", statGA, goalieTotals(3, 1, 7, 6, 1), goalieTotals(3, 1, 7, 6, 1), Tie},
		{"fewer goals against wins", statGA, goalieTotals(3, 1, 6, 5, 1), goalieTotals(3, 1, 7, 6, 1), Win},
		{"a ratio without a denominator loses", statSavePct, goalieTotals(3, 0, 0, 0, 0), goalieTotals(3, 1, 1, 0, 60), Loss},
		{"two ratios without a denominator tie", statGAA, goalieTotals(3, 0, 0, 0, 0), goalieTotals(3, 0, 0, 0, 0), Tie},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Compare(rules, categoryByID(t, rules, tt.stat), [2]Totals{tt.home, tt.away}))
		})
	}
}

func TestCompareAppliesTheGoalieMinimum(t *testing.T) {
	rules := testRules(t)
	gaa := categoryByID(t, rules, statGAA)
	goals := categoryByID(t, rules, statGoals)
	good := func(appearances int64) Totals { return goalieTotals(appearances, 95, 100, 2, 7200) }
	bad := func(appearances int64) Totals { return goalieTotals(appearances, 80, 100, 20, 7200) }

	assert.Equal(t, Win, Compare(rules, gaa, [2]Totals{good(testMinimum), bad(testMinimum)}), "both at the minimum: values decide")
	assert.Equal(t, Loss, Compare(rules, gaa, [2]Totals{good(testMinimum - 1), bad(testMinimum)}), "below the minimum cannot win")
	assert.Equal(t, Win, Compare(rules, gaa, [2]Totals{bad(testMinimum), good(testMinimum - 1)}), "the opponent below the minimum")
	assert.Equal(t, Tie, Compare(rules, gaa, [2]Totals{good(0), bad(testMinimum - 1)}), "neither team reaches it")

	var home, away Totals
	home[Goals], away[Goals] = 3, 2
	assert.Equal(t, Win, Compare(rules, goals, [2]Totals{home, away}), "skater categories ignore the goalie minimum")

	unstated := rules
	unstated.MinGoalieGames = planner.Limit{}
	assert.Equal(t, Win, Compare(unstated, gaa, [2]Totals{good(0), bad(0)}), "no stated minimum: values decide")
}

func TestOverallCountsCategoriesWonAndLost(t *testing.T) {
	assert.Equal(t, Win, Overall([]Result{Win, Win, Loss, Tie}))
	assert.Equal(t, Loss, Overall([]Result{Win, Loss, Loss, Tie}))
	assert.Equal(t, Tie, Overall([]Result{Win, Loss, Tie, Tie}))
	assert.Equal(t, Tie, Overall(nil))
}

func TestSimulateWithNoRemainingGamesDecidesOnCurrentTotals(t *testing.T) {
	rules := testRules(t)
	home := goalieTotals(testMinimum, 95, 100, 5, 7200)
	home[Goals], home[PenaltyMinutes], home[Wins] = 10, 4, 1
	away := goalieTotals(testMinimum+1, 90, 100, 10, 10800)
	away[Goals], away[PenaltyMinutes], away[Wins] = 8, 4, 2
	in := Input{Rules: rules, Draws: 20, Teams: [2]Team{{TeamID: teamHome, Current: home}, {TeamID: teamAway, Current: away}}}

	odds, err := Simulate(in)

	require.NoError(t, err)
	assert.Equal(t, 1.0, oddsOf(t, odds, statGoals).Win)
	assert.Equal(t, 1.0, oddsOf(t, odds, statPIM).Tie)
	assert.Equal(t, 1.0, oddsOf(t, odds, statWins).Loss)
	assert.Equal(t, 1.0, oddsOf(t, odds, statGA).Win, "5 against 10")
	assert.Equal(t, 1.0, oddsOf(t, odds, statGAA).Win, "2.50 against 3.33")
	assert.Equal(t, 1.0, oddsOf(t, odds, statSavePct).Win, ".950 against .900")
	assert.Equal(t, 1.0, odds.Win, "4 won, 1 lost, 1 tied")
	assert.Equal(t, 1.0, odds.CategoriesWon[4])
	assert.Equal(t, 1.0, odds.CategoriesLost[1])
	assert.InDelta(t, 4.0, odds.ExpectedWon, probabilityDelta)
	for _, c := range odds.Categories {
		assert.False(t, c.Swingable, "%s is decided", c.Category.Abbr)
		assert.Zero(t, c.Sides[0].Undefined)
	}
	gaa := oddsOf(t, odds, statGAA)
	assert.True(t, gaa.Sides[0].CurrentDefined)
	assert.InDelta(t, 2.5, gaa.Sides[0].Current, probabilityDelta)
	assert.Equal(t, Distribution{Mean: 2.5, P10: 2.5, P50: 2.5, P90: 2.5}, gaa.Sides[0].Final)
	assert.Equal(t, GoalieGames{Current: testMinimum, Final: Distribution{Mean: 2, P10: 2, P50: 2, P90: 2}}, odds.Goalies[0])
}

func TestSimulateAddsEachStartersGameLinePerDraw(t *testing.T) {
	rules := testRules(t)
	const skater, goalie, game int64 = 11, 12, 900
	score := func(goals int32) forecast.Line {
		return line(t, map[projection.Stat]int32{projection.StatGoals: goals})
	}
	start := func(saves, shots int32) forecast.Line {
		return line(t, map[projection.Stat]int32{
			projection.StatGamesPlayed: 1, projection.StatSaves: saves, projection.StatShotsAgainst: shots,
			projection.StatGoalsAgainst: shots - saves, projection.StatTOISeconds: forecast.RegulationSeconds,
		})
	}
	var home, away Totals
	home[Goals], away[Goals] = 1, 3
	home.Add(goalieTotals(1, 28, 30, 2, 3600))
	away.Add(goalieTotals(2, 55, 60, 5, 7200))
	in := Input{
		Rules: rules, Draws: 5,
		Teams: [2]Team{
			{TeamID: teamHome, Current: home, Starts: []Start{skaterStart(skater, game), goalieStart(goalie, game), skaterStart(99, game)}},
			{TeamID: teamAway, Current: away},
		},
		Games: map[int64]forecast.PlayerGameDraws{
			// Draws 0-4: 0, 1, 2, 3, 4 goals; the home team needs 3 to pass 3 (a tie at 2).
			skater: drawsOf(game, score(0), score(1), score(2), score(3), score(4)),
			// One start: 30/30 in two draws, 20/30 in three.
			goalie: drawsOf(game, start(30, 30), start(30, 30), start(20, 30), start(20, 30), start(20, 30)),
		},
	}

	odds, err := Simulate(in)

	require.NoError(t, err)
	goals := oddsOf(t, odds, statGoals)
	assert.InDelta(t, 0.4, goals.Win, probabilityDelta)
	assert.InDelta(t, 0.2, goals.Tie, probabilityDelta)
	assert.InDelta(t, 0.4, goals.Loss, probabilityDelta)
	assert.True(t, goals.Swingable)
	assert.Equal(t, Distribution{Mean: 3, P10: 1, P50: 3, P90: 5}, goals.Sides[0].Final)
	// Home save % 58/60 = .967 or 48/60 = .800 against .917.
	savePct := oddsOf(t, odds, statSavePct)
	assert.InDelta(t, 0.4, savePct.Win, probabilityDelta)
	assert.InDelta(t, 0.6, savePct.Loss, probabilityDelta)
	assert.Equal(t, GoalieGames{Current: 1, Final: Distribution{Mean: 2, P10: 2, P50: 2, P90: 2}}, odds.Goalies[0],
		"one appearance so far and one start reach the minimum in every draw")
	assert.Equal(t, TeamCoverage{Starts: 3, UnforecastStarts: []Start{skaterStart(99, game)}}, odds.Coverage[0])
	assert.Equal(t, TeamCoverage{}, odds.Coverage[1])
	assert.InDelta(t, 1.0, odds.Win+odds.Tie+odds.Loss, probabilityDelta)
	won := 0.0
	for _, p := range odds.CategoriesWon {
		won += p
	}
	assert.InDelta(t, 1.0, won, probabilityDelta)
}

func TestSimulateCountsStartsOfAnotherGameAsUnforecast(t *testing.T) {
	rules := testRules(t)
	const skater int64 = 11
	in := Input{
		Rules: rules, Draws: 1,
		Teams: [2]Team{{TeamID: teamHome, Starts: []Start{skaterStart(skater, 901)}}, {TeamID: teamAway}},
		Games: map[int64]forecast.PlayerGameDraws{skater: drawsOf(900, line(t, map[projection.Stat]int32{projection.StatGoals: 2}))},
	}

	odds, err := Simulate(in)

	require.NoError(t, err)
	assert.Equal(t, []Start{skaterStart(skater, 901)}, odds.Coverage[0].UnforecastStarts, "his forecast club does not play game 901")
	assert.Equal(t, 1.0, oddsOf(t, odds, statGoals).Tie)
}

func TestSimulateFlagsSwingableCategoriesAtTheThresholds(t *testing.T) {
	rules := testRules(t)
	const skater, game int64 = 11, 900
	score := func(goals int32) forecast.Line {
		return line(t, map[projection.Stat]int32{projection.StatGoals: goals})
	}
	run := func(lines ...forecast.Line) CategoryOdds {
		var away Totals
		away[Goals] = 1
		odds, err := Simulate(Input{
			Rules: rules, Draws: len(lines),
			Teams: [2]Team{{TeamID: teamHome, Starts: []Start{skaterStart(skater, game)}}, {TeamID: teamAway, Current: away}},
			Games: map[int64]forecast.PlayerGameDraws{skater: drawsOf(game, lines...)},
		})
		require.NoError(t, err)
		return oddsOf(t, odds, statGoals)
	}

	assert.True(t, run(score(2), score(0), score(0), score(0), score(0)).Swingable, "a 0.8 loss is at the threshold")
	assert.True(t, run(score(2), score(2), score(2), score(2), score(0)).Swingable, "a 0.8 win is at the threshold")
	assert.True(t, run(score(1), score(2), score(0), score(1), score(1)).Swingable, "0.6 tie, 0.2 win, 0.2 loss")
	assert.False(t, run(score(2), score(0), score(0), score(0), score(0), score(0), score(0), score(0), score(0), score(0)).Swingable,
		"a 0.9 loss is past the threshold")
	assert.False(t, run(score(0), score(0), score(0), score(0), score(0)).Swingable, "a certain loss")
	assert.False(t, run(score(2), score(2), score(2), score(2), score(2)).Swingable, "a certain win")
	assert.False(t, run(score(1), score(1), score(1), score(1), score(1)).Swingable, "a certain tie")
}

func TestSimulateMarksGoalieCategoriesWithoutAStatedMinimum(t *testing.T) {
	rules := testRules(t)
	rules.MinGoalieGames = planner.Limit{}

	odds, err := Simulate(Input{Rules: rules, Draws: 1, Teams: [2]Team{{TeamID: teamHome}, {TeamID: teamAway}}})

	require.NoError(t, err)
	for _, c := range odds.Categories {
		assert.Equal(t, c.Category.Goalie(), c.MinimumUnknown, c.Category.Abbr)
	}
	assert.Zero(t, odds.Goalies[0].BelowMinimum, "no minimum to fall below")
}

func TestSimulateRefusesUnusableInput(t *testing.T) {
	rules := testRules(t)
	teams := [2]Team{{TeamID: teamHome}, {TeamID: teamAway}}
	tests := []struct {
		name string
		in   Input
	}{
		{"no draw", Input{Rules: rules, Teams: teams}},
		{"no category", Input{Rules: Rules{}, Draws: 1, Teams: teams}},
		{"one team twice", Input{Rules: rules, Draws: 1, Teams: [2]Team{{TeamID: teamHome}, {TeamID: teamHome}}}},
		{"draw counts differ", Input{Rules: rules, Draws: 2, Teams: teams,
			Games: map[int64]forecast.PlayerGameDraws{11: drawsOf(900, forecast.Line{})}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Simulate(tt.in)
			require.ErrorIs(t, err, ErrInvalidInput)
		})
	}
}
