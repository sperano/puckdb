package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
)

var scenarioNow = time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)

// fakeScenarioRunner records each request and returns report or err.
type fakeScenarioRunner struct {
	requests []matchupodds.ScenarioRequest
	report   matchupodds.ScenarioReport
	err      error
}

func (f *fakeScenarioRunner) Scenarios(_ context.Context, req matchupodds.ScenarioRequest) (matchupodds.ScenarioReport, error) {
	f.requests = append(f.requests, req)
	return f.report, f.err
}

func callScenarios(t *testing.T, runner *fakeScenarioRunner, leagues []string, args map[string]any) (string, bool) {
	t.Helper()
	pinned := matchupScenarioClock
	matchupScenarioClock = func() time.Time { return scenarioNow }
	t.Cleanup(func() { matchupScenarioClock = pinned })
	inner := newFakeYahooQueries()
	inner.leagues[0].Season = weekPlanSeason
	q := tradeQueries{inner}
	tool := yahooMatchupScenariosTool(q, newLeagueGuard(q, leagues), runner)
	result := callTool(t, tool.Handler, args)
	return resultText(t, result), result.IsError
}

func scenarioArgs(extra map[string]any) map[string]any {
	args := map[string]any{"league_id": allowedLeagueID, "team_id": float64(tradeTeamA)}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func scenarioDay(d int) time.Time { return time.Date(2026, time.December, d, 0, 0, 0, 0, time.UTC) }

func baseScenarioRequest() matchupodds.Request {
	return matchupodds.Request{Season: weekPlanSeason, LeagueID: int(allowedLeagueID), TeamID: tradeTeamA, Now: scenarioNow,
		Draws: defaultScenarioDraws, Seed: defaultScenarioSeed}
}

func TestMatchupScenariosToolPassesTheDefaults(t *testing.T) {
	runner := &fakeScenarioRunner{}
	_, isError := callScenarios(t, runner, nil, scenarioArgs(nil))

	require.False(t, isError)
	assert.Equal(t, []matchupodds.ScenarioRequest{{Request: baseScenarioRequest()}}, runner.requests)
}

func TestMatchupScenariosToolPassesTheArguments(t *testing.T) {
	runner := &fakeScenarioRunner{}
	_, isError := callScenarios(t, runner, nil, scenarioArgs(map[string]any{
		"draws": float64(500), "seed": float64(42),
		"scenarios": []any{
			map[string]any{"name": "stream", "pickups": []any{
				map[string]any{"add_player_id": float64(51), "drop_player_id": float64(33), "from": "2026-12-10"},
				map[string]any{"add_player_id": "52", "drop_player_id": nil},
			}},
			map[string]any{"bench": []any{map[string]any{"player_id": float64(31)}},
				"start": []any{map[string]any{"player_id": float64(41), "dates": []any{"2026-12-10", "2026-12-12"}}}},
		},
	}))

	require.False(t, isError)
	want := baseScenarioRequest()
	want.Draws, want.Seed = 500, 42
	assert.Equal(t, []matchupodds.ScenarioRequest{{Request: want, Scenarios: []matchupodds.Scenario{
		{Name: "stream", Pickups: []matchupodds.Pickup{
			{AddYahooPlayerID: 51, DropYahooPlayerID: 33, From: scenarioDay(10)}, {AddYahooPlayerID: 52},
		}},
		{Bench: []matchupodds.LineupChange{{YahooPlayerID: 31}},
			Start: []matchupodds.LineupChange{{YahooPlayerID: 41, Dates: []time.Time{scenarioDay(10), scenarioDay(12)}}}},
	}}}, runner.requests)
}

func TestMatchupScenariosToolRejectsBadArguments(t *testing.T) {
	seven := make([]any, matchupodds.MaxScenarios+1)
	for i := range seven {
		seven[i] = map[string]any{"bench": []any{map[string]any{"player_id": float64(1)}}}
	}
	moves := make([]any, matchupodds.MaxScenarioMoves+1)
	for i := range moves {
		moves[i] = map[string]any{"player_id": float64(i + 1)}
	}
	dates := make([]any, planner.MaxWindowDays+1)
	for i := range dates {
		dates[i] = "2026-12-10"
	}
	one := func(scenario map[string]any) map[string]any { return map[string]any{"scenarios": []any{scenario}} }
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"missing team", map[string]any{"team_id": nil}, "team_id is required"},
		{"too few draws", map[string]any{"draws": float64(99)}, "invalid draws 99: want an integer from 100 to 10000"},
		{"too many draws", map[string]any{"draws": float64(10001)}, "invalid draws 10001: want an integer from 100 to 10000"},
		{"negative seed", map[string]any{"seed": float64(-1)}, "invalid seed -1: want an integer from 0 to 9007199254740991"},
		{"scenarios not an array", map[string]any{"scenarios": "bench"}, `invalid scenarios "bench": want an array of objects`},
		{"too many scenarios", map[string]any{"scenarios": seven}, "scenarios lists 7 scenarios; at most 6"},
		{"scenario not an object", map[string]any{"scenarios": []any{float64(1)}}, "invalid scenarios[0] 1: want an object"},
		{"unknown field", one(map[string]any{"drop": []any{}}), `scenarios[0] has unknown field "drop" (allowed: name, pickups, bench, start)`},
		{"name not a string", one(map[string]any{"name": float64(3)}), "invalid scenarios[0].name 3: want a string of at most 80 characters"},
		{"long name", one(map[string]any{"name": strings.Repeat("x", matchupodds.MaxScenarioNameRunes+1)}),
			`invalid scenarios[0].name "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx...: want a string of at most 80 characters`},
		{"pickups not an array", one(map[string]any{"pickups": "51"}), `invalid scenarios[0].pickups "51": want an array`},
		{"too many moves in a list", one(map[string]any{"bench": moves}), "scenarios[0].bench lists 7 items; at most 6"},
		{"pickup without add", one(map[string]any{"pickups": []any{map[string]any{"drop_player_id": float64(3)}}}),
			"scenarios[0].pickups[0].add_player_id is required"},
		{"fractional add", one(map[string]any{"pickups": []any{map[string]any{"add_player_id": 1.5}}}),
			"invalid scenarios[0].pickups[0].add_player_id 1.5: want an integer from 1 to 2147483647"},
		{"zero drop", one(map[string]any{"pickups": []any{map[string]any{"add_player_id": float64(5), "drop_player_id": float64(0)}}}),
			"invalid scenarios[0].pickups[0].drop_player_id 0: want an integer from 1 to 2147483647"},
		{"bad from", one(map[string]any{"pickups": []any{map[string]any{"add_player_id": float64(5), "from": "2026-02-30"}}}),
			`invalid scenarios[0].pickups[0].from "2026-02-30": want a date as YYYY-MM-DD`},
		{"pickup field unknown", one(map[string]any{"pickups": []any{map[string]any{"add_player_id": float64(5), "faab": float64(3)}}}),
			`scenarios[0].pickups[0] has unknown field "faab" (allowed: add_player_id, drop_player_id, from)`},
		{"start without player", one(map[string]any{"start": []any{map[string]any{"dates": []any{}}}}), "scenarios[0].start[0].player_id is required"},
		{"bench player zero", one(map[string]any{"bench": []any{map[string]any{"player_id": float64(0)}}}),
			"invalid scenarios[0].bench[0].player_id 0: want an integer from 1 to 2147483647"},
		{"dates not an array", one(map[string]any{"bench": []any{map[string]any{"player_id": float64(1), "dates": "2026-12-10"}}}),
			`invalid scenarios[0].bench[0].dates "2026-12-10": want an array of dates`},
		{"too many dates", one(map[string]any{"bench": []any{map[string]any{"player_id": float64(1), "dates": dates}}}),
			"scenarios[0].bench[0].dates lists 15 dates; at most 14"},
		{"empty dates", one(map[string]any{"bench": []any{map[string]any{"player_id": float64(1), "dates": []any{}}}}),
			"scenarios[0].bench[0].dates is empty; omit it for every day left"},
		{"bad date", one(map[string]any{"start": []any{map[string]any{"player_id": float64(1), "dates": []any{"Dec 10"}}}}),
			`invalid scenarios[0].start[0].dates[0] "Dec 10": want a date as YYYY-MM-DD`},
		{"unknown team", map[string]any{"team_id": float64(9)}, "team 9 not found in league 1001 (use get_yahoo_teams_by_league)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := scenarioArgs(nil)
			for k, v := range tt.args {
				if v == nil {
					delete(args, k)
				} else {
					args[k] = v
				}
			}
			runner := &fakeScenarioRunner{}
			text, isError := callScenarios(t, runner, nil, args)

			assert.True(t, isError)
			assert.Equal(t, tt.want, text)
			assert.Empty(t, runner.requests, "nothing is simulated for a bad argument")
		})
	}
}

func TestMatchupScenariosToolRefusesALeagueOutsideTheAllowlist(t *testing.T) {
	runner := &fakeScenarioRunner{}
	args := scenarioArgs(nil)
	args["league_id"] = otherLeagueID

	text, isError := callScenarios(t, runner, []string{allowedLeagueKey}, args)

	assert.True(t, isError)
	assert.Equal(t, "unknown league_id 2002", text)
	assert.Empty(t, runner.requests)
}

func TestMatchupScenariosToolHidesALeagueLookupFailure(t *testing.T) {
	inner := newFakeYahooQueries()
	inner.lookupErr = errors.New(`dial tcp 10.0.0.5:5432: password authentication failed`)
	q := tradeQueries{inner}
	runner := &fakeScenarioRunner{}
	tool := yahooMatchupScenariosTool(q, newLeagueGuard(q, nil), runner)

	result := callTool(t, tool.Handler, scenarioArgs(nil))

	assert.True(t, result.IsError)
	assert.Equal(t, scenarioInternalErrorText, resultText(t, result), "the database error stays in the server log")
	assert.Empty(t, runner.requests)
}

func TestMatchupScenariosToolReportsARunnerError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"invalid request", fmt.Errorf("%w: scenario 1: no pickup, bench or start", matchupodds.ErrInvalidRequest),
			"invalid matchup odds request: scenario 1: no pickup, bench or start"},
		{"roto league", fmt.Errorf("league 1001: %w", matchupodds.ErrUnsupportedFormat),
			"league 1001: league format has no head-to-head category matchup"},
		{"no matchup", fmt.Errorf("league 1001 team 3 on 2026-12-09: %w", matchupodds.ErrNoMatchup),
			"league 1001 team 3 on 2026-12-09: no matchup with week dates covers the day"},
		{"week over", fmt.Errorf("%w: it ended 2026-12-06", matchupodds.ErrWeekOver),
			"the matchup week has no day left to play: it ended 2026-12-06"},
		{"unusable rules", fmt.Errorf("%w: stand-in rules", planner.ErrUnsupportedLeague), "league rules cannot be planned: stand-in rules"},
		{"no rules", fmt.Errorf("season 2026 league 1001: %w", draft.ErrNoRules), "season 2026 league 1001: no league rules imported"},
		{"no roster", fmt.Errorf("league 1001: %w", planner.ErrNoRoster), "league 1001: no imported roster"},
		{"cancelled", fmt.Errorf("forecast: %w", context.Canceled), "forecast: context canceled"},
		{"deadline", fmt.Errorf("forecast: %w", context.DeadlineExceeded), "forecast: context deadline exceeded"},
		{"database failure", fmt.Errorf("load: %w", errors.New(`dial tcp 10.0.0.5:5432: password authentication failed`)),
			scenarioInternalErrorText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, isError := callScenarios(t, &fakeScenarioRunner{err: tt.err}, nil, scenarioArgs(nil))

			assert.True(t, isError)
			assert.Equal(t, tt.want, text)
		})
	}
}

func scenarioReport() matchupodds.ScenarioReport {
	return matchupodds.ScenarioReport{Report: matchupodds.Report{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), LeagueKey: allowedLeagueKey, Now: scenarioNow,
		Today: scenarioDay(9), WeekStart: scenarioDay(7), WeekEnd: scenarioDay(13), Draws: defaultScenarioDraws, Seed: defaultScenarioSeed,
		Teams: [2]matchupodds.TeamReport{{TeamID: tradeTeamA, Name: tradeTeamAName}, {TeamID: tradeTeamB, Name: tradeTeamBName}},
	}}
}

func TestMatchupScenariosToolRendersTheReport(t *testing.T) {
	text, isError := callScenarios(t, &fakeScenarioRunner{report: scenarioReport()}, nil, scenarioArgs(nil))

	require.False(t, isError, text)
	assert.True(t, strings.HasPrefix(text, "# Matchup scenarios: Sellers vs Buyers\n"), text)
	assert.Contains(t, text, "## Interpretation")
}

func TestMatchupScenariosToolRefusesAnOversizedResult(t *testing.T) {
	report := scenarioReport()
	report.Teams[0].Name = strings.Repeat("x", maxScenarioOutputBytes)

	text, isError := callScenarios(t, &fakeScenarioRunner{report: report}, nil, scenarioArgs(nil))

	assert.True(t, isError)
	assert.True(t, strings.HasSuffix(text, "bytes; maximum is 98304: compare fewer scenarios"), text)
}
