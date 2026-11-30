package simulation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	resSeason = 20242025
	resAsOf   = "2024-11-15"
)

func ptr64(v int64) *int64 { return &v }

func strPtr(s string) *string { return &s }

func newTestResearcher(t *testing.T, q *researchQueriesFake) researcher {
	return researcher{q: q, season: resSeason, asOf: pgDate(t, resAsOf)}
}

// Every argument outside its bounds is rejected as an argument error
// before any query runs.
func TestResearchRejectsArgumentsBeforeAnyQuery(t *testing.T) {
	elevenIDs := []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	for _, tc := range []struct {
		name string
		act  researchAction
		want string
	}{
		{"short name", SearchPlayerArgs{Name: " mc "}, "name must be 3 to 50 characters (got 2)"},
		{"long name", SearchPlayerArgs{Name: strings.Repeat("a", 51)}, "name must be 3 to 50 characters (got 51)"},
		{"search limit high", SearchPlayerArgs{Name: "mcd", Limit: ptr64(11)}, "limit must be between 1 and 10 (got 11)"},
		{"search limit zero", SearchPlayerArgs{Name: "mcd", Limit: ptr64(0)}, "limit must be between 1 and 10 (got 0)"},
		{"log player", PlayerGameLogArgs{PlayerID: 0}, "player_id must be a positive NHL player ID (got 0)"},
		{"log games", PlayerGameLogArgs{PlayerID: 1, Games: ptr64(21)}, "games must be between 1 and 20 (got 21)"},
		{"stats none", PlayerStatsToDateArgs{}, "player_ids must list 1 to 10 players (got 0)"},
		{"stats eleven", PlayerStatsToDateArgs{PlayerIDs: elevenIDs}, "player_ids must list 1 to 10 players (got 11)"},
		{"stats negative", PlayerStatsToDateArgs{PlayerIDs: []int64{1, -5}}, "player_ids must be a positive NHL player ID (got -5)"},
		{"stats window", PlayerStatsToDateArgs{PlayerIDs: []int64{1}, RecentDays: ptr64(61)}, "recent_days must be between 1 and 60 (got 61)"},
		{"schedule past", TeamScheduleArgs{TeamID: 10, PastGames: ptr64(-1)}, "past_games must be between 0 and 15 (got -1)"},
		{"schedule next", TeamScheduleArgs{TeamID: 10, NextGames: ptr64(16)}, "next_games must be between 0 and 15 (got 16)"},
		{"fa position", FreeAgentsArgs{Position: "W"}, `position must be one of C, LW, RW, D, F, SKATER, G (got "W")`},
		{"fa goalie sort", FreeAgentsArgs{Position: "G", SortBy: strPtr("points")},
			`sort_by for position G must be one of games, wins, gaa, save_pct, goals_against (got "points")`},
		{"fa skater sort", FreeAgentsArgs{Position: "F", SortBy: strPtr("gaa")},
			`sort_by for position F must be one of points, goals, assists, ppp, sog, pim, plus_minus, games (got "gaa")`},
		{"fa window", FreeAgentsArgs{Position: "C", Window: strPtr("week")}, `window must be season or recent (got "week")`},
		{"fa name", FreeAgentsArgs{Position: "C", Name: strPtr(strings.Repeat("é", 51))}, "name must be at most 50 characters"},
		{"fa limit", FreeAgentsArgs{Position: "C", Limit: ptr64(26)}, "limit must be between 1 and 25 (got 26)"},
		{"fa offset", FreeAgentsArgs{Position: "C", Offset: ptr64(501)}, "offset must be between 0 and 500 (got 501)"},
		{"fa recent", FreeAgentsArgs{Position: "C", RecentDays: ptr64(0)}, "recent_days must be between 1 and 60 (got 0)"},
		{"prior seasons", PriorSeasonStatsArgs{PlayerID: 1, Seasons: ptr64(6)}, "seasons must be between 1 and 5 (got 6)"},
		{"prior player", PriorSeasonStatsArgs{PlayerID: -1}, "player_id must be a positive NHL player ID (got -1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := &researchQueriesFake{}
			r := newTestResearcher(t, q)
			r.freeAgents = func() []int64 { return nil }
			_, err := r.run(context.Background(), tc.act)
			require.EqualError(t, err, tc.want)
			assert.True(t, isResearchArgError(err))
			assert.Empty(t, q.calls, "no query before the arguments are valid")
		})
	}
}

// Unknown players and teams are argument errors too, found by a lookup.
func TestResearchRejectsUnknownPlayersAndTeams(t *testing.T) {
	q := &researchQueriesFake{abbrevs: []sqlcdb.ListSimResearchTeamAbbrevsRow{{TeamID: 10, Abbrev: "EDM"}}}
	r := newTestResearcher(t, q)
	for _, tc := range []struct {
		act  researchAction
		want string
	}{
		{PlayerGameLogArgs{PlayerID: 42}, "unknown player_id 42"},
		{PlayerStatsToDateArgs{PlayerIDs: []int64{42}}, "unknown player_id 42"},
		{PriorSeasonStatsArgs{PlayerID: 42}, "unknown player_id 42"},
		{TeamScheduleArgs{TeamID: 99}, "team_id 99 is no team of this season"},
	} {
		_, err := r.run(context.Background(), tc.act)
		require.EqualError(t, err, tc.want)
		assert.True(t, isResearchArgError(err))
	}
	_, err := r.run(context.Background(), FreeAgentsArgs{Position: "C"})
	require.EqualError(t, err, "free_agents is not available in this phase", "a draft researcher has no free agents")
}

// Each query gets the turn's sim date as its horizon and the replayed
// season; the searched name is normalized and its LIKE wildcards escaped.
func TestResearchQueriesUseTheTurnHorizon(t *testing.T) {
	q := &researchQueriesFake{players: []sqlcdb.Player{researchPlayer(8478402, "Connor", "McDavid", sqlcdb.PlayerPositionC)}}
	r := newTestResearcher(t, q)
	ctx := context.Background()
	asOf := pgDate(t, resAsOf)

	_, err := r.run(ctx, SearchPlayerArgs{Name: "O_Réi%"})
	require.NoError(t, err)
	assert.Equal(t, []sqlcdb.CountSimResearchPlayerNameMatchesParams{{
		Pattern: `%o\_rei\%%`, BeforeDate: asOf,
	}}, q.countParams)
	assert.Equal(t, []sqlcdb.SearchSimResearchPlayersParams{{
		Pattern: `%o\_rei\%%`, BeforeDate: asOf, MaxRows: defaultSearchRows,
	}}, q.searchParams)

	_, err = r.run(ctx, PlayerGameLogArgs{PlayerID: 8478402, Games: ptr64(3)})
	require.NoError(t, err)
	assert.Equal(t, []sqlcdb.ListSimResearchSkaterGameLogParams{{
		PlayerID: 8478402, Season: resSeason, BeforeDate: asOf, MaxRows: 3,
	}}, q.logParams)

	_, err = r.run(ctx, PlayerStatsToDateArgs{PlayerIDs: []int64{8478402}, RecentDays: ptr64(7)})
	require.NoError(t, err)
	assert.Equal(t, []sqlcdb.ListSimResearchSkaterTotalsParams{{
		PlayerIds: []int64{8478402}, Season: resSeason, BeforeDate: asOf, RecentFrom: pgDate(t, "2024-11-08"),
	}}, q.totalsParams)

	_, err = r.run(ctx, PriorSeasonStatsArgs{PlayerID: 8478402, Seasons: ptr64(2)})
	require.NoError(t, err)
	assert.Equal(t, []sqlcdb.ListSimResearchSkaterSeasonsParams{{
		PlayerID: 8478402, Season: resSeason, MinSeason: 20222023, BeforeDate: asOf,
	}}, q.seasonParams)
}

// A failed query is not an argument error.
func TestResearchQueryFailureIsNotAnArgumentError(t *testing.T) {
	q := &researchQueriesFake{err: errResearchDown}
	_, err := newTestResearcher(t, q).run(context.Background(), StandingsAsOfArgs{})
	require.ErrorIs(t, err, errResearchDown)
	assert.False(t, isResearchArgError(err))
}

// capRows drops rows from the end until the JSON fits
// MaxResearchResultBytes, and says how many it dropped. Each row below
// encodes to 992 bytes plus a comma: 8 rows and the header take 7971
// bytes, 9 rows 8964.
func TestCapRowsDropsRowsUntilTheResultFits(t *testing.T) {
	const rowChars = 990
	rows := make([]string, 10)
	for i := range rows {
		rows[i] = strings.Repeat("x", rowChars)
	}
	build := func(kept []string, omitted int) any {
		return struct {
			Rows    []string `json:"rows"`
			Omitted int      `json:"omitted_rows,omitempty"`
		}{kept, omitted}
	}
	got, err := capRows(rows, build)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(got), MaxResearchResultBytes)
	var decoded struct {
		Rows    []string `json:"rows"`
		Omitted int      `json:"omitted_rows"`
	}
	require.NoError(t, json.Unmarshal([]byte(got), &decoded))
	assert.Len(t, decoded.Rows, 8)
	assert.Equal(t, 2, decoded.Omitted)

	small, err := capRows(rows[:2], build)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(small), &decoded))
	assert.Len(t, decoded.Rows, 2)
	assert.NotContains(t, small, "omitted_rows", "nothing dropped, nothing said")
}

// team_schedule scores played games from the team's side and shows only
// the date and opponent of upcoming ones.
func TestTeamScheduleResult(t *testing.T) {
	q := &researchQueriesFake{
		abbrevs: []sqlcdb.ListSimResearchTeamAbbrevsRow{{TeamID: 10, Abbrev: "EDM"}, {TeamID: 20, Abbrev: "CGY"}},
		pastGames: []sqlcdb.ListSimResearchTeamPastGamesRow{
			{GameDate: pgDate(t, "2024-11-14"), HomeTeamID: 20, AwayTeamID: 10, HomeTeamScore: 3, AwayTeamScore: 2, PeriodType: sqlcdb.PeriodTypeOT},
			{GameDate: pgDate(t, "2024-11-12"), HomeTeamID: 10, AwayTeamID: 30, HomeTeamScore: 5, AwayTeamScore: 1, PeriodType: sqlcdb.PeriodTypeREG},
		},
		upcoming: []sqlcdb.ListSimResearchTeamUpcomingGamesRow{{GameDate: pgDate(t, resAsOf), HomeTeamID: 10, AwayTeamID: 20}},
	}
	got, err := newTestResearcher(t, q).run(context.Background(), TeamScheduleArgs{TeamID: 10})
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"as_of": "games before 2024-11-15", "team_id": 10, "team": "EDM",
		"played": [
			{"date": "2024-11-14", "opponent": "CGY", "home": false, "result": "L", "score": "2-3", "ended": "OT"},
			{"date": "2024-11-12", "opponent": "team 30", "home": true, "result": "W", "score": "5-1", "ended": "REG"}
		],
		"scheduled": [{"date": "2024-11-15", "opponent": "CGY", "home": true}]
	}`, got)
}

// standings_as_of names the snapshot it read; games played add up.
func TestStandingsAsOfResult(t *testing.T) {
	q := &researchQueriesFake{standings: []sqlcdb.ListSimResearchStandingsRow{{
		Date: pgDate(t, "2024-11-14"), TeamID: 10, TeamAbbrev: "EDM", Wins: 9, Losses: 6, OtLosses: 2, Points: 20,
		DivisionAbbrev: "P", ConferenceAbbrev: pgtype.Text{String: "W", Valid: true},
	}}}
	got, err := newTestResearcher(t, q).run(context.Background(), StandingsAsOfArgs{})
	require.NoError(t, err)
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "standings_after": "2024-11-14", "teams": [
		{"team_id": 10, "team": "EDM", "gp": 17, "w": 9, "l": 6, "otl": 2, "pts": 20, "division": "P", "conference": "W"}]}`, got)

	empty, err := newTestResearcher(t, &researchQueriesFake{}).run(context.Background(), StandingsAsOfArgs{})
	require.NoError(t, err)
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "teams": []}`, empty)
}

type faResult struct {
	TotalMatches int `json:"total_matches"`
	Players      []struct {
		ID int64 `json:"id"`
	} `json:"players"`
	SortBy string `json:"sort_by"`
	Window string `json:"window"`
}

func runFreeAgents(t *testing.T, r researcher, a FreeAgentsArgs) ([]int64, faResult) {
	t.Helper()
	got, err := r.run(context.Background(), a)
	require.NoError(t, err)
	var res faResult
	require.NoError(t, json.Unmarshal([]byte(got), &res))
	ids := make([]int64, len(res.Players))
	for i, p := range res.Players {
		ids[i] = p.ID
	}
	return ids, res
}

// free_agents keeps the free agents of the position (forwards for F,
// never an F-position player), filters by name, sorts by the key in the
// window with ties by ID, and pages.
func TestFreeAgentsFiltersSortsAndPages(t *testing.T) {
	q := &researchQueriesFake{
		players: []sqlcdb.Player{
			researchPlayer(1, "Anna", "Centre", sqlcdb.PlayerPositionC),
			researchPlayer(2, "Lou", "Wing", sqlcdb.PlayerPositionLW),
			researchPlayer(3, "Dee", "Fence", sqlcdb.PlayerPositionD),
			researchPlayer(5, "Zed", "Smith", sqlcdb.PlayerPositionC),
			researchPlayer(6, "Eff", "Only", sqlcdb.PlayerPositionF),
			researchPlayer(9, "Tie", "Centre", sqlcdb.PlayerPositionRW),
		},
		skaterTotals: []sqlcdb.ListSimResearchSkaterTotalsRow{
			{PlayerID: 1, Games: 10, Goals: 4, Assists: 6, RecentGames: 2, RecentGoals: 3},
			{PlayerID: 2, Games: 10, Goals: 8, Assists: 4, RecentGames: 2},
			{PlayerID: 3, Games: 10, Goals: 10, Assists: 10},
			{PlayerID: 9, Games: 10, Goals: 5, Assists: 5},
		},
	}
	r := newTestResearcher(t, q)
	r.freeAgents = func() []int64 { return []int64{1, 2, 3, 5, 6, 9} }

	ids, res := runFreeAgents(t, r, FreeAgentsArgs{Position: positionFilterForward})
	assert.Equal(t, []int64{2, 1, 9, 5}, ids, "points desc, ties by ID, no D, no F-position player")
	assert.Equal(t, 4, res.TotalMatches)
	assert.Equal(t, sortPoints, res.SortBy)
	assert.Equal(t, windowSeason, res.Window)

	ids, res = runFreeAgents(t, r, FreeAgentsArgs{Position: positionFilterForward, Limit: ptr64(2), Offset: ptr64(1)})
	assert.Equal(t, []int64{1, 9}, ids)
	assert.Equal(t, 4, res.TotalMatches)

	ids, _ = runFreeAgents(t, r, FreeAgentsArgs{Position: positionFilterForward, Offset: ptr64(500)})
	assert.Empty(t, ids)

	ids, _ = runFreeAgents(t, r, FreeAgentsArgs{Position: positionFilterSkater, SortBy: strPtr(sortGoals), Window: strPtr(windowRecent)})
	assert.Equal(t, []int64{1, 2, 3, 5, 9}, ids, "recent goals desc, then ID")

	ids, res = runFreeAgents(t, r, FreeAgentsArgs{Position: "C", Name: strPtr("CENTRE")})
	assert.Equal(t, []int64{1}, ids, "name filter is case-insensitive and keeps the position")
	assert.Equal(t, 1, res.TotalMatches)
}

// Goalie sorts: lower GAA first, goalies without a game in the window
// last whatever their zero GAA.
func TestFreeAgentGoaliesSortUnplayedLast(t *testing.T) {
	q := &researchQueriesFake{
		players: []sqlcdb.Player{
			researchPlayer(4, "Slow", "Goalie", sqlcdb.PlayerPositionG),
			researchPlayer(7, "Hot", "Goalie", sqlcdb.PlayerPositionG),
			researchPlayer(8, "Idle", "Goalie", sqlcdb.PlayerPositionG),
		},
		goalieTotals: []sqlcdb.ListSimResearchGoalieTotalsRow{
			{PlayerID: 4, Games: 2, Wins: 2, GoalsAgainst: 5, TOISeconds: 7200},
			{PlayerID: 7, Games: 1, Wins: 1, GoalsAgainst: 1, TOISeconds: 3600},
		},
	}
	r := newTestResearcher(t, q)
	r.freeAgents = func() []int64 { return []int64{4, 7, 8} }

	ids, _ := runFreeAgents(t, r, FreeAgentsArgs{Position: "G", SortBy: strPtr(sortGAA)})
	assert.Equal(t, []int64{7, 4, 8}, ids)
	ids, res := runFreeAgents(t, r, FreeAgentsArgs{Position: "G"})
	assert.Equal(t, []int64{4, 7, 8}, ids, "wins desc by default")
	assert.Equal(t, sortWins, res.SortBy)
}

// Without research the budget enforces nothing beyond the round cap;
// with it, actions fit in the phase's rounds and research calls in their
// own budget.
func TestTurnBudget(t *testing.T) {
	round := 0
	off := newTurnBudget(false, 2, func() int { return round })
	assert.Equal(t, 2, off.roundCap())
	for round = 0; round < 5; round++ {
		require.NoError(t, off.admitAction())
	}

	round = 0
	on := newTurnBudget(true, 2, func() int { return round })
	assert.Equal(t, 2+MaxResearchCallsPerTurn, on.roundCap())
	require.NoError(t, on.admitAction())
	require.NoError(t, on.admitAction(), "a second action in the same round")
	round = 3 // research-only rounds in between take no action round
	require.NoError(t, on.admitAction())
	round = 4
	require.EqualError(t, on.admitAction(), "action round budget used: actions are accepted in at most 2 rounds of a turn")

	for i := 0; i < MaxResearchCallsPerTurn; i++ {
		require.NoError(t, on.admitResearch())
	}
	require.EqualError(t, on.admitResearch(), "research budget used: at most 8 research calls per turn; act or reply now")
}

// A research call's outcome: accepted with its result, rejected for its
// arguments or the spent budget, unhandled for a failed query.
func TestResearchTurnOutcomes(t *testing.T) {
	q := &researchQueriesFake{}
	budget := newTurnBudget(true, MaxDailyToolRounds, func() int { return 0 })
	turn := newResearchTurn(true, newTestResearcher(t, q), budget, AgentConfig{Provider: "anthropic", Model: "m"})

	var ok ToolCallCapture
	got := turn.execute(context.Background(), StandingsAsOfArgs{}, &ok)
	assert.Equal(t, `{"as_of":"games before 2024-11-15","teams":[]}`, got)
	assert.Equal(t, ToolCallOutcomeAccepted, ok.Outcome)
	assert.Equal(t, got, ok.Result)

	var bad ToolCallCapture
	got = turn.execute(context.Background(), PlayerGameLogArgs{PlayerID: 0}, &bad)
	assert.Equal(t, "error: player_id must be a positive NHL player ID (got 0)", got)
	assert.Equal(t, ToolCallOutcomeValidationRejected, bad.Outcome)
	assert.Equal(t, "player_id must be a positive NHL player ID (got 0)", bad.FailureReason)

	q.err = errResearchDown
	var failed ToolCallCapture
	got = turn.execute(context.Background(), StandingsAsOfArgs{}, &failed)
	assert.Equal(t, researchQueryFailed, got, "the database error never reaches the model")
	assert.Equal(t, researchQueryFailed, failed.Result)
	assert.Equal(t, researchFailureKind, failed.FailureReason, "nor the stored failure reason the turn feed serves")
	assert.Equal(t, ToolCallOutcomeUnhandled, failed.Outcome)

	for budget.researchCalls < MaxResearchCallsPerTurn {
		turn.execute(context.Background(), StandingsAsOfArgs{}, &ToolCallCapture{})
	}
	q.err = nil
	var spent ToolCallCapture
	got = turn.execute(context.Background(), StandingsAsOfArgs{}, &spent)
	assert.Equal(t, "error: research budget used: at most 8 research calls per turn; act or reply now", got)
	assert.Equal(t, ToolCallOutcomeValidationRejected, spent.Outcome)
	assert.Nil(t, newResearchTurn(false, researcher{}, budget, AgentConfig{}), "no research runner without the pool flag")
}

// Availability as a daily turn sees it, from its working state.
func TestDailyResearcherAvailability(t *testing.T) {
	in := ManageRosterInput{
		Roster:        RosterState{Placements: map[int64]RosterSlot{1: SlotBN}},
		FreeAgents:    []int64{3, 2},
		OnWaivers:     []int64{4, 5},
		PendingClaims: []int64{5},
	}
	work := newDailyWorkingState(in)
	r := dailyResearcher(nil, in, work)
	assert.Equal(t, []int64{2, 3}, r.freeAgents())
	for id, want := range map[int64]string{
		1: availabilityYours, 2: availabilityFreeAgent, 4: availabilityOnWaivers,
		5: availabilityPendingClaim, 9: availabilityUnavailable,
	} {
		assert.Equal(t, want, r.availability(id), "player %d", id)
	}
	applyAddToWorkingState(work, AddPlayerArgs{PlayerID: 2})
	assert.Equal(t, []int64{3}, r.freeAgents(), "a player added this turn is no free agent")
	assert.Equal(t, availabilityYours, r.availability(2))

	d := draftResearcher(nil, DraftPickInput{}, map[int64]struct{}{7: {}})
	assert.Nil(t, d.freeAgents)
	assert.Equal(t, availabilityAvailable, d.availability(7))
	assert.Equal(t, availabilityUnavailable, d.availability(8))
}

// A name matching more players than the search ranks is refused as an
// argument error before the search query, never truncated; at the limit
// the search runs.
func TestSearchPlayerRefusesAVagueName(t *testing.T) {
	q := &researchQueriesFake{nameMatches: searchMaxNameMatches + 1}
	_, err := newTestResearcher(t, q).run(context.Background(), SearchPlayerArgs{Name: "son"})
	require.EqualError(t, err, `name "son" matches 1001 players, more than 1000: give more of the name`)
	assert.True(t, isResearchArgError(err))
	assert.Equal(t, []string{"count_name_matches"}, q.calls)

	q = &researchQueriesFake{nameMatches: searchMaxNameMatches}
	_, err = newTestResearcher(t, q).run(context.Background(), SearchPlayerArgs{Name: "son"})
	require.NoError(t, err)
	assert.Equal(t, []string{"count_name_matches", "search", "abbrevs"}, q.calls)
}

// toiPerGame renders the per-game average as m:ss, seconds zero-padded.
func TestToiPerGame(t *testing.T) {
	for _, tc := range []struct {
		total int64
		games int32
		want  string
	}{
		{125, 1, "2:05"},
		{59, 1, "0:59"},
		{3600, 2, "30:00"},
		{2584, 2, "21:32"},
		{100, 0, "0:00"},
	} {
		assert.Equal(t, tc.want, toiPerGame(tc.total, tc.games), "%d s over %d games", tc.total, tc.games)
	}
}

// Spent research withholds the research tools from the request, the cache
// boundary moving to the last tool left; before that, and outside a
// research pool, the request goes through untouched.
func TestResearchGate(t *testing.T) {
	tools := withResearchTools(DailyTools(), true)
	llmc := &scriptedLLMClient{t: t}
	on := newTurnBudget(true, MaxDailyToolRounds, func() int { return 0 })
	gate := withResearchGate(llmc, on)
	_, err := gate.Complete(context.Background(), &llm.Request{Tools: tools})
	require.NoError(t, err)
	for on.admitResearch() == nil {
	}
	req := &llm.Request{Tools: tools}
	_, err = gate.Complete(context.Background(), req)
	require.NoError(t, err)

	require.Len(t, llmc.toolNames, 2)
	assert.Equal(t, toolNames(tools), llmc.toolNames[0])
	assert.Equal(t, toolNames(DailyTools()), llmc.toolNames[1])
	assert.Equal(t, tools, req.Tools, "the caller's request is not modified")
	gated := withoutResearchTools(tools)
	assertOnlyLastCacheable(t, gated)
	assert.Equal(t, toolNames(DailyTools()), toolNames(gated))

	off := newTurnBudget(false, MaxDailyToolRounds, func() int { return 0 })
	assert.Same(t, llmc, withResearchGate(llmc, off), "no gate without research")
}
