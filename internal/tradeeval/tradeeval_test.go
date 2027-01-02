package tradeeval

import (
	"errors"
	"maps"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/trade"
)

// fxSkaters gives the two rosters' skaters their lines: A's starting C (1)
// scores, B's (21) sets up, the bench Cs (5, 25) add an assist, the others
// nothing; the goalies stop every shot.
func fxSkaters(f *fxForecast) *fxForecast {
	sk := projection.PlayerKindSkater
	f.set(1, sk, fxSkater(2, 0)).set(21, sk, fxSkater(0, 3))
	f.set(5, sk, fxSkater(0, 1)).set(25, sk, fxSkater(0, 1))
	for _, id := range []int{2, 3, 6, 22, 23, 26} {
		f.set(id, sk, fxSkater(0, 0))
	}
	f.set(4, projection.PlayerKindGoalie, fxStart(20, 20)).set(24, projection.PlayerKindGoalie, fxStart(20, 20))
	return f
}

func TestEvaluateComparesBothTeamsAsymmetrically(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{1}, []int{21})
	s := fxScenario(t, c, rules, in)
	ev := fxEvaluate(t, c, s, in.Games, fxSkaters(newFxForecast(2)))

	require.Equal(t, trade.StatusLegal, ev.Status)
	assert.Equal(t, 2, ev.Draws)
	a, b := ev.Teams[0], ev.Teams[1]
	require.Equal(t, fxTeamA, a.TeamID)

	goalsA, assistsA := fxCategory(t, a, statGoals), fxCategory(t, a, statAssists)
	assert.Equal(t, forecast.Distribution{Mean: 4, P10: 4, P50: 4, P90: 4}, goalsA.Before, "C 1 scores 2 a game over two days")
	assert.Equal(t, forecast.Distribution{Mean: -4, P10: -4, P50: -4, P90: -4}, goalsA.Delta)
	assert.Equal(t, 1.0, goalsA.Worse)
	assert.Equal(t, forecast.Distribution{Mean: 6, P10: 6, P50: 6, P90: 6}, assistsA.After,
		"21 starts at C with 3 assists a game over the bench C 5's 1")
	assert.Equal(t, 6.0, assistsA.Delta.Mean)
	assert.Equal(t, 1.0, assistsA.Better)

	goalsB, assistsB := fxCategory(t, b, statGoals), fxCategory(t, b, statAssists)
	assert.Equal(t, 4.0, goalsB.Delta.Mean, "1 starts for B over its bench C 25")
	assert.Equal(t, -6.0, assistsB.Delta.Mean)

	assert.InDelta(t, 2.0, a.Value.Delta.Mean, fxEpsilon, "A: −4 goals, +6 assists")
	assert.InDelta(t, -2.0, b.Value.Delta.Mean, fxEpsilon, "B: +4 goals, −6 assists")
	assert.Equal(t, 1.0, a.Value.Gain)
	assert.Equal(t, 0.0, b.Value.Gain)

	assert.Equal(t, PlayerUsage{YahooPlayerID: 1, NHLPlayerID: 1 + fxNHLOffset, Change: trade.ChangeSent, Forecast: true,
		StartsBefore: 2, GamesBefore: 2}, fxUsage(t, a, 1))
	assert.Equal(t, PlayerUsage{YahooPlayerID: 21, NHLPlayerID: 21 + fxNHLOffset, Change: trade.ChangeReceived, Forecast: true,
		StartsAfter: 2, GamesAfter: 2}, fxUsage(t, a, 21))
	assert.Equal(t, PlayerUsage{YahooPlayerID: 25, NHLPlayerID: 25 + fxNHLOffset, Change: trade.ChangeKept, Forecast: true},
		fxUsage(t, b, 25), "1 outvalues the bench C 25 too")
	assert.Equal(t, append(s.Assumptions, evaluationAssumptions...), ev.Assumptions)
}

func TestEvaluateKeepsTheDrawsUncertainty(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{1}, []int{21})
	draws := []forecast.Line{fxSkater(0, 0), fxSkater(1, 0), fxSkater(2, 0), fxSkater(5, 0)}
	f := fxSkaters(newFxForecast(len(draws))).setDays(1, projection.PlayerKindSkater, draws, draws)

	goals := fxCategory(t, fxEvaluate(t, c, fxScenario(t, c, rules, in), in.Games, f).Teams[0], statGoals)

	assert.InDelta(t, -4.0, goals.Delta.Mean, fxEpsilon, "C 1 scores 0, 2, 4 or 10 over the two days")
	assert.InDelta(t, 3.7416573867739413, goals.Delta.SD, fxEpsilon)
	assert.InDelta(t, -8.2, goals.Delta.P10, fxEpsilon)
	assert.Equal(t, 0.75, goals.Worse, "in the draw where 1 scores nothing, A loses no goal")
	assert.Equal(t, 0.0, goals.Better)
}

func TestEvaluateCountsOnlyDaysFromTheProcessingDay(t *testing.T) {
	c, rules := fxConstraints(t, map[string]string{trade.RuleTradeRatifyType: "vote", trade.RuleTradeRejectTime: "1"})
	in := fxTradeInput([]int{1}, []int{21})
	s := fxScenario(t, c, rules, in)
	require.Equal(t, fxDay(8), s.ProcessDay)

	ev := fxEvaluate(t, c, s, in.Games, fxSkaters(newFxForecast(1)))

	assert.Equal(t, fxDay(8), ev.ProcessDay)
	assert.Equal(t, -2.0, fxCategory(t, ev.Teams[0], statGoals).Delta.Mean, "only Dec 8 changes")
	usage := fxUsage(t, ev.Teams[0], 1)
	assert.Equal(t, 2, usage.StartsBefore)
	assert.Equal(t, 1, usage.StartsAfter, "1 still starts for A on Dec 7")
}

func TestEvaluateFillsAnOpenedSeatWithTheBestReplacement(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{1, 2}, []int{21})
	in.Sides[1].Drops = []int{26}
	for _, id := range []int{40, 41, 42, 43} {
		positions := map[int]string{40: "LW", 41: "LW", 42: "C", 43: "C"}
		in.Replacements = append(in.Replacements, planner.Candidate{Player: fxPlayer(id, "", positions[id]), AvailableFrom: fxDay(7)})
	}
	in.Games = append(in.Games, fxGames(40, 41, 42, 43)...)
	s := fxScenario(t, c, rules, in)
	require.Equal(t, 1, s.Teams[0].AddsAllowed)

	f := fxSkaters(newFxForecast(1))
	sk := projection.PlayerKindSkater
	f.set(40, sk, fxSkater(2, 0)).set(41, sk, fxSkater(5, 0)).set(43, sk, fxSkater(4, 0))
	ev := fxEvaluate(t, c, s, in.Games, f)

	a := ev.Teams[0]
	require.Len(t, a.Replacements, 1)
	assert.Equal(t, 41, a.Replacements[0].Player.YahooPlayerID, "41 fills the LW seat 2 left: +5 a day; 43 would only beat 21 at C by 1")
	assert.InDelta(t, 10.0, a.Replacements[0].ExpectedGain, fxEpsilon)
	assert.Equal(t, 3, a.ReplacementsConsidered, "42 has no forecast")
	assert.Equal(t, 6.0, fxCategory(t, a, statGoals).Delta.Mean, "−4 of C 1, +10 of the replacement")
	assert.Equal(t, ChangeAdded, fxUsage(t, a, 41).Change)
	assert.Equal(t, 2, fxUsage(t, a, 41).StartsAfter)
	assert.Contains(t, f.kept, int64(41+fxNHLOffset))
	assert.NotContains(t, f.kept, int64(40+fxNHLOffset), "only chosen replacements are drawn")

	assert.Empty(t, ev.Teams[1].Replacements, "B has no open seat")
	assert.Equal(t, trade.ChangeDropped, fxUsage(t, ev.Teams[1], 26).Change)
}

func TestEvaluateAddsNoReplacementWithoutAnAddLeft(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{1, 2}, []int{21})
	in.Sides[0].Budget = planner.AddBudget{Remaining: 0, Limited: true}
	in.Sides[1].Drops = []int{26}
	in.Replacements = []planner.Candidate{{Player: fxPlayer(41, "", "LW"), AvailableFrom: fxDay(7)}}
	in.Games = append(in.Games, fxGames(41)...)
	f := fxSkaters(newFxForecast(1)).set(41, projection.PlayerKindSkater, fxSkater(5, 0))

	ev := fxEvaluate(t, c, fxScenario(t, c, rules, in), in.Games, f)

	assert.Empty(t, ev.Teams[0].Replacements)
	assert.Zero(t, ev.Teams[0].ReplacementsConsidered)
}

func TestEvaluateRatioCategoriesAreRatiosOfSums(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{4}, []int{24})
	f := fxSkaters(newFxForecast(2))
	g := projection.PlayerKindGoalie
	// Goalie 4: 27 of 30, then 10 of 10, in both draws. Goalie 24: 19 of 20
	// on Dec 7 in draw 0 only, never otherwise.
	f.setDays(4, g, []forecast.Line{fxStart(30, 27), fxStart(30, 27)}, []forecast.Line{fxStart(10, 10), fxStart(10, 10)})
	f.setDays(24, g, []forecast.Line{fxStart(20, 19), {}}, []forecast.Line{{}, {}})

	ev := fxEvaluate(t, c, fxScenario(t, c, rules, in), in.Games, f)

	sv := fxCategory(t, ev.Teams[0], statSavePct)
	assert.True(t, sv.Ratio)
	assert.Equal(t, 1, sv.Undefined, "24 faces no shot in draw 1")
	assert.InDelta(t, 37.0/40, sv.Before.Mean, fxEpsilon, "37 saves on 40 shots, not the mean of 0.9 and 1")
	assert.InDelta(t, 0.95, sv.After.Mean, fxEpsilon)
	assert.InDelta(t, 0.95-37.0/40, sv.Delta.Mean, fxEpsilon)
	assert.Equal(t, 1.0, sv.Better)

	gaa := fxCategory(t, ev.Teams[0], statGAA)
	assert.InDelta(t, 1.5, gaa.Before.Mean, fxEpsilon, "3 goals over two starts")
	assert.InDelta(t, -0.5, gaa.Delta.Mean, fxEpsilon)
	assert.Equal(t, 1.0, gaa.Better, "a lower goals-against average is better")

	svB := fxCategory(t, ev.Teams[1], statSavePct)
	assert.Equal(t, 1, svB.Undefined, "B's goalie 24 faces no shot in draw 1 before the trade")
	assert.InDelta(t, 37.0/40-0.95, svB.Delta.Mean, fxEpsilon)
	assert.Equal(t, 1.0, fxCategory(t, ev.Teams[1], statGAA).Worse)
}

func TestEvaluateRatioValueWeighsSavesAboveThePoolRate(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{4}, []int{24})
	f := fxSkaters(newFxForecast(1))
	g := projection.PlayerKindGoalie
	f.set(4, g, fxStart(30, 27)).set(24, g, fxStart(30, 29))

	ev := fxEvaluate(t, c, fxScenario(t, c, rules, in), in.Games, f)

	// Pool: 112 saves on 120 shots; 8 goals in 4 starts (GAA 2). A's value
	// moves each day by 2 saves (SV), 2 saves above the pool rate (SV%) and
	// 2 goals below its average (GAA): 6 a day, 12 over the two days.
	assert.InDelta(t, 12.0, ev.Teams[0].Value.Delta.Mean, fxEpsilon)
	assert.InDelta(t, -12.0, ev.Teams[1].Value.Delta.Mean, fxEpsilon)
}

func TestEvaluateRefusesWhatCannotBeEvaluated(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	f := fxSkaters(newFxForecast(1))
	base := Input{Now: fxNow, NHLPlayerIDs: f.nhlIDs(), Forecast: f.result(), Weights: fxWeights, Draws: f.source}

	infeasible := fxScenario(t, c, rules, fxTradeInput([]int{99}, nil))
	_, err := Evaluate(c, infeasible, base)
	require.ErrorIs(t, err, ErrNotEvaluable)
	assert.ErrorContains(t, err, "infeasible")

	unknownRules := map[string]string{trade.RuleTradeRatifyType: "vote"}
	cu, ru := fxConstraints(t, unknownRules)
	_, err = Evaluate(cu, fxScenario(t, cu, ru, fxTradeInput([]int{1}, []int{21})), base)
	require.ErrorIs(t, err, ErrNotEvaluable)
	assert.ErrorContains(t, err, "processing day is unknown")

	s := fxScenario(t, c, rules, fxTradeInput([]int{1}, []int{21}))
	missing := base
	missing.Weights = map[int]float64{statGoals: 1, statAssists: 1, statGAA: 1, statSaves: 1}
	_, err = Evaluate(c, s, missing)
	require.ErrorIs(t, err, ErrInvalidInput)
	assert.ErrorContains(t, err, "SV% (stat 26)")

	noSource := base
	noSource.Draws = nil
	_, err = Evaluate(c, s, noSource)
	require.ErrorIs(t, err, ErrInvalidInput)

	refused := errors.New("simulation failed")
	f.refused = refused
	_, err = Evaluate(c, s, base)
	require.ErrorIs(t, err, refused)
}

func TestEvaluateCarriesTheScenarioCaveats(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{1}, []int{21})
	in.ScheduledThrough = fxDay(7)
	s := fxScenario(t, c, rules, in)
	require.Equal(t, trade.StatusUnknown, s.Status)

	ev := fxEvaluate(t, c, s, in.Games, fxSkaters(newFxForecast(1)))

	assert.Equal(t, trade.StatusUnknown, ev.Status)
	require.Len(t, ev.Caveats, 1)
	assert.Equal(t, trade.ProblemScheduleUnknown, ev.Caveats[0].Code)
}

func TestEvaluateValuesAnUnforecastPlayerAtNothing(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{1}, []int{21})
	f := fxSkaters(newFxForecast(1))
	delete(f.lines, 21)

	ev := fxEvaluate(t, c, fxScenario(t, c, rules, in), in.Games, f)

	usage := fxUsage(t, ev.Teams[0], 21)
	assert.False(t, usage.Forecast)
	assert.Zero(t, usage.StartsAfter, "worth nothing, the bench C 5 starts instead")
	assert.Equal(t, 2, fxUsage(t, ev.Teams[0], 5).StartsAfter)
	assert.Equal(t, -4.0, fxCategory(t, ev.Teams[0], statGoals).Delta.Mean)
}

func TestEvaluateMarksARatioNoDrawDefinesUndefined(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{4}, []int{24})
	f := fxSkaters(newFxForecast(2))
	f.setDays(24, projection.PlayerKindGoalie, []forecast.Line{{}, {}}, []forecast.Line{{}, {}})

	ev := fxEvaluate(t, c, fxScenario(t, c, rules, in), in.Games, f)

	sv := fxCategory(t, ev.Teams[0], statSavePct)
	assert.Equal(t, 2, sv.Undefined, "A's received goalie 24 faces no shot in any draw")
	assert.False(t, sv.Defined)
	assert.Equal(t, forecast.Distribution{}, sv.Before)
	assert.Equal(t, forecast.Distribution{}, sv.Delta)
	assert.Zero(t, sv.Better)
	assert.Zero(t, sv.Worse)
	assert.True(t, fxCategory(t, ev.Teams[0], statGoals).Defined, "a counting category is defined in every draw")
}

func TestEvaluateCountsAReplacementOnlyFromHisJoinDay(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{1, 2}, []int{21})
	in.Sides[1].Drops = []int{26}
	in.Replacements = []planner.Candidate{
		{Player: fxPlayer(40, "", "LW"), AvailableFrom: fxDay(7)},
		{Player: fxPlayer(41, "", "LW"), AvailableFrom: fxDay(8)},
	}
	in.Games = append(in.Games, fxGames(40, 41)...)
	s := fxScenario(t, c, rules, in)
	sk := projection.PlayerKindSkater

	both := fxSkaters(newFxForecast(1)).set(40, sk, fxSkater(3, 0)).set(41, sk, fxSkater(5, 0))
	a := fxEvaluate(t, c, s, in.Games, both).Teams[0]
	require.Len(t, a.Replacements, 1)
	assert.Equal(t, 40, a.Replacements[0].Player.YahooPlayerID, "40's 3 on both days beat 41's 5 on Dec 8 only")
	assert.InDelta(t, 6.0, a.Replacements[0].ExpectedGain, fxEpsilon)

	late := fxSkaters(newFxForecast(1)).set(41, sk, fxSkater(5, 0))
	a = fxEvaluate(t, c, s, in.Games, late).Teams[0]
	require.Len(t, a.Replacements, 1)
	assert.Equal(t, fxDay(8), a.Replacements[0].JoinDay)
	assert.InDelta(t, 5.0, a.Replacements[0].ExpectedGain, fxEpsilon)
	usage := fxUsage(t, a, 41)
	assert.Equal(t, 1, usage.StartsAfter, "41 starts on Dec 8 only")
	assert.Equal(t, 1.0, usage.GamesAfter)
	assert.Equal(t, 1.0, fxCategory(t, a, statGoals).Delta.Mean, "−4 of C 1, +5 of 41 on Dec 8")
}

func TestEvaluateRefusesLeagueRulesThePlannerCannotUse(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	f := fxSkaters(newFxForecast(1))
	in := Input{Now: fxNow, NHLPlayerIDs: f.nhlIDs(), Forecast: f.result(), Weights: fxWeights, Draws: f.source}
	s := fxScenario(t, c, rules, fxTradeInput([]int{1}, []int{21}))
	snapshot := fxSnapshot(nil)
	snapshot.Source = draft.SourceTemporaryStandIn
	blocked := planner.ConstraintsFor(snapshot)

	_, err := Evaluate(blocked, s, in)

	require.ErrorIs(t, err, planner.ErrUnsupportedLeague)
	assert.Nil(t, f.kept, "no draw is asked for")
}

func TestEvaluateRefusesAnUnusableCategoryWeight(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	f := fxSkaters(newFxForecast(1))
	s := fxScenario(t, c, rules, fxTradeInput([]int{1}, []int{21}))
	for name, w := range map[string]float64{"negative": -1, "NaN": math.NaN(), "infinite": math.Inf(1)} {
		t.Run(name, func(t *testing.T) {
			weights := maps.Clone(fxWeights)
			weights[statGoals] = w
			in := Input{Now: fxNow, NHLPlayerIDs: f.nhlIDs(), Forecast: f.result(), Weights: weights, Draws: f.source}

			_, err := Evaluate(c, s, in)

			require.ErrorIs(t, err, ErrInvalidInput)
			assert.ErrorContains(t, err, "category G (stat 1) has no finite non-negative weight")
		})
	}
}

func TestCategoriesOfRefusesACategoryWithNoForecastStatistic(t *testing.T) {
	const unknownStat = 999
	stats := []draft.ScoringStat{{StatID: unknownStat, Abbr: "X"}}

	_, err := categoriesOf(stats, map[int]float64{unknownStat: 1})

	require.ErrorIs(t, err, ErrInvalidInput)
	assert.ErrorContains(t, err, "category X (stat 999) has no forecast statistic")
}

func TestEvaluateRefusesADrawSourceWithNoDraws(t *testing.T) {
	c, rules := fxConstraints(t, nil)
	f := fxSkaters(newFxForecast(1))
	s := fxScenario(t, c, rules, fxTradeInput([]int{1}, []int{21}))
	empty := func([]int64) (forecast.GameDraws, error) { return forecast.GameDraws{Draws: 0}, nil }
	in := Input{Now: fxNow, NHLPlayerIDs: f.nhlIDs(), Forecast: f.result(), Weights: fxWeights, Draws: empty}

	_, err := Evaluate(c, s, in)

	require.ErrorIs(t, err, ErrInvalidInput)
	assert.ErrorContains(t, err, "the draw source returned 0 draws")
}

func TestEvaluationAssumptionsStateUnforecastPlayersStartOnlyOnceTheirGameBegan(t *testing.T) {
	assert.Contains(t, evaluationAssumptions, "a player with no NHL ID or no forecast is worth nothing and starts only when his game has already begun")
}
