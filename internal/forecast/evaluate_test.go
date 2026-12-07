package forecast

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

const (
	fxEvalDraws      = 100
	fxEvalActiveDays = 14
	// fxLongActiveDays reaches back to club A's fourth skater's only game.
	fxLongActiveDays = 20
)

func fxEvalConfig() Config { return fxConfig(fxEvalDraws) }

// fxHoldout is the fixture season at the cutoff with outcome rows in the
// window: 101 scores one goal and three assists in two games and 201 two
// goals; 301 scores a goal; the inactive 104 scores five. Goalie 191 starts
// and wins (28 saves on 30 shots), 291 starts, wins and shuts out (25 on
// 25), 192 is a dressed backup with no ice time.
func fxHoldout() HoldoutCase {
	f := fxSeasonOf(false)
	row := func(id, team int64, g Game, goals, assists int) SkaterGame {
		return SkaterGame{PlayerID: id, GameID: g.ID, TeamID: team, Date: g.Date, Goals: goals, Assists: assists}
	}
	return HoldoutCase{
		Input: f.input(),
		Skaters: []SkaterGame{
			row(fxA1, fxClubA, fxSchedule[0], 1, 1),
			row(fxA1, fxClubA, fxSchedule[1], 0, 2),
			row(fxB1, fxClubB, fxSchedule[0], 2, 0),
			row(fxC1, fxClubC, fxSchedule[1], 1, 0),
			row(fxA4, fxClubA, fxSchedule[3], 5, 0),
		},
		Goalies: []GoalieGame{
			{PlayerID: fxGoalieA, GameID: 11, TeamID: fxClubA, Date: fxSchedule[0].Date, Started: true, Won: true,
				TOISeconds: RegulationSeconds, ShotsAgainst: 30, Saves: 28, GoalsAgainst: 2},
			{PlayerID: fxGoalieB, GameID: 11, TeamID: fxClubB, Date: fxSchedule[0].Date, Started: true, Won: true,
				TOISeconds: RegulationSeconds, ShotsAgainst: 25, Saves: 25},
			{PlayerID: fxBackupA, GameID: 11, TeamID: fxClubA, Date: fxSchedule[0].Date},
		},
	}
}

func fxMetric(t *testing.T, r Report, model, scope string, stat projection.Stat) Metric {
	t.Helper()
	for _, m := range r.Metrics {
		if m.Model == model && m.Scope == scope && m.Stat == string(stat) {
			return m
		}
	}
	require.Failf(t, "metric not reported", "%s %s %s", model, scope, stat)
	return Metric{}
}

func TestEvaluateRefusesNonPositiveActiveDays(t *testing.T) {
	for _, days := range []int{0, -3} {
		_, err := Evaluate(fxEvalConfig(), days, []HoldoutCase{fxHoldout()})
		require.ErrorContains(t, err, "active days must be positive")
	}
}

func TestEvaluateRefusesOutcomeOutsideTheWindow(t *testing.T) {
	t.Run("skater before the window", func(t *testing.T) {
		c := fxHoldout()
		c.Skaters = append(c.Skaters, SkaterGame{PlayerID: fxA1, Date: fxDate(10, 31)})
		_, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{c})
		require.ErrorIs(t, err, ErrWindow)
		require.ErrorContains(t, err, "holdout at 2024-11-01")
		require.ErrorContains(t, err, "skater 101")
	})
	t.Run("goalie after the window", func(t *testing.T) {
		c := fxHoldout()
		c.Goalies = append(c.Goalies, GoalieGame{PlayerID: fxGoalieA, Date: fxDate(11, 8)})
		_, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{c})
		require.ErrorIs(t, err, ErrWindow)
		require.ErrorContains(t, err, "goalie 191")
	})
}

func TestEvaluatePassesTheSimulationErrors(t *testing.T) {
	c := fxHoldout()
	c.Input.Skaters = append(append([]SkaterGame{}, c.Input.Skaters...), SkaterGame{PlayerID: fxA1, Date: fxCutoff})
	_, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{c})
	require.ErrorIs(t, err, ErrLeakage)

	_, err = Evaluate(fxConfig(0), fxEvalActiveDays, []HoldoutCase{fxHoldout()})
	require.ErrorContains(t, err, "draws must be")
}

func TestEvaluateWithoutCasesReportsNothing(t *testing.T) {
	r, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, nil)
	require.NoError(t, err)
	require.Equal(t, Report{Config: fxEvalConfig(), ActiveDays: fxEvalActiveDays}, r)
}

func TestEvaluateScoresOnlyActivePlayersOfPlayingClubs(t *testing.T) {
	r, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{fxHoldout()})
	require.NoError(t, err)
	require.Len(t, r.Cases, 1)
	require.Equal(t, fxCutoff, r.Cases[0].Cutoff)
	require.Equal(t, fxThrough, r.Cases[0].Through)
	require.Equal(t, 6, r.Cases[0].Coverage.PlayedGames)
	// 12 forecast players less 104, whose only game is 17 days before the
	// cutoff; the three clubs all play in the window.
	require.Equal(t, 11, r.Cases[0].Evaluated)
	require.Equal(t, 3, r.Cases[0].Clubs)

	for _, model := range evaluationModels {
		require.Equal(t, 8, fxMetric(t, r, model, ScopePlayer, projection.StatGoals).N, model)
		require.Equal(t, 3, fxMetric(t, r, model, ScopePlayer, projection.StatGamesStarted).N, model)
		require.Equal(t, 3, fxMetric(t, r, model, ScopeClub, projection.StatGoals).N, model)
		require.Equal(t, 2, fxMetric(t, r, model, ScopePlayer, projection.StatSavePercentage).N,
			"save percentage only for the two goalies who faced a shot (%s)", model)
	}
}

func TestEvaluateActiveDaysWindowIncludesLongAbsentPlayers(t *testing.T) {
	r, err := Evaluate(fxEvalConfig(), fxLongActiveDays, []HoldoutCase{fxHoldout()})
	require.NoError(t, err)
	require.Equal(t, 12, r.Cases[0].Evaluated)
	require.Equal(t, 9, fxMetric(t, r, ModelJoint, ScopePlayer, projection.StatGoals).N)
	// 104's five goals now count in club A's total: (6 + 2 + 1) / 3.
	require.InDelta(t, 3.0, fxMetric(t, r, ModelJoint, ScopeClub, projection.StatGoals).MeanOutcome, 1e-12)
	require.Equal(t, 1.0, fxMetric(t, r, ModelJoint, ScopePlayer, projection.StatGoals).MeanOutcome)
}

func TestEvaluateSkipsClubsWithoutAWindowGame(t *testing.T) {
	c := fxHoldout()
	c.Input.Schedule = []Game{fxSchedule[0]} // only A and B play
	c.Skaters = c.Skaters[:3]                // C's outcome row goes with its game
	r, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{c})
	require.NoError(t, err)
	require.Equal(t, 2, r.Cases[0].Clubs)
	require.Equal(t, 9, r.Cases[0].Evaluated, "C's two skaters are not scored: their club has no game")
	require.Equal(t, 6, fxMetric(t, r, ModelJoint, ScopePlayer, projection.StatGoals).N)
	require.Equal(t, 2, fxMetric(t, r, BaselinePace, ScopeClub, projection.StatGoals).N)
}

func TestEvaluateMeanOutcomeIsTheMeanOfTheWindowTotals(t *testing.T) {
	r, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{fxHoldout()})
	require.NoError(t, err)
	tests := []struct {
		scope string
		stat  projection.Stat
		want  float64
	}{
		{ScopePlayer, projection.StatGoals, 4.0 / 8},         // 1 + 2 + 1 over eight skaters, 104 unscored
		{ScopePlayer, projection.StatAssists, 3.0 / 8},       // 101's three
		{ScopePlayer, projection.StatPoints, 7.0 / 8},        // 4 + 2 + 1
		{ScopePlayer, projection.StatGamesPlayed, 4.0 / 8},   // 101 twice, 201 and 301 once
		{ScopePlayer, projection.StatGamesStarted, 2.0 / 3},  // 191 and 291
		{ScopePlayer, projection.StatWins, 2.0 / 3},          // both starters won
		{ScopePlayer, projection.StatShutouts, 1.0 / 3},      // 291
		{ScopePlayer, projection.StatShotsAgainst, 55.0 / 3}, // 30 + 25
		{ScopePlayer, projection.StatSaves, 53.0 / 3},        // 28 + 25
		{ScopePlayer, projection.StatGoalsAgainst, 2.0 / 3},  // 191's two
		{ScopePlayer, projection.StatSavePercentage, (28.0/30 + 1) / 2},
		{ScopeClub, projection.StatGoals, 4.0 / 3},  // A 1, B 2, C 1
		{ScopeClub, projection.StatPoints, 7.0 / 3}, // A 4, B 2, C 1
	}
	for _, tc := range tests {
		for _, model := range evaluationModels {
			m := fxMetric(t, r, model, tc.scope, tc.stat)
			require.InDelta(t, tc.want, m.MeanOutcome, 1e-12, "%s %s %s", model, tc.scope, tc.stat)
		}
	}
}

func TestEvaluateReportsMetricsInModelOrder(t *testing.T) {
	r, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{fxHoldout()})
	require.NoError(t, err)
	// 11 skater, 6 goalie and 1 save percentage player statistics, 3 club ones.
	const perModel = 21
	require.Len(t, r.Metrics, perModel*len(evaluationModels))
	for k, model := range evaluationModels {
		for _, m := range r.Metrics[k*perModel : (k+1)*perModel] {
			require.Equal(t, model, m.Model)
		}
	}
	require.Equal(t, []string{ModelJoint, ModelNoClubFactor, BaselinePace, BaselinePreseason}, evaluationModels)
	first := r.Metrics[0]
	require.Equal(t, ScopePlayer, first.Scope)
	require.Equal(t, string(projection.StatGamesPlayed), first.Stat)
	last := r.Metrics[perModel-1]
	require.Equal(t, ScopeClub, last.Scope)
	require.Equal(t, string(projection.StatShotsOnGoal), last.Stat)
	for _, m := range r.Metrics {
		total := 0
		for _, bin := range m.PIT {
			total += bin
		}
		require.Equal(t, m.N, total, "every score lands in one PIT bin: %s %s %s", m.Model, m.Scope, m.Stat)
	}
}

func TestEvaluateIsDeterministic(t *testing.T) {
	a, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{fxHoldout()})
	require.NoError(t, err)
	b, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{fxHoldout()})
	require.NoError(t, err)
	require.Equal(t, a, b)
}

func TestEvaluateSumsSeveralCases(t *testing.T) {
	c := fxHoldout()
	r, err := Evaluate(fxEvalConfig(), fxEvalActiveDays, []HoldoutCase{c, c})
	require.NoError(t, err)
	require.Len(t, r.Cases, 2)
	require.Equal(t, 16, fxMetric(t, r, ModelJoint, ScopePlayer, projection.StatGoals).N)
	require.Equal(t, 6, fxMetric(t, r, ModelJoint, ScopeClub, projection.StatGoals).N)
}
