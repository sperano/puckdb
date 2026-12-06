package mcpserver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/weekplan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	weekPlanTeamID   = 7
	weekPlanSeason   = 2026
	weekPlanTeamName = "Streamers"
)

var weekPlanNow = time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC)

// fakeWeekPlanner records each request and returns report or err.
type fakeWeekPlanner struct {
	requests []weekplan.Request
	report   weekplan.Report
	err      error
}

func (f *fakeWeekPlanner) Plan(_ context.Context, req weekplan.Request) (weekplan.Report, error) {
	f.requests = append(f.requests, req)
	return f.report, f.err
}

// weekPlanQueries serves the allowed league and one team of it.
type weekPlanQueries struct {
	*fakeYahooQueries
}

func (q weekPlanQueries) GetYahooTeam(_ context.Context, arg sqlcdb.GetYahooTeamParams) (sqlcdb.YahooTeam, error) {
	if arg.LeagueID == allowedLeagueID && arg.ID == weekPlanTeamID {
		return sqlcdb.YahooTeam{LeagueID: arg.LeagueID, ID: arg.ID, Name: weekPlanTeamName}, nil
	}
	return sqlcdb.YahooTeam{}, pgx.ErrNoRows
}

func newWeekPlanQueries() weekPlanQueries {
	q := newFakeYahooQueries()
	q.leagues[0].Season = weekPlanSeason
	return weekPlanQueries{q}
}

func callWeekPlan(t *testing.T, plans *fakeWeekPlanner, args map[string]any) (*fakeWeekPlanner, string, bool) {
	t.Helper()
	pinned := weekPlanClock
	weekPlanClock = func() time.Time { return weekPlanNow }
	t.Cleanup(func() { weekPlanClock = pinned })
	q := newWeekPlanQueries()
	tool := yahooWeekPlanTool(q, newLeagueGuard(q, nil), plans)
	result := callTool(t, tool.Handler, args)
	return plans, resultText(t, result), result.IsError
}

func TestWeekPlanToolPassesTheDefaults(t *testing.T) {
	plans, _, isError := callWeekPlan(t, &fakeWeekPlanner{}, map[string]any{"league_id": allowedLeagueID, "team_id": weekPlanTeamID})

	require.False(t, isError)
	assert.Equal(t, []weekplan.Request{{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), TeamID: weekPlanTeamID, Now: weekPlanNow,
		MaxAdds: planner.MaxSearchAdds, CarryGames: weekplan.DefaultCarryGames,
	}}, plans.requests)
}

func TestWeekPlanToolPassesTheArguments(t *testing.T) {
	plans, _, isError := callWeekPlan(t, &fakeWeekPlanner{}, map[string]any{
		"league_id": allowedLeagueID, "team_id": weekPlanTeamID, "from": "2026-12-09", "to": "2026-12-11",
		"max_adds": 1, "carry_games": 1.5,
	})

	require.False(t, isError)
	assert.Equal(t, []weekplan.Request{{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), TeamID: weekPlanTeamID, Now: weekPlanNow,
		From: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC),
		MaxAdds: 1, CarryGames: 1.5,
	}}, plans.requests)
}

func TestWeekPlanToolTakesIntegerCarryGames(t *testing.T) {
	plans, _, isError := callWeekPlan(t, &fakeWeekPlanner{}, map[string]any{
		"league_id": allowedLeagueID, "team_id": weekPlanTeamID, "carry_games": 0,
	})

	require.False(t, isError)
	require.Len(t, plans.requests, 1)
	assert.Zero(t, plans.requests[0].CarryGames)
}

func TestWeekPlanToolRejectsBadArguments(t *testing.T) {
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"missing team", map[string]any{}, "team_id is required"},
		{"max adds above the search bound", map[string]any{"team_id": weekPlanTeamID, "max_adds": 5}, "invalid max_adds 5: want an integer from 0 to 4"},
		{"fractional max adds", map[string]any{"team_id": weekPlanTeamID, "max_adds": 1.5}, "invalid max_adds 1.5: want an integer from 0 to 4"},
		{"negative carry games", map[string]any{"team_id": weekPlanTeamID, "carry_games": -1}, "carry_games must be a number from 0 to 82, got -1"},
		{"carry games above a season", map[string]any{"team_id": weekPlanTeamID, "carry_games": 83}, "carry_games must be a number from 0 to 82, got 83"},
		{"text carry games", map[string]any{"team_id": weekPlanTeamID, "carry_games": "3"}, `carry_games must be a number from 0 to 82, got "3"`},
		{"bad date", map[string]any{"team_id": weekPlanTeamID, "from": "2026-02-30"}, `invalid from "2026-02-30": want a date as YYYY-MM-DD`},
		{"unknown team", map[string]any{"team_id": weekPlanTeamID + 1}, "team 8 not found in league 1001 (use get_yahoo_teams_by_league)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.args["league_id"] = allowedLeagueID
			plans, text, isError := callWeekPlan(t, &fakeWeekPlanner{}, tt.args)

			assert.True(t, isError)
			assert.Equal(t, tt.want, text)
			assert.Empty(t, plans.requests, "no plan is computed for a bad argument")
		})
	}
}

func TestWeekPlanToolRefusesAnUnimportedLeague(t *testing.T) {
	q := weekPlanQueries{&fakeYahooQueries{}}
	plans := &fakeWeekPlanner{}
	tool := yahooWeekPlanTool(q, newLeagueGuard(q, nil), plans)

	result := callTool(t, tool.Handler, map[string]any{"league_id": missingLeagueID, "team_id": weekPlanTeamID})

	assert.True(t, result.IsError)
	assert.Equal(t, "unknown league_id 3003", resultText(t, result))
	assert.Empty(t, plans.requests)
}

func TestWeekPlanToolReportsAPlannerError(t *testing.T) {
	err := errors.New("league 1001: no draft ranking projection: no draft ranking snapshot is served (refreshDraftRankings)")
	_, text, isError := callWeekPlan(t, &fakeWeekPlanner{err: err}, map[string]any{"league_id": allowedLeagueID, "team_id": weekPlanTeamID})

	assert.True(t, isError)
	assert.Equal(t, err.Error(), text)
}

func TestWeekPlanToolRefusesAnOversizedResult(t *testing.T) {
	report := blockedWeekPlanReport()
	report.Blocking[0].Detail = strings.Repeat("x", maxWeekPlanOutputBytes)
	_, text, isError := callWeekPlan(t, &fakeWeekPlanner{report: report}, map[string]any{"league_id": allowedLeagueID, "team_id": weekPlanTeamID})

	assert.True(t, isError)
	assert.Contains(t, text, "weekly plan result is ")
	assert.True(t, strings.HasSuffix(text, "bytes; maximum is 65536: shorten the window with to or lower max_adds"), text)
}

func blockedWeekPlanReport() weekplan.Report {
	return weekplan.Report{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), TeamID: weekPlanTeamID, LeagueKey: allowedLeagueKey, Now: weekPlanNow,
		From: planDay(12, 8), To: planDay(12, 13),
		Blocking: []planner.RuleIssue{{Rule: planner.RuleScoringType, Kind: planner.IssueUnsupported, Blocking: true, Detail: "point scoring"}},
		Issues:   []planner.RuleIssue{{Rule: planner.RuleMaxAdds, Kind: planner.IssueMissing, Detail: "not stated"}},
	}
}

func TestWeekPlanTextOfABlockedLeague(t *testing.T) {
	_, text, isError := callWeekPlan(t, &fakeWeekPlanner{report: blockedWeekPlanReport()},
		map[string]any{"league_id": allowedLeagueID, "team_id": weekPlanTeamID})

	require.False(t, isError)
	assert.Equal(t, `# league_id=1001 league_key=465.l.1001 season=2026 team_id=7 team=Streamers from=2026-12-08 to=2026-12-13 now=2026-12-08T17:00:00Z submits="nothing (recommendations only)" status=blocked
## blocking_rules
- unsupported scoring_type: point scoring
## rule_issues
- missing max_adds: not stated
`, text)
}

func planDay(month time.Month, d int) time.Time {
	return time.Date(2026, month, d, 0, 0, 0, 0, time.UTC)
}

// Yahoo IDs and stat IDs of the rendered report.
const (
	planKeeperID   = 11
	planStreamerID = 21
	planDroppedID  = 12
	planStatGoals  = 1
	planStatGAA    = 23
)

func plannedReport() weekplan.Report {
	totals := func(goals, gaa float64, gaaDefined bool) []planner.CategoryTotal {
		return []planner.CategoryTotal{
			{StatID: planStatGoals, Abbr: "G", Direction: draft.HigherIsBetter, Value: goals, Defined: true},
			{StatID: planStatGAA, Abbr: "GAA", Direction: draft.LowerIsBetter, Value: gaa, Defined: gaaDefined},
		}
	}
	baseline := planner.Plan{Value: 1.5, Starts: 2, Totals: totals(0.5, 0, false), Days: []planner.PlanDay{
		{Date: planDay(12, 8), Value: 1.5, Assignments: []draft.SlotAssignment{{Slot: "C", YahooPlayerID: planKeeperID}}},
		{Date: planDay(12, 9)},
	}}
	best := planner.Plan{Value: 2.25, Starts: 3, GoalieStarts: 1, Totals: totals(0.75, 2.5, true),
		Moves: []planner.PlannedMove{{
			Day: planDay(12, 9), AddYahooPlayerID: planStreamerID, DropYahooPlayerID: planDroppedID, AddedStarts: 1,
			AddedTotals: totals(0.25, 2.5, true),
			DropCost:    planner.DropCost{Totals: totals(0, 0, false), CarryValue: 0.125},
		}},
		Days: []planner.PlanDay{
			{Date: planDay(12, 8), Value: 1.5, Assignments: []draft.SlotAssignment{{Slot: "C", YahooPlayerID: planKeeperID}}},
			{Date: planDay(12, 9), Value: 0.75, Assignments: []draft.SlotAssignment{{Slot: "G", YahooPlayerID: planStreamerID}}},
		}}
	return weekplan.Report{
		Season: weekPlanSeason, LeagueID: int(allowedLeagueID), TeamID: weekPlanTeamID, LeagueKey: allowedLeagueKey, Now: weekPlanNow,
		From: planDay(12, 8), To: planDay(12, 9), RosterDate: planDay(12, 7), SeasonAdds: 5, WeekAdds: 1,
		Budget:           planner.AddBudget{Remaining: 3, Limited: true, Unstated: []string{planner.RuleMaxWeeklyAdds}},
		Schedule:         planner.ScheduleCoverage{MissingClubs: []int64{30}, FetchedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)},
		ScheduledThrough: planDay(12, 7), RankingSnapshot: uuid.MustParse("00000000-0000-0000-0000-000000000002"),
		Projection: draftrank.ProjectionInfo{SnapshotID: uuid.MustParse("00000000-0000-0000-0000-000000000001"),
			ModelVersion: "nhl-baseline-v7", AsOf: time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC), DataThrough: planDay(4, 16)},
		MaxAdds: 2, CarryGames: 3.5, Candidates: 40, NotOffered: 9, Baseline: baseline,
		Plans: []weekplan.RankedPlan{{Rank: 1, Plan: best, Gain: 0.75, ProjectionNotes: []string{"Goalie Streamer: short history"},
			Deltas: []planner.CategoryDelta{
				{StatID: planStatGoals, Abbr: "G", Direction: draft.HigherIsBetter, Baseline: 0.5, Plan: 0.75, Delta: 0.25, Defined: true},
				{StatID: planStatGAA, Abbr: "GAA", Direction: draft.LowerIsBetter},
			}}},
		Assumptions: []string{"a fantasy day is a calendar day in America/Los_Angeles"},
		WeightNotes: []string{"category GAA has no spread"},
		Warnings:    []weekplan.Warning{{Code: weekplan.WarnRosterStale, Message: "roster from 2026-12-07"}},
		Players: map[int]weekplan.Player{
			planKeeperID:   {Name: "Center Keeper", Team: "TOR", EligiblePositions: []string{"C"}, Availability: planner.AvailableHealthy, Projected: true, OnRoster: true},
			planDroppedID:  {Name: "Hurt Winger", EligiblePositions: []string{"LW", "RW"}, Availability: planner.AvailableDayToDay, OnRoster: true},
			planStreamerID: {Name: "Goalie Streamer", Team: "MTL", EligiblePositions: []string{"G"}, Availability: planner.AvailableHealthy, Projected: true, Uncertainty: 0.375},
		},
	}
}

func TestWeekPlanTextOfRankedPlans(t *testing.T) {
	_, text, isError := callWeekPlan(t, &fakeWeekPlanner{report: plannedReport()},
		map[string]any{"league_id": allowedLeagueID, "team_id": weekPlanTeamID})

	require.False(t, isError)
	assert.Equal(t, `# league_id=1001 league_key=465.l.1001 season=2026 team_id=7 team=Streamers from=2026-12-08 to=2026-12-09 now=2026-12-08T17:00:00Z submits="nothing (recommendations only)" status=plans roster_date=2026-12-07 season_adds=5 week_adds=1 adds_remaining="at most 3" max_adds=2 carry_games=3.5 projection=00000000-0000-0000-0000-000000000001 projection_model=nhl-baseline-v7 projection_as_of=2026-09-28T00:00:00Z projection_data_through=2026-04-16 ranking_snapshot=00000000-0000-0000-0000-000000000002 schedule_fetched_at=2026-12-08T09:00:00Z clubs_without_schedule=1 imported_games_through=2026-12-07 candidates=40 not_offered=9
## warnings
- roster_stale: roster from 2026-12-07
## baseline (no move)
value 1.50, starts 2, goalie starts 0
totals: G 0.50, GAA n/a
lineups:
- 2026-12-08 (value 1.50): C Center Keeper
- 2026-12-09 (value 0.00): no start
## plan 1: 1 add(s), value 2.25 (gain +0.75 over the baseline)
moves:
- 2026-12-09 add Goalie Streamer [Yahoo 21; G; MTL; healthy; uncertainty 0.38] and drop Hurt Winger [Yahoo 12; LW/RW; day_to_day; no projection]: the add starts 1 (G 0.25, GAA 2.500); the drop gives up 0 start(s) (G 0.00, GAA n/a), window value 0.00, carry value 0.12
category deltas: G +0.25 (better), GAA n/a
value 2.25, starts 3, goalie starts 1
totals: G 0.75, GAA 2.500
lineups:
- 2026-12-08 (value 1.50): C Center Keeper
- 2026-12-09 (value 0.75): G Goalie Streamer
projection notes:
- Goalie Streamer: short history
## assumptions
- a fantasy day is a calendar day in America/Los_Angeles
- category GAA has no spread
## rule_issues
- none
`, text)
}

func TestWeekPlanTextWhenNoPlanBeatsTheBaseline(t *testing.T) {
	report := plannedReport()
	report.Plans, report.Warnings = nil, nil
	report.Budget = planner.AddBudget{}

	text := weekPlanText(report, weekPlanTeamName)

	assert.Contains(t, text, " status=baseline_best ")
	assert.Contains(t, text, " adds_remaining=unlimited ")
	assert.Contains(t, text, "## warnings\n- none\n## baseline (no move)\n")
	assert.NotContains(t, text, "## plan ")
}

func TestWeekPlanTextMarksDeltasByDirection(t *testing.T) {
	deltas := []planner.CategoryDelta{
		{Abbr: "G", Direction: draft.HigherIsBetter, Delta: -0.5, Defined: true},
		{StatID: planStatGAA, Abbr: "GAA", Direction: draft.LowerIsBetter, Delta: -0.0125, Defined: true},
		{StatID: planStatGAA, Abbr: "GAA", Direction: draft.LowerIsBetter, Delta: 0.25, Defined: true},
		{Abbr: "W", Direction: draft.HigherIsBetter, Defined: true},
	}

	assert.Equal(t, "G -0.50 (worse), GAA -0.013 (better), GAA +0.250 (worse), W 0.00", deltaLine(deltas))
}

func TestWeekPlanTextLeavesNoMarkerOnADeltaThatPrintsAsZero(t *testing.T) {
	deltas := []planner.CategoryDelta{
		{Abbr: "G", Direction: draft.HigherIsBetter, Delta: 0.004, Defined: true},
		{Abbr: "A", Direction: draft.HigherIsBetter, Delta: -0.004, Defined: true},
		{StatID: planStatGAA, Abbr: "GAA", Direction: draft.LowerIsBetter, Delta: -0.0004, Defined: true},
		{StatID: planStatGAA, Abbr: "GAA", Direction: draft.LowerIsBetter, Delta: 0.0005, Defined: true},
	}

	assert.Equal(t, "G 0.00, A 0.00, GAA 0.000, GAA +0.001 (worse)", deltaLine(deltas))
}

func TestWeekPlanTextOfAnAddWithoutADrop(t *testing.T) {
	report := plannedReport()
	report.Plans[0].Plan.Moves[0].DropYahooPlayerID = 0

	text := weekPlanText(report, weekPlanTeamName)

	assert.Contains(t, text, "moves:\n- 2026-12-09 add Goalie Streamer [Yahoo 21; G; MTL; healthy; uncertainty 0.38]: the add starts 1 (G 0.25, GAA 2.500)\ncategory deltas:")
}

func TestAddsRemainingOfAStatedBudget(t *testing.T) {
	assert.Equal(t, "2", addsRemaining(planner.AddBudget{Remaining: 2, Limited: true}))
}
