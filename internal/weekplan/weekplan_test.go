package weekplan

import (
	"math"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testLeagueKey = "465.l.1001"
	testLeagueID  = 1001
	statGoals     = 1
	// Yahoo IDs of the scenario: the rostered center and two free agents
	// worth half and a quarter of his per-game line.
	keeperID  = 101
	halfID    = 201
	quarterID = 202
	// NHL clubs of the scenario's players and their opponents.
	keeperClub     = 10
	halfClub       = 20
	quarterClub    = 30
	opponentOffset = 1
)

// pacific is the fantasy day's zone.
var pacific = mustZone("America/Los_Angeles")

func mustZone(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return zone
}

func day(month time.Month, d int) time.Time {
	return time.Date(2026, month, d, 0, 0, 0, 0, time.UTC)
}

// testRules is a goals-only category league with two center seats and no
// bench, so a second add needs a drop.
func testRules(settings map[string]string) draft.RulesSnapshot {
	if settings == nil {
		settings = map[string]string{"waiver_time": "0", "max_adds": "10", "max_weekly_adds": "4", "min_games_played": "0"}
	}
	return draft.RulesSnapshot{
		Source: draft.SourceYahooAPI, Hash: "rules-hash",
		Rules: draft.Rules{
			LeagueKey: testLeagueKey, LeagueID: testLeagueID, Season: 2026, ScoringType: "head",
			Categories: []draft.StatCategory{
				{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
			},
			RosterSlots: []draft.RosterSlot{{Position: "C", Count: 2, Starting: true}},
			Settings:    settings,
		},
	}
}

func testConstraints(t *testing.T) planner.Constraints {
	t.Helper()
	c := planner.ConstraintsFor(testRules(nil))
	require.NoError(t, c.Err())
	return c
}

func goals(perGame float64) projection.PlayerProjection {
	return projection.PlayerProjection{Kind: projection.PlayerKindSkater, Source: projection.SourceInternal,
		Values: map[projection.Stat]projection.Estimate{projection.StatGoals: {Mean: perGame * testSeasonGames}}}
}

// eveningGame is a club's game at 17:00 Pacific on a fantasy day.
func eveningGame(id int64, club int64, on time.Time) planner.Game {
	start := time.Date(on.Year(), on.Month(), on.Day(), 17, 0, 0, 0, pacific)
	return planner.Game{ID: id, HomeTeamID: club, AwayTeamID: club + opponentOffset, Day: on, Start: start, Playable: true}
}

func center(id int, club int64, slot string) planner.RosterPlayer {
	return planner.RosterPlayer{YahooPlayerID: id, EligiblePositions: []string{"C"}, Slot: slot,
		Availability: planner.AvailableHealthy, NHLTeamID: club}
}

// testSeasonGames is the club games the test projections spread over; not
// 82, so a planner fed a hard-coded regular season misvalues every player.
const testSeasonGames = 84

// scenarioCarry credits a tenth of a game beyond the window, so dropping
// the keeper costs more than dropping the half player.
const scenarioCarry = 0.1

// scenario: the keeper plays Monday, the half player Monday, the quarter
// player Tuesday. One add takes the half player; two take him Monday and
// swap him for the quarter player Tuesday.
func scenario(t *testing.T, budget planner.AddBudget, maxAdds int) planned {
	monday, tuesday := day(12, 7), day(12, 8)
	return planned{
		constraints: testConstraints(t), maxAdds: maxAdds,
		input: planner.OptimizeInput{
			Starts: planner.StartsInput{
				From: monday, To: tuesday, Now: time.Date(2026, 12, 7, 8, 0, 0, 0, pacific),
				Roster: []planner.RosterPlayer{center(keeperID, keeperClub, "C")},
				Games: []planner.Game{
					eveningGame(1, keeperClub, monday), eveningGame(2, halfClub, monday), eveningGame(3, quarterClub, tuesday),
				},
			},
			Budget: budget,
			Candidates: []planner.Candidate{
				{Player: center(halfID, halfClub, draft.SlotBench), AvailableFrom: monday},
				{Player: center(quarterID, quarterClub, draft.SlotBench), AvailableFrom: monday},
			},
			Projections: map[int]projection.PlayerProjection{keeperID: goals(1), halfID: goals(0.5), quarterID: goals(0.25)},
			SeasonGames: testSeasonGames,
			Weights:     map[int]float64{statGoals: 1},
			CarryGames:  scenarioCarry,
		},
	}
}

type moveSummary struct {
	Day       time.Time
	Add, Drop int
}

func summarize(plan planner.Plan) []moveSummary {
	var out []moveSummary
	for _, m := range plan.Moves {
		out = append(out, moveSummary{Day: m.Day, Add: m.AddYahooPlayerID, Drop: m.DropYahooPlayerID})
	}
	return out
}

func TestRankOrdersEachAddCountsBestPlanByValue(t *testing.T) {
	widest, plans, err := rank(scenario(t, planner.AddBudget{}, planner.MaxSearchAdds))

	require.NoError(t, err)
	assert.InDelta(t, 1.1, widest.Baseline.Value, 1e-9)
	require.Len(t, plans, 2, "three and four adds find no plan beyond the two candidates")
	assert.Equal(t, 1, plans[0].Rank)
	assert.Equal(t, []moveSummary{{Day: day(12, 7), Add: halfID}, {Day: day(12, 8), Add: quarterID, Drop: halfID}}, summarize(plans[0].Plan))
	assert.InDelta(t, 0.775, plans[0].Gain, 1e-9)
	assert.Equal(t, 2, plans[1].Rank)
	assert.Equal(t, []moveSummary{{Day: day(12, 7), Add: halfID}}, summarize(plans[1].Plan))
	assert.InDelta(t, 0.55, plans[1].Gain, 1e-9)
	require.Len(t, plans[1].Deltas, 1)
	assert.InDelta(t, 0.5, plans[1].Deltas[0].Delta, 1e-9)
}

func TestRankStopsAtTheAddBudget(t *testing.T) {
	widest, plans, err := rank(scenario(t, planner.AddBudget{Remaining: 1, Limited: true}, planner.MaxSearchAdds))

	require.NoError(t, err)
	require.Len(t, plans, 1)
	assert.Equal(t, []moveSummary{{Day: day(12, 7), Add: halfID}}, summarize(plans[0].Plan))
	assert.Equal(t, 1, widest.AddsAllowed, "the run that hit the budget is the widest")
}

func TestRankWithNoAddsGivesTheBaselineOnly(t *testing.T) {
	widest, plans, err := rank(scenario(t, planner.AddBudget{}, 0))

	require.NoError(t, err)
	assert.Empty(t, plans)
	assert.Empty(t, widest.Best.Moves)
	assert.Equal(t, 1, widest.Baseline.Starts)
}

func TestRankKeepsNoPlanThatDoesNotBeatTheBaseline(t *testing.T) {
	p := scenario(t, planner.AddBudget{}, planner.MaxSearchAdds)
	p.input.Projections[halfID], p.input.Projections[quarterID] = goals(0), goals(0)

	_, plans, err := rank(p)

	require.NoError(t, err)
	assert.Empty(t, plans)
}

func TestRankFailsOnAnInvalidWindow(t *testing.T) {
	p := scenario(t, planner.AddBudget{}, 1)
	p.input.Starts.From, p.input.Starts.To = day(12, 6), day(12, 7)

	_, _, err := rank(p)

	require.ErrorIs(t, err, planner.ErrInvalidWindow)
}

func TestWindowDefaults(t *testing.T) {
	c := testConstraints(t)
	tests := []struct {
		name     string
		req      Request
		from, to time.Time
	}{
		{"wednesday runs to sunday", Request{Now: time.Date(2026, 12, 9, 12, 0, 0, 0, pacific)}, day(12, 9), day(12, 13)},
		{"monday runs to sunday", Request{Now: time.Date(2026, 12, 7, 12, 0, 0, 0, pacific)}, day(12, 7), day(12, 13)},
		{"sunday is its own week's end", Request{Now: time.Date(2026, 12, 13, 12, 0, 0, 0, pacific)}, day(12, 13), day(12, 13)},
		{"the fantasy day is pacific", Request{Now: time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)}, day(12, 13), day(12, 13)},
		{"a given from sets the week", Request{Now: day(12, 9), From: day(12, 15)}, day(12, 15), day(12, 20)},
		{"a given to is kept", Request{Now: time.Date(2026, 12, 9, 12, 0, 0, 0, pacific), To: day(12, 10)}, day(12, 9), day(12, 10)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to := window(c, tt.req)
			assert.Equal(t, tt.from, from)
			assert.Equal(t, tt.to, to)
		})
	}
}

func TestValidateRejectsBadBounds(t *testing.T) {
	tests := []struct {
		name string
		req  Request
		want string
	}{
		{"negative adds", Request{MaxAdds: -1}, "invalid plan request: max adds -1 is outside 0..4"},
		{"adds above the search bound", Request{MaxAdds: planner.MaxSearchAdds + 1}, "invalid plan request: max adds 5 is outside 0..4"},
		{"negative carry", Request{CarryGames: -0.5}, "invalid plan request: carry games -0.5 is outside 0..82"},
		{"carry above a season", Request{CarryGames: MaxCarryGames + 1}, "invalid plan request: carry games 83 is outside 0..82"},
		{"carry not a number", Request{CarryGames: math.NaN()}, "invalid plan request: carry games NaN is outside 0..82"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validate(tt.req)
			require.ErrorIs(t, err, ErrInvalidRequest)
			assert.EqualError(t, err, tt.want)
		})
	}
	assert.NoError(t, validate(Request{MaxAdds: planner.MaxSearchAdds, CarryGames: MaxCarryGames}))
}

func TestProjectionsByYahooIDKeepOnlyPoolMatches(t *testing.T) {
	matched, unmatched := int64(8001), int64(8002)
	players := []projection.PlayerProjection{
		{PlayerKey: "a", PlayerID: &matched}, {PlayerKey: "b", PlayerID: &unmatched}, {PlayerKey: "c"},
	}

	got := projectionsByYahooID(players, map[int64]int{matched: keeperID})

	require.Len(t, got, 1)
	assert.Equal(t, "a", got[keeperID].PlayerKey)
}

func TestSplitIssues(t *testing.T) {
	blocking := planner.RuleIssue{Rule: planner.RuleScoringType, Blocking: true}
	other := planner.RuleIssue{Rule: planner.RuleMaxAdds}

	gotOther, gotBlocking := splitIssues([]planner.RuleIssue{other, blocking})

	assert.Equal(t, []planner.RuleIssue{other}, gotOther)
	assert.Equal(t, []planner.RuleIssue{blocking}, gotBlocking)
}
