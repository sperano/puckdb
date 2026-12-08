package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/trade"
	"github.com/sperano/puckdb/internal/tradecompare"
	"github.com/sperano/puckdb/internal/tradeeval"
)

const (
	tradeTeamA     = 3
	tradeTeamB     = 4
	tradeTeamAName = "Sellers"
	tradeTeamBName = "Buyers"
	tradeSentID    = 31
	tradeGotID     = 41
	tradeAddedID   = 51
	tradeDroppedID = 33
)

var tradeNow = time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC)

// fakeTradeComparer records each request and returns report or err.
type fakeTradeComparer struct {
	requests []tradecompare.Request
	report   tradecompare.Report
	err      error
}

func (f *fakeTradeComparer) Compare(_ context.Context, req tradecompare.Request) (tradecompare.Report, error) {
	f.requests = append(f.requests, req)
	return f.report, f.err
}

// tradeQueries serves the allowed league and its two trading teams.
type tradeQueries struct {
	*fakeYahooQueries
}

func (q tradeQueries) GetYahooTeam(_ context.Context, arg sqlcdb.GetYahooTeamParams) (sqlcdb.YahooTeam, error) {
	names := map[int32]string{tradeTeamA: tradeTeamAName, tradeTeamB: tradeTeamBName}
	if name, ok := names[arg.ID]; ok && arg.LeagueID == allowedLeagueID {
		return sqlcdb.YahooTeam{LeagueID: arg.LeagueID, ID: arg.ID, Name: name}, nil
	}
	return sqlcdb.YahooTeam{}, pgx.ErrNoRows
}

func callTrade(t *testing.T, trades *fakeTradeComparer, leagues []string, args map[string]any) (string, bool) {
	t.Helper()
	pinned := tradeClock
	tradeClock = func() time.Time { return tradeNow }
	t.Cleanup(func() { tradeClock = pinned })
	inner := newFakeYahooQueries()
	inner.leagues[0].Season = weekPlanSeason
	q := tradeQueries{inner}
	tool := yahooTradeTool(q, newLeagueGuard(q, leagues), trades)
	result := callTool(t, tool.Handler, args)
	return resultText(t, result), result.IsError
}

func tradeArgs(extra map[string]any) map[string]any {
	args := map[string]any{"league_id": allowedLeagueID, "team_id": tradeTeamA, "other_team_id": tradeTeamB,
		"send_player_ids": []any{float64(tradeSentID)}}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func TestTradeToolPassesTheDefaults(t *testing.T) {
	trades := &fakeTradeComparer{}
	_, isError := callTrade(t, trades, nil, tradeArgs(nil))

	require.False(t, isError)
	assert.Equal(t, []tradecompare.Request{{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), Now: tradeNow, HorizonDays: tradecompare.DefaultHorizonDays,
		Teams: [2]tradecompare.TeamRequest{{TeamID: tradeTeamA, Sends: []int{tradeSentID}}, {TeamID: tradeTeamB}},
	}}, trades.requests)
}

func TestTradeToolPassesTheArguments(t *testing.T) {
	trades := &fakeTradeComparer{}
	_, isError := callTrade(t, trades, nil, tradeArgs(map[string]any{
		"receive_player_ids": []any{float64(tradeGotID), float64(42)}, "drop_player_ids": []any{float64(33)},
		"other_drop_player_ids": []any{float64(43)}, "horizon_days": float64(28),
	}))

	require.False(t, isError)
	assert.Equal(t, []tradecompare.Request{{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), Now: tradeNow, HorizonDays: 28,
		Teams: [2]tradecompare.TeamRequest{
			{TeamID: tradeTeamA, Sends: []int{tradeSentID}, Drops: []int{33}},
			{TeamID: tradeTeamB, Sends: []int{tradeGotID, 42}, Drops: []int{43}},
		},
	}}, trades.requests)
}

func TestTradeToolRejectsBadArguments(t *testing.T) {
	eleven := make([]any, maxTradePlayers+1)
	for i := range eleven {
		eleven[i] = float64(i + 1)
	}
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"missing partner", map[string]any{"other_team_id": nil}, "other_team_id is required"},
		{"nothing traded", map[string]any{"send_player_ids": nil}, "name the traded players in send_player_ids or receive_player_ids"},
		{"empty lists", map[string]any{"send_player_ids": []any{}, "receive_player_ids": []any{}},
			"name the traded players in send_player_ids or receive_player_ids"},
		{"not an array", map[string]any{"send_player_ids": "31"}, `invalid send_player_ids "31": want an array of integers`},
		{"fractional player", map[string]any{"drop_player_ids": []any{1.5}}, "invalid drop_player_ids[0] 1.5: want an integer from 1 to 2147483647"},
		{"too many players", map[string]any{"receive_player_ids": eleven}, "receive_player_ids lists 11 players; at most 10"},
		{"horizon too long", map[string]any{"horizon_days": float64(57)}, "invalid horizon_days 57: want an integer from 1 to 56"},
		{"zero horizon", map[string]any{"horizon_days": float64(0)}, "invalid horizon_days 0: want an integer from 1 to 56"},
		{"unknown partner", map[string]any{"other_team_id": float64(9)}, "team 9 not found in league 1001 (use get_yahoo_teams_by_league)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := tradeArgs(nil)
			for k, v := range tt.args {
				if v == nil {
					delete(args, k)
				} else {
					args[k] = v
				}
			}
			trades := &fakeTradeComparer{}
			text, isError := callTrade(t, trades, nil, args)

			assert.True(t, isError)
			assert.Equal(t, tt.want, text)
			assert.Empty(t, trades.requests, "nothing is evaluated for a bad argument")
		})
	}
}

func TestTradeToolRefusesALeagueOutsideTheAllowlist(t *testing.T) {
	trades := &fakeTradeComparer{}
	args := tradeArgs(nil)
	args["league_id"] = otherLeagueID

	text, isError := callTrade(t, trades, []string{allowedLeagueKey}, args)

	assert.True(t, isError)
	assert.Equal(t, "unknown league_id 2002", text)
	assert.Empty(t, trades.requests)
}

func TestTradeToolReportsAComparerError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"no projection", fmt.Errorf("season 20262027: %w: the season is not imported", tradecompare.ErrNoProjection),
			"season 20262027: no preseason projection: the season is not imported"},
		{"invalid request", fmt.Errorf("%w: horizon of 0 days is outside 1..56", tradecompare.ErrInvalidRequest),
			"invalid trade comparison request: horizon of 0 days is outside 1..56"},
		{"invalid trade", fmt.Errorf("%w: no player is traded", trade.ErrInvalidTrade), "invalid trade request: no player is traded"},
		{"no rules", fmt.Errorf("season 2026 league 1001: %w", draft.ErrNoRules), "season 2026 league 1001: no league rules imported"},
		{"no roster", fmt.Errorf("league 1001 team 2 on or before 2026-12-08: %w", planner.ErrNoRoster),
			"league 1001 team 2 on or before 2026-12-08: no imported roster"},
		{"cancelled", fmt.Errorf("forecast draws: %w", context.Canceled), "forecast draws: context canceled"},
		{"deadline", fmt.Errorf("forecast draws: %w", context.DeadlineExceeded), "forecast draws: context deadline exceeded"},
		{"database failure", fmt.Errorf("load the player pool: %w", errors.New(`dial tcp 10.0.0.5:5432: password authentication failed for user "puckdb"`)),
			tradeInternalErrorText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, isError := callTrade(t, &fakeTradeComparer{err: tt.err}, nil, tradeArgs(nil))

			assert.True(t, isError)
			assert.Equal(t, tt.want, text)
		})
	}
}

func TestTradeToolRefusesAnOversizedResult(t *testing.T) {
	report := infeasibleTradeReport()
	report.Scenario.Infeasible[0].Detail = strings.Repeat("x", maxTradeOutputBytes)

	text, isError := callTrade(t, &fakeTradeComparer{report: report}, nil, tradeArgs(nil))

	assert.True(t, isError)
	assert.True(t, strings.HasSuffix(text, "bytes; maximum is 65536: trade fewer players"), text)
}

func tradeDay(d int) time.Time { return time.Date(2026, time.December, d, 0, 0, 0, 0, time.UTC) }

func tradeTeams() [2]tradecompare.TeamRequest {
	return [2]tradecompare.TeamRequest{{TeamID: tradeTeamA, Sends: []int{tradeSentID}}, {TeamID: tradeTeamB, Sends: []int{tradeGotID}}}
}

func tradePool() map[int]tradecompare.PoolPlayer {
	return map[int]tradecompare.PoolPlayer{
		tradeSentID:  {YahooPlayerID: tradeSentID, Name: "Sent Skater", Team: "TOR", Positions: []string{"C"}},
		tradeGotID:   {YahooPlayerID: tradeGotID, Name: "Got Goalie", Team: "MTL", Positions: []string{"G"}},
		tradeAddedID: {YahooPlayerID: tradeAddedID, Name: "Added Wing", Team: "OTT", Positions: []string{"LW", "RW"}},
	}
}

func infeasibleTradeReport() tradecompare.Report {
	return tradecompare.Report{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), LeagueKey: allowedLeagueKey, Now: tradeNow,
		Teams: tradeTeams(), HorizonDays: 14, RosterDates: [2]time.Time{tradeDay(8), tradeDay(8)}, PoolRosterDate: tradeDay(8),
		Scenario: trade.Scenario{Status: trade.StatusInfeasible, ProcessDay: tradeDay(8),
			Horizon:    trade.Horizon{From: tradeDay(8), To: tradeDay(21), Days: 14},
			Infeasible: []trade.Problem{{Code: trade.ProblemOverCapacity, TeamID: tradeTeamB, Detail: "receives 1 active player with no free seat: name 1 drop"}}},
		NotEvaluable: "the trade is infeasible: see the scenario's problems",
		Players:      tradePool(),
	}
}

func TestTradeTextOfAnInfeasibleTrade(t *testing.T) {
	text, isError := callTrade(t, &fakeTradeComparer{report: infeasibleTradeReport()}, nil, tradeArgs(nil))

	require.False(t, isError)
	assert.Equal(t, `# league_id=1001 league_key=465.l.1001 season=2026 team_id=3 team=Sellers other_team_id=4 other_team=Buyers horizon_days=14 now=2026-12-08T17:00:00Z submits="nothing (recommendations only)" status=infeasible from=2026-12-08 to=2026-12-21 process_day=2026-12-08 roster_dates=2026-12-08,2026-12-08 league_roster_date=2026-12-08 schedule_fetched_at="" clubs_without_schedule=0
## warnings
- none
## trade
- Sellers sends Sent Skater [Yahoo 31; C; TOR]
- Buyers sends Got Goalie [Yahoo 41; G; MTL]
## problems
- infeasible over_capacity (Buyers): receives 1 active player with no free seat: name 1 drop
not evaluated: the trade is infeasible: see the scenario's problems
## rule_issues
- none
`, text)
}

func TestTradeTextOfABlockedLeague(t *testing.T) {
	report := tradecompare.Report{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), LeagueKey: allowedLeagueKey, Now: tradeNow, Teams: tradeTeams(), HorizonDays: 7,
		Blocking: []planner.RuleIssue{{Rule: planner.RuleScoringType, Kind: planner.IssueUnsupported, Blocking: true, Detail: "point scoring"}},
	}
	text, isError := callTrade(t, &fakeTradeComparer{report: report}, nil, tradeArgs(nil))

	require.False(t, isError)
	assert.Equal(t, `# league_id=1001 league_key=465.l.1001 season=2026 team_id=3 team=Sellers other_team_id=4 other_team=Buyers horizon_days=7 now=2026-12-08T17:00:00Z submits="nothing (recommendations only)" status=blocked
## blocking_rules
- unsupported scoring_type: point scoring
## rule_issues
- none
`, text)
}

func dist(mean, p10, p50, p90 float64) forecast.Distribution {
	return forecast.Distribution{Mean: mean, P10: p10, P50: p50, P90: p90}
}

func evaluatedTradeReport() tradecompare.Report {
	r := infeasibleTradeReport()
	r.Scenario.Status, r.Scenario.Infeasible, r.NotEvaluable = trade.StatusUnknown, nil, ""
	r.Teams[0].Drops = []int{tradeDroppedID}
	r.Scenario.Unknown = []trade.Problem{{Code: trade.ProblemCantCutUnverified, TeamID: tradeTeamA, Detail: "the can't-cut list is not imported"}}
	r.Schedule = planner.ScheduleCoverage{FetchedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	r.LatestGame, r.Projection, r.Forecast = tradeDay(7), tradecompare.ProjectionInfo{AsOf: tradeDay(1), Players: 900}, forecast.Coverage{Players: 850}
	r.Warnings = []tradecompare.Warning{{Code: tradecompare.WarnRosterStale, Message: "team 3's roster is old"}}
	goals := tradeeval.Category{StatID: 1, Abbr: "G", Direction: draft.HigherIsBetter}
	savePct := tradeeval.Category{StatID: 26, Abbr: "SV%", Direction: draft.HigherIsBetter, Ratio: true}
	gaa := tradeeval.Category{StatID: 23, Abbr: "GAA", Direction: draft.LowerIsBetter, Ratio: true}
	teamA := tradeeval.TeamEvaluation{TeamID: tradeTeamA,
		Value: tradeeval.ValueOutcome{Delta: dist(1.25, -0.5, 1.2, 3), Gain: 0.71},
		Categories: []tradeeval.CategoryOutcome{
			{Category: goals, Before: dist(10, 0, 0, 0), After: dist(9.5, 0, 0, 0), Delta: dist(-0.5, -2, 0, 1), Better: 0.2, Worse: 0.5, Defined: true},
			{Category: savePct, Before: dist(0.905, 0, 0, 0), After: dist(0.911, 0, 0, 0), Delta: dist(0.006, -0.01, 0, 0.02), Better: 0.6, Worse: 0.4, Defined: true, Undefined: 3},
			{Category: gaa, Undefined: 200},
		},
		Replacements: []tradeeval.ChosenReplacement{{Replacement: trade.Replacement{
			Player: planner.RosterPlayer{YahooPlayerID: tradeAddedID}, JoinDay: tradeDay(9)}, ExpectedGain: 0.42}},
		Players: []tradeeval.PlayerUsage{
			{YahooPlayerID: tradeSentID, Change: trade.ChangeSent, Forecast: true, StartsBefore: 7, GamesBefore: 6.5},
			{YahooPlayerID: tradeGotID, Change: trade.ChangeReceived, Forecast: true, StartsAfter: 5, GamesAfter: 4.25},
			{YahooPlayerID: 99, Change: trade.ChangeKept},
		},
	}
	teamB := tradeeval.TeamEvaluation{TeamID: tradeTeamB, Value: tradeeval.ValueOutcome{Delta: dist(-1, -2, -1, 0), Gain: 0.1},
		Categories: []tradeeval.CategoryOutcome{
			{Category: goals, Delta: dist(0.5, 0, 0.5, 1), Better: 0.5, Worse: 0.1, Defined: true},
			{Category: gaa, Before: dist(2.5, 0, 0, 0), After: dist(2.75, 0, 0, 0), Delta: dist(0.25, 0, 0.25, 0.5), Better: 0.2, Worse: 0.6, Defined: true},
		}}
	r.Evaluation = &tradeeval.Evaluation{Status: trade.StatusUnknown, Draws: 500, Teams: [2]tradeeval.TeamEvaluation{teamA, teamB},
		Assumptions: []string{"every claim succeeds"}}
	r.WeightNotes = []string{"category GAA does not vary over the pool: weight 0"}
	r.Sensitivity = []tradecompare.Variant{
		{HorizonDays: 14, Status: trade.StatusUnknown, Teams: [2]tradecompare.VariantTeam{
			{Value: tradeeval.ValueOutcome{Delta: dist(0.8, 0, 0, 0), Gain: 0.6}, Categories: teamA.Categories},
			{Value: tradeeval.ValueOutcome{Delta: dist(-1, 0, 0, 0), Gain: 0.1}, Categories: teamB.Categories}}},
		{HorizonDays: 7, Replacements: true, Err: "trade scenario cannot be evaluated"},
	}
	return r
}

func TestTradeTextOfAnEvaluatedTrade(t *testing.T) {
	text, isError := callTrade(t, &fakeTradeComparer{report: evaluatedTradeReport()}, nil, tradeArgs(nil))

	require.False(t, isError)
	assert.Equal(t, `# league_id=1001 league_key=465.l.1001 season=2026 team_id=3 team=Sellers other_team_id=4 other_team=Buyers horizon_days=14 now=2026-12-08T17:00:00Z submits="nothing (recommendations only)" status=unknown from=2026-12-08 to=2026-12-21 process_day=2026-12-08 roster_dates=2026-12-08,2026-12-08 league_roster_date=2026-12-08 schedule_fetched_at=2026-12-08T09:00:00Z clubs_without_schedule=0 draws=500 latest_game=2026-12-07 projection_as_of=2026-12-01 forecast_players=850
## warnings
- roster_stale: team 3's roster is old
## trade
- Sellers sends Sent Skater [Yahoo 31; C; TOR]; drops Yahoo 33
- Buyers sends Got Goalie [Yahoo 41; G; MTL]
## problems
- unknown cant_cut_unverified (Sellers): the can't-cut list is not imported
## Sellers (team 3)
value change: mean +1.25 (P10 -0.50, P50 +1.20, P90 +3.00), rises in 71% of draws
categories (before -> after mean, change mean [P10, P90], share of draws better/worse):
- G 10.00 -> 9.50, -0.50 [-2.00, +1.00], better 20%, worse 50%
- SV% 0.905 -> 0.911, +0.006 [-0.010, +0.020], better 60%, worse 40% (3 draws undefined)
- GAA n/a (no draw defines it)
replacements added:
- Added Wing [Yahoo 51; LW/RW; OTT] from 2026-12-09, expected gain +0.42
players (starts before -> after, expected games before -> after):
- Sent Skater [Yahoo 31; C; TOR] sent: 7 -> 0, 6.50 -> 0.00
- Got Goalie [Yahoo 41; G; MTL] received: 0 -> 5, 0.00 -> 4.25
- Yahoo 99 kept: 0 -> 0, 0.00 -> 0.00, no forecast
## Buyers (team 4)
value change: mean -1.00 (P10 -2.00, P50 -1.00, P90 0.00), rises in 10% of draws
categories (before -> after mean, change mean [P10, P90], share of draws better/worse):
- G 0.00 -> 0.00, +0.50 [0.00, +1.00], better 50%, worse 10%
- GAA 2.500 -> 2.750, +0.250 [0.000, +0.500], better 20%, worse 60% (lower is better)
players (starts before -> after, expected games before -> after):
## sensitivity (value change mean, rises in share of draws; category change means)
- 14 days without replacements (unknown):
  - Sellers: +0.80, 60%, 0 replacement(s); G -0.50, SV% +0.006, GAA n/a
  - Buyers: -1.00, 10%, 0 replacement(s); G +0.50, GAA +0.250
- 7 days: not evaluated: trade scenario cannot be evaluated
## assumptions
- every claim succeeds
- category GAA does not vary over the pool: weight 0
## rule_issues
- none
`, text)
}

// sensitivitySection is the text's sensitivity section, up to the next one.
func sensitivitySection(t *testing.T, text string) string {
	t.Helper()
	_, after, ok := strings.Cut(text, "## sensitivity")
	require.True(t, ok, text)
	section, _, ok := strings.Cut(after, "\n## assumptions")
	require.True(t, ok, text)
	return section
}

func TestTradeTextOfTheSensitivityVariants(t *testing.T) {
	goals := []tradeeval.CategoryOutcome{{Category: tradeeval.Category{StatID: 1, Abbr: "G", Direction: draft.HigherIsBetter},
		Delta: dist(1.5, 0, 0, 0), Defined: true}}
	withReplacement := tradecompare.Variant{HorizonDays: 28, Replacements: true, Status: trade.StatusLegal,
		Teams: [2]tradecompare.VariantTeam{
			{Value: tradeeval.ValueOutcome{Delta: dist(2, 0, 0, 0), Gain: 0.8}, Categories: goals, Replacements: 1},
			{Value: tradeeval.ValueOutcome{Delta: dist(-0.5, 0, 0, 0), Gain: 0.3}, Categories: goals},
		}}
	tests := []struct {
		name        string
		horizonDays int
		variants    []tradecompare.Variant
		want        string
	}{
		{"no variant", 14, nil, ` (value change mean, rises in share of draws; category change means)
- none
no replacement was added over the requested 14 days, so no variant without replacements`},
		{"another requested horizon", 7, nil, ` (value change mean, rises in share of draws; category change means)
- none
no replacement was added over the requested 7 days, so no variant without replacements`},
		{"only variants with replacements", 14, []tradecompare.Variant{withReplacement}, ` (value change mean, rises in share of draws; category change means)
- 28 days (legal):
  - Sellers: +2.00, 80%, 1 replacement(s); G +1.50
  - Buyers: -0.50, 30%, 0 replacement(s); G +1.50
no replacement was added over the requested 14 days, so no variant without replacements`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := evaluatedTradeReport()
			report.HorizonDays = tt.horizonDays
			report.Sensitivity = tt.variants

			text, isError := callTrade(t, &fakeTradeComparer{report: report}, nil, tradeArgs(nil))

			require.False(t, isError)
			assert.Equal(t, tt.want, sensitivitySection(t, text))
		})
	}
}
