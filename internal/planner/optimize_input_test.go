package planner

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
)

func TestOptimizeRejectsUnusableInput(t *testing.T) {
	tests := []struct {
		name   string
		change func(*OptimizeInput)
		target error
		want   string
	}{
		{"window before today", func(in *OptimizeInput) { in.Starts.From = day(12, 6) }, ErrInvalidWindow,
			"invalid planning window: 2026-12-06 is before the current fantasy day 2026-12-07"},
		{"window over two weeks", func(in *OptimizeInput) { in.Starts.To = day(12, 14) }, ErrInvalidWindow,
			"invalid planning window: 2026-12-07 and 2026-12-14 are in different fantasy weeks"},
		{"no clock", func(in *OptimizeInput) { in.Starts.Now = time.Time{} }, ErrInvalidWindow,
			"invalid planning window: no current time"},
		{"pending claims", func(in *OptimizeInput) {
			in.Starts.Claims = []PendingClaim{{Add: skater(9, "", "C"), ProcessDate: day(12, 8)}}
		}, ErrInvalidPlanInput, "invalid plan input: pending claims are not supported by the optimizer"},
		{"negative max adds", func(in *OptimizeInput) { in.MaxAdds = -1 }, ErrInvalidPlanInput,
			"invalid plan input: max adds -1 is outside 0..4"},
		{"max adds over the bound", func(in *OptimizeInput) { in.MaxAdds = MaxSearchAdds + 1 }, ErrInvalidPlanInput,
			"invalid plan input: max adds 5 is outside 0..4"},
		{"NaN carry games", func(in *OptimizeInput) { in.CarryGames = math.NaN() }, ErrInvalidPlanInput,
			"invalid plan input: carry games NaN is not a non-negative number"},
		{"infinite carry games", func(in *OptimizeInput) { in.CarryGames = math.Inf(1) }, ErrInvalidPlanInput,
			"invalid plan input: carry games +Inf is not a non-negative number"},
		{"negative carry games", func(in *OptimizeInput) { in.CarryGames = -1 }, ErrInvalidPlanInput,
			"invalid plan input: carry games -1 is not a non-negative number"},
		{"no season games", func(in *OptimizeInput) { in.SeasonGames = 0 }, ErrInvalidPlanInput,
			"invalid plan input: season games 0 is not a positive number"},
		{"negative season games", func(in *OptimizeInput) { in.SeasonGames = -82 }, ErrInvalidPlanInput,
			"invalid plan input: season games -82 is not a positive number"},
		{"NaN season games", func(in *OptimizeInput) { in.SeasonGames = math.NaN() }, ErrInvalidPlanInput,
			"invalid plan input: season games NaN is not a positive number"},
		{"infinite season games", func(in *OptimizeInput) { in.SeasonGames = math.Inf(1) }, ErrInvalidPlanInput,
			"invalid plan input: season games +Inf is not a positive number"},
		{"missing weight", func(in *OptimizeInput) { in.Weights = map[int]float64{statGoals: 1} }, ErrInvalidPlanInput,
			"invalid plan input: no weight for category A (stat 2)"},
		{"negative weight", func(in *OptimizeInput) { in.Weights = map[int]float64{statGoals: 1, statAssists: -1} }, ErrInvalidPlanInput,
			"invalid plan input: weight -1 of category A is not a finite non-negative number"},
		{"NaN weight", func(in *OptimizeInput) { in.Weights = map[int]float64{statGoals: 1, statAssists: math.NaN()} }, ErrInvalidPlanInput,
			"invalid plan input: weight NaN of category A is not a finite non-negative number"},
		{"infinite weight", func(in *OptimizeInput) { in.Weights = map[int]float64{statGoals: 1, statAssists: math.Inf(1)} }, ErrInvalidPlanInput,
			"invalid plan input: weight +Inf of category A is not a finite non-negative number"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := streamingWeek()
			tt.change(&in)

			_, err := Optimize(smallConstraints(t), in)

			require.ErrorIs(t, err, tt.target)
			assert.EqualError(t, err, tt.want)
		})
	}
}

func TestOptimizeRefusesBlockedLeagues(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Source = draft.SourceTemporaryStandIn
	_, err := Optimize(ConstraintsFor(snapshot), streamingWeek())
	require.ErrorIs(t, err, ErrUnsupportedLeague)
}

func TestOptimizeSkipsCandidatesBeyondTheSearchWithoutRefusing(t *testing.T) {
	in := streamingWeek()
	for id := 100; id < 100+maxUniversePlayers; id++ {
		in.Candidates = append(in.Candidates, freeAgent(id, day(12, 7), "C"))
		in.Projections[id] = skaterProjection(perGame(0.1), 0)
	}

	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	// Free agents 4 and 5 and the eight lowest IDs of the equal ones are
	// searched; the other 56 are skipped, not refused.
	assert.Len(t, got.SkippedCandidates, len(in.Candidates)-MaxSearchCandidates)
	assert.Equal(t, fmt.Sprintf("candidate P%c (Yahoo 108) skipped: not among the %d candidates of highest optimistic value", 'A'+108%26, MaxSearchCandidates),
		got.SkippedCandidates[0])
}

func TestOptimizeRefusesMoreThan64SearchedPlayers(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Rules.Categories = []draft.StatCategory{
		{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
		{StatID: statAssists, Abbr: "A", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
	}
	const rosterSize = maxUniversePlayers - MaxSearchCandidates + 1
	snapshot.Rules.RosterSlots = []draft.RosterSlot{{Position: "C", Count: 1, Starting: true}, {Position: "BN", Count: rosterSize}}
	c := ConstraintsFor(snapshot)
	require.NoError(t, c.Err())
	in := streamingWeek()
	in.Starts.Roster = nil
	for id := 100; id < 100+rosterSize; id++ {
		in.Starts.Roster = append(in.Starts.Roster, skater(id, "BN", "C"))
	}
	for id := 200; id < 200+MaxSearchCandidates; id++ {
		in.Candidates = append(in.Candidates, freeAgent(id, day(12, 7), "C"))
		in.Projections[id] = skaterProjection(perGame(0.1), 0)
	}

	_, err := Optimize(c, in)
	require.ErrorIs(t, err, ErrInvalidPlanInput)
	assert.EqualError(t, err, "invalid plan input: 55 roster players and 10 searched candidates, over 64")
}

func TestOptimizeTreatsNonFiniteMeansAsUnprojected(t *testing.T) {
	in := streamingWeek()
	nan, inf := skaterProjection(math.NaN(), 0), skaterProjection(math.Inf(1), 0)
	in.Projections[1], in.Projections[2] = nan, inf
	in.Candidates = nil

	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	assert.Equal(t, []int{1, 2}, got.Unprojected)
	for _, d := range got.Baseline.Days {
		assert.NotContains(t, d.Started, 1, "a NaN line does not start on %s", d.Date)
		assert.NotContains(t, d.Started, 2, "an infinite line does not start on %s", d.Date)
	}
	assert.False(t, math.IsNaN(got.Baseline.Value) || math.IsInf(got.Baseline.Value, 0))

	weights, _, err := PoolWeights(smallConstraints(t), map[int]projection.PlayerProjection{
		1: nan, 2: inf, 3: skaterProjection(perGame(1), perGame(1)), 4: skaterProjection(perGame(3), perGame(1)),
	}, testSeasonGames)
	require.NoError(t, err)
	assert.InDelta(t, 1.0, weights[statGoals], valueEpsilon, "goals 1 and 3 a game: the non-finite lines are left out")
}

func TestOptimizeExplainsEverySkippedCandidate(t *testing.T) {
	in := streamingWeek()
	unusable := skaterProjection(perGame(1), 0)
	delete(unusable.Values, projection.StatAssists)
	in.Projections[20], in.Projections[21] = unusable, skaterProjection(perGame(1), 0)
	in.Candidates = []Candidate{
		freeAgent(1, day(12, 7), "C"), freeAgent(4, day(12, 7), "LW"), freeAgent(4, day(12, 7), "LW"),
		{Player: skater(21, "", "C")}, freeAgent(21, day(12, 11), "C"), freeAgent(21, day(12, 7)),
		freeAgent(22, day(12, 7), "C"), freeAgent(20, day(12, 7), "C"),
	}
	// Eleven usable candidates, worth less as their ID grows: the last is
	// cut by the search bound. Free agent 4 is the first of them.
	for id := 30; id < 30+MaxSearchCandidates; id++ {
		in.Candidates = append(in.Candidates, freeAgent(id, day(12, 7), "C"))
		in.Projections[id] = skaterProjection(perGame(0.5-float64(id)/100), 0)
	}
	in.Starts.Games = append(in.Starts.Games, eveningGames(monToThu, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39)...)

	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	assert.Equal(t, []string{
		"candidate PB (Yahoo 1) skipped: already on the roster or listed twice",
		"candidate PE (Yahoo 4) skipped: already on the roster or listed twice",
		"candidate PV (Yahoo 21) skipped: no availability date",
		"candidate PV (Yahoo 21) skipped: not available before the window ends",
		"candidate PV (Yahoo 21) skipped: no Yahoo base position",
		"candidate PW (Yahoo 22) skipped: no projection",
		"candidate PU (Yahoo 20) skipped: unusable projection: no finite assists projection",
		fmt.Sprintf("candidate P%c (Yahoo 39) skipped: not among the %d candidates of highest optimistic value", 'A'+39%26, MaxSearchCandidates),
	}, got.SkippedCandidates)
}

func TestOptimizeBenchesUnprojectedRosterPlayers(t *testing.T) {
	in := streamingWeek()
	partial := skaterProjection(perGame(3), 0)
	delete(partial.Values, projection.StatAssists)
	in.Projections[1] = partial
	delete(in.Projections, 2)
	in.Candidates = nil

	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	assert.Equal(t, []int{1, 2}, got.Unprojected)
	for _, d := range got.Baseline.Days {
		assert.Empty(t, d.Started, "neither has a usable line, so neither starts on %s", d.Date)
	}
}

func TestOptimizeExplainsItsAssumptions(t *testing.T) {
	in := streamingWeek()
	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)
	assert.Equal(t, append(append([]string{
		"a player's expected line for one game of his club is his projected season total divided by the 84 club games the projection spreads it over, so projected missed games and a goalie's start share lower it",
	}, optimizeAssumptions...),
		"the roster at the window's end is credited 0 more club games of each player's per-game value",
		"the league states no add limit (max_adds, max_weekly_adds): only the search bound of 2 adds applies",
		"the league's minimum of 3 goalie games is not enforced: compare GoalieStarts",
	), got.Assumptions)

	in.Budget, in.CarryGames = AddBudget{Remaining: 3, Limited: true, Unstated: []string{RuleMaxWeeklyAdds}}, 2.5
	got, err = Optimize(smallConstraints(t), in)
	require.NoError(t, err)
	assert.Contains(t, got.Assumptions, "the add budget of 3 is an upper bound: the league does not state max_weekly_adds")
	assert.Contains(t, got.Assumptions, "the roster at the window's end is credited 2.5 more club games of each player's per-game value")
}

func TestOptimizeFlagsTheProjectionsBehindItsMoves(t *testing.T) {
	in := streamingWeek()
	short := in.Projections[4]
	short.InsufficientHistory, short.HistoryGames, short.MissingStats = true, 12, []projection.Stat{projection.StatHits}
	in.Projections[4] = short
	imported := in.Projections[5]
	imported.Source = projection.SourceImported
	in.Projections[5] = imported

	got, err := Optimize(smallConstraints(t), in)
	require.NoError(t, err)

	assert.Equal(t, []string{
		"Yahoo 4 projection rests on 12 games of history, short of the model's minimum",
		"Yahoo 4 projection lacks hits",
		"Yahoo 5 projection comes from the imported source",
	}, got.ProjectionNotes)
}
