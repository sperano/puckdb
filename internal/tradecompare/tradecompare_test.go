package tradecompare

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/trade"
	"github.com/sperano/puckdb/internal/tradeeval"
)

func TestCompareEvaluatesTheTradeAndItsSensitivity(t *testing.T) {
	report := compare(t, newSource(t), twoForOne())

	require.NotNil(t, report.Evaluation, report.NotEvaluable)
	assert.Equal(t, trade.StatusLegal, report.Scenario.Status, "%v %v", report.Scenario.Infeasible, report.Scenario.Unknown)
	assert.Equal(t, DefaultHorizonDays, report.Evaluation.Horizon.Days)
	assert.Equal(t, fxToday, report.Evaluation.ProcessDay)
	assert.Equal(t, fxDraws, report.Evaluation.Draws)
	assert.NotEmpty(t, report.Evaluation.Teams[0].Replacements, "A's opened seat is filled")
	assert.Empty(t, report.Evaluation.Teams[1].Replacements, "B has no open seat")
	assert.Equal(t, fxToday, report.Cutoff)
	assert.Equal(t, fxToday.AddDate(0, 0, -1), report.LatestGame)
	assert.Equal(t, len(allSpecs()), report.Projection.Players)
	assert.Empty(t, report.Warnings)

	type shape struct {
		days         int
		replacements bool
		status       trade.Status
		err          string
	}
	var got []shape
	for _, v := range report.Sensitivity {
		got = append(got, shape{v.HorizonDays, v.Replacements, v.Status, v.Err})
	}
	assert.Equal(t, []shape{
		{DefaultHorizonDays, false, trade.StatusLegal, ""},
		{7, true, trade.StatusLegal, ""},
		{28, true, trade.StatusLegal, ""},
	}, got, "without replacements first, then the other horizons")
	without := report.Sensitivity[0]
	assert.Zero(t, without.Teams[0].Replacements)
	assert.Equal(t, report.Evaluation.Teams[1].Value, without.Teams[1].Value,
		"B, with no replacement either way, reads the same paired draws")
	assert.NotEqual(t, report.Evaluation.Teams[0].Value, without.Teams[0].Value, "A's replacement changes its outcome")
	assert.Positive(t, report.Sensitivity[2].Teams[0].Replacements, "the longer horizon fills A's seat too")
}

func TestCompareIsDeterministic(t *testing.T) {
	first := compare(t, newSource(t), twoForOne())
	second := compare(t, newSource(t), twoForOne())

	assert.Equal(t, first, second)
}

func TestCompareOmitsTheReplacementVariantWithoutAReplacement(t *testing.T) {
	req := twoForOne()
	req.Teams = [2]TeamRequest{{TeamID: fxTeamA, Sends: []int{102}}, {TeamID: fxTeamB, Sends: []int{202}}}
	req.HorizonDays = 7

	report := compare(t, newSource(t), req)

	require.NotNil(t, report.Evaluation)
	var days []int
	for _, v := range report.Sensitivity {
		assert.True(t, v.Replacements)
		days = append(days, v.HorizonDays)
	}
	assert.Equal(t, []int{14, 28}, days, "the requested horizon is not repeated")
}

func TestCompareReportsAnInfeasibleTradeWithoutForecasting(t *testing.T) {
	source := newSource(t)
	req := twoForOne()
	req.Teams[0].Sends = []int{999}

	report := compare(t, source, req)

	assert.Nil(t, report.Evaluation)
	assert.Equal(t, "the trade is infeasible: see the scenario's problems", report.NotEvaluable)
	assert.Equal(t, trade.StatusInfeasible, report.Scenario.Status)
	require.NotEmpty(t, report.Scenario.Infeasible)
	assert.Equal(t, trade.ProblemNotOnRoster, report.Scenario.Infeasible[0].Code)
	assert.Empty(t, report.Sensitivity)
	assert.Zero(t, source.priorCalls, "no forecast for a trade that cannot happen")
}

func TestCompareReturnsBlockingRulesWithoutLoadingTheTrade(t *testing.T) {
	source := newSource(t)
	source.snapshot = fxSnapshot([]draft.StatCategory{
		{StatID: 9999, Abbr: "XX", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
	})

	report := compare(t, source, twoForOne())

	require.NotEmpty(t, report.Blocking)
	assert.Equal(t, "465.l.1001", report.LeagueKey)
	assert.Nil(t, report.Evaluation)
	assert.Zero(t, source.loadedTrades)
}

func TestCompareFailsWithoutAProjection(t *testing.T) {
	tests := []struct {
		name  string
		prior projection.Snapshot
		err   error
	}{
		{"the source has none", projection.Snapshot{}, ErrNoProjection},
		{"the projection is empty", projection.Snapshot{TargetSeason: fxNHLSeason}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := newSource(t)
			source.prior, source.priorErr = tt.prior, tt.err

			_, err := Service{Source: source, Draws: fxDraws}.Compare(context.Background(), twoForOne())

			require.ErrorIs(t, err, ErrNoProjection)
		})
	}
}

func TestCompareRefusesAHorizonOutOfBounds(t *testing.T) {
	for _, days := range []int{0, MaxHorizonDays + 1} {
		req := twoForOne()
		req.HorizonDays = days

		_, err := Service{Source: newSource(t)}.Compare(context.Background(), req)

		require.ErrorIs(t, err, ErrInvalidRequest)
	}
}

func TestCompareWarnsAboutStaleAndMissingInputs(t *testing.T) {
	source := newSource(t)
	source.rosterDates = [2]time.Time{fxToday.AddDate(0, 0, -2), fxToday}
	source.poolDate = time.Time{}
	source.schedule = planner.ScheduleCoverage{MissingClubs: []int64{3, 4}}
	source.rosterA = append(append([]fxSpec{}, fxRosterA...), fxSpec{107, "IR", []string{"LW", "IR"}, 0, true})
	source.season = playedBefore(source.season, fxToday.AddDate(0, 0, -10))

	report := compare(t, source, twoForOne())

	require.NotNil(t, report.Evaluation)
	assert.Equal(t, []Warning{
		{WarnRosterStale, "team 10's latest imported roster is of 2026-12-05, before today's fantasy day 2026-12-07: moves since are not seen"},
		{WarnNoLeagueRosters, "no league roster is imported by today: no replacement is offered"},
		{WarnSchedulesMissing, "NHL clubs 3, 4 have no cached schedule: only their imported games count"},
		{WarnGamesStale, "the latest imported game is of 2026-11-26: the forecast misses the games since"},
		{WarnUnforecastPlayers, "team 10: no forecast for Yahoo players 107 (no NHL match or no club): valued at nothing"},
	}, report.Warnings)
}

func TestWarningsFlagStaleLeagueRostersAndMissingGames(t *testing.T) {
	r := Report{
		Teams: [2]TeamRequest{{TeamID: fxTeamA}, {TeamID: fxTeamB}}, RosterDates: [2]time.Time{fxToday, fxToday},
		PoolRosterDate: fxToday.AddDate(0, 0, -1),
		Scenario:       trade.Scenario{Status: trade.StatusUnknown},
	}
	before := r.warnings(fxToday)
	r.Evaluation = &tradeeval.Evaluation{}
	after := r.warnings(fxToday)

	assert.Equal(t, []Warning{
		{WarnLeagueRosterStale, "the unrostered players are those of the league's rosters of 2026-12-06, before today 2026-12-07: some may have been added since"},
		{WarnScenarioUnknown, "the scenario depends on rules or data the league does not state: read the caveats"},
	}, before, "no forecast warning without an evaluation")
	assert.Equal(t, append(before,
		Warning{WarnNoGames, "no completed game of the season is imported: the forecast is the preseason projection alone"}), after)
}

// playedBefore keeps the season's games and lines before cutoff.
func playedBefore(data forecast.SeasonData, cutoff time.Time) forecast.SeasonData {
	out := forecast.SeasonData{Season: data.Season}
	for _, g := range data.Games {
		if g.Date.Before(cutoff) {
			out.Games = append(out.Games, g)
		}
	}
	for _, g := range data.Skaters {
		if g.Date.Before(cutoff) {
			out.Skaters = append(out.Skaters, g)
		}
	}
	for _, g := range data.Goalies {
		if g.Date.Before(cutoff) {
			out.Goalies = append(out.Goalies, g)
		}
	}
	return out
}

func TestNewServiceWaitsForAComparisonSlot(t *testing.T) {
	source := newSource(t)
	s := NewService(source)
	s.Draws = fxDraws
	require.Equal(t, MaxConcurrentComparisons, cap(s.slots))
	for range MaxConcurrentComparisons {
		s.slots <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := s.Compare(ctx, twoForOne())

	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, source.loadedTrades, "a comparison waiting for a slot reads nothing")

	<-s.slots
	report, err := s.Compare(context.Background(), twoForOne())
	require.NoError(t, err)
	require.NotNil(t, report.Evaluation)
	assert.Len(t, s.slots, MaxConcurrentComparisons-1, "the comparison gives its slot back")
}

func TestCompareStopsBeforeForecastingOnceCancelled(t *testing.T) {
	// A draw count forecast.Simulate refuses: any simulation fails with its
	// config error instead of the cancellation.
	trap := Service{Source: newSource(t), Draws: forecast.MaxDraws + 1}
	_, err := trap.Compare(context.Background(), twoForOne())
	require.ErrorContains(t, err, "forecast the horizon: forecast config: draws must be in", "the trap fails any simulation")

	source := newSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err = Service{Source: source, Draws: forecast.MaxDraws + 1}.Compare(ctx, twoForOne())

	require.ErrorIs(t, err, context.Canceled, "no simulation ran")
	assert.Equal(t, 1, source.loadedTrades, "the fake source ignores ctx: the inputs were read")
	assert.Equal(t, 1, source.priorCalls, "the inputs were read")
}
