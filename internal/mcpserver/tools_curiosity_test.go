package mcpserver

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/curiosity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// curiosityCall calls one curiosity tool over reader.
func curiosityCall(t *testing.T, reader CuriosityReader, name string, args map[string]any) (*mcp.CallToolResult, string) {
	t.Helper()
	srv := server.NewMCPServer("test", serverVersion)
	registerCuriosityTools(srv, reader)
	tool := srv.GetTool(name)
	require.NotNil(t, tool, name)
	result := callTool(t, tool.Handler, args)
	return result, resultText(t, result)
}

// scopeArgs are the scope of most calls below, plus extra.
func scopeArgs(extra map[string]any) map[string]any {
	args := map[string]any{"from_season": float64(19171918), "to_season": float64(20252026)}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func TestCuriosityComebacksMapArgumentsAndRender(t *testing.T) {
	reader := &fakeCuriosityReader{comebacks: curiosity.ComebackAnswer{
		Version: curiosity.ComebacksVersion,
		Coverage: curiosity.Coverage{Cutoff: day("2026-04-16"), FinalGames: 100, EligibleGames: 96,
			Excluded:           []curiosity.Exclusion{{Reason: curiosity.ExcludedGoalsIncomplete, Games: 3}, {Reason: curiosity.ExcludedNoPlayByPlay, Games: 1}},
			UnsupportedSeasons: []int{19171918}},
		Comebacks: []curiosity.Comeback{{Rank: 1, GameID: 2009020050, Date: day("2009-10-12"), Season: 20092010,
			TeamID: 16, Team: "CHI", OpponentID: 20, Opponent: "CGY", Deficit: 5, DeficitPeriod: 1, DeficitClock: "12:30",
			Result: curiosity.ResultWin, Decision: curiosity.DecisionOvertime, TeamScore: 6, OpponentScore: 5}},
		Page: curiosity.Page{Total: 1},
	}}
	_, text := curiosityCall(t, reader, comebacksToolName, scopeArgs(map[string]any{
		"game_type": " Playoffs ", "min_deficit": float64(3), "entering_period": float64(3), "outcome": "POINT",
		"team_id": float64(16),
	}))

	require.Len(t, reader.queries, 1)
	assert.Equal(t, curiosity.ComebackQuery{
		Scope:      curiosity.Scope{GameType: curiosity.Playoffs, FromSeason: 19171918, ToSeason: 20252026},
		MinDeficit: 3, EnteringPeriod: 3, Outcome: curiosity.ComebackPoint, TeamID: 16, Limit: curiosityDefaultLimit,
	}, reader.queries[0])
	assert.Equal(t, "# family=comebacks version=comebacks-v1 game_type=playoffs from_season=19171918 to_season=20252026 "+
		"min_deficit=3 outcome=point entering_period=3 cutoff=2026-04-16 final_games=100 eligible_games=96 "+
		"excluded=goals_incomplete:3,no_play_by_play:1 unsupported_seasons=19171918 "+
		"total=1 offset=0 listed=1 more_at_last_rank=0\n"+
		"# "+comebacksDefinition+"\n"+
		"# comebacks\n"+
		"rank,game_id,date,season,team_id,team,opponent_id,opponent,deficit,deficit_period,deficit_clock,result,decision,score\n"+
		"1,2009020050,2009-10-12,20092010,16,CHI,20,CGY,5,1,12:30,win,OT,6-5\n", text)
}

func TestCuriosityComebacksHeaderStatesTheDefaultOutcome(t *testing.T) {
	reader := &fakeCuriosityReader{}
	_, text := curiosityCall(t, reader, comebacksToolName, scopeArgs(map[string]any{"min_deficit": float64(2)}))
	assert.Equal(t, curiosity.ComebackOutcome(""), reader.queries[0].(curiosity.ComebackQuery).Outcome,
		"the store applies the default")
	assert.Contains(t, text, " min_deficit=2 outcome=win cutoff=")
}

// rankedComebacks are n (at least 3) comebacks ranked 1, 2, 2, 4, ...
// (results 2 and 3 tie), in the store's order.
func rankedComebacks(n int) []curiosity.Comeback {
	cs := make([]curiosity.Comeback, n)
	for i := range cs {
		cs[i] = curiosity.Comeback{Rank: i + 1, GameID: int64(1000 + i), Deficit: n - i}
	}
	cs[2].Rank = cs[1].Rank
	return cs
}

// TestCuriosityPagesWindowTheStoreRanking: the store ranks offset+limit
// results and the tool lists the last limit of them, ranks and tie count
// unchanged, with the next offset.
func TestCuriosityPagesWindowTheStoreRanking(t *testing.T) {
	reader := &fakeCuriosityReader{comebacks: curiosity.ComebackAnswer{
		Comebacks: rankedComebacks(4), Page: curiosity.Page{Total: 9, MoreAtLastRank: 2},
	}}
	_, text := curiosityCall(t, reader, comebacksToolName, scopeArgs(map[string]any{
		"min_deficit": float64(1), "limit": float64(3), "offset": float64(1),
	}))

	require.Len(t, reader.queries, 1)
	assert.Equal(t, 4, reader.queries[0].(curiosity.ComebackQuery).Limit, "offset + limit")
	lines := strings.Split(text, "\n")
	assert.Contains(t, lines[0], " total=9 offset=1 listed=3 more_at_last_rank=2 next_offset=4")
	assert.Equal(t, []string{"2,1001", "2,1002", "4,1003"}, firstTwoColumns(lines[4:7]))
}

func firstTwoColumns(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		fields := strings.Split(l, ",")
		out[i] = fields[0] + "," + fields[1]
	}
	return out
}

func TestCuriosityPageBeyondTheStoreListsNothing(t *testing.T) {
	reader := &fakeCuriosityReader{comebacks: curiosity.ComebackAnswer{
		Comebacks: rankedComebacks(3), Page: curiosity.Page{Total: 3},
	}}
	_, text := curiosityCall(t, reader, comebacksToolName, scopeArgs(map[string]any{
		"min_deficit": float64(1), "offset": float64(10),
	}))
	assert.Contains(t, text, " total=3 offset=10 listed=0 more_at_last_rank=0\n")
	assert.True(t, strings.HasSuffix(text, "# comebacks\nno results\n"), text)
}

func TestCuriosityPageStopsAtTheListableMaximum(t *testing.T) {
	reader := &fakeCuriosityReader{comebacks: curiosity.ComebackAnswer{
		Comebacks: rankedComebacks(curiosity.MaxLimit), Page: curiosity.Page{Total: 900},
	}}
	_, text := curiosityCall(t, reader, comebacksToolName, scopeArgs(map[string]any{
		"min_deficit": float64(1), "offset": float64(curiosity.MaxLimit - curiosityMaxPageLimit),
		"limit": float64(curiosityMaxPageLimit),
	}))
	assert.Contains(t, text, " total=900 offset=400 listed=100 more_at_last_rank=0 max_listable=500\n")
	assert.NotContains(t, text, "next_offset")
}

func TestCuriosityQueryLimitsAreRefusedBeforeTheStore(t *testing.T) {
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"limit above the page maximum", map[string]any{"limit": float64(curiosityMaxPageLimit + 1)},
			"invalid limit 101: want an integer from 1 to 100"},
		{"zero limit", map[string]any{"limit": float64(0)}, "invalid limit 0: want an integer from 1 to 100"},
		{"offset at the store maximum", map[string]any{"offset": float64(curiosity.MaxLimit)},
			"invalid offset 500: want an integer from 0 to 499"},
		{"window past the store maximum", map[string]any{"offset": float64(450), "limit": float64(60)},
			"offset 450 + limit 60 is above 500: only the first 500 results can be listed, narrow the filters instead"},
		{"reversed seasons", map[string]any{"from_season": float64(20252026), "to_season": float64(20242025)},
			"invalid curiosity query: season range 20252026-20242025 is reversed"},
		{"malformed season", map[string]any{"to_season": float64(20242026)},
			"invalid curiosity query: season 20242026 is not a season ID such as 20242025"},
		{"unknown game type", map[string]any{"game_type": "preseason"},
			`unknown game_type "preseason"; accepted: regular_season, playoffs`},
		{"deficit above the maximum", map[string]any{"min_deficit": float64(curiosity.MaxComebackDeficit + 1)},
			"invalid min_deficit 11: want an integer from 1 to 10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &fakeCuriosityReader{}
			args := scopeArgs(map[string]any{"min_deficit": float64(1)})
			for k, v := range tt.args {
				args[k] = v
			}
			result, text := curiosityCall(t, reader, comebacksToolName, args)
			assert.True(t, result.IsError)
			assert.Equal(t, tt.want, text)
			assert.Empty(t, reader.queries)
		})
	}
}

// TestCuriosityRefusesUnsupportedFamiliesAndValues goes through the real
// store's validation, which refuses before reading the database (a nil
// pool here): families left out of the engine and unknown values.
func TestCuriosityRefusesUnsupportedFamiliesAndValues(t *testing.T) {
	store := curiosity.NewPGStore(nil)
	tests := []struct {
		name, tool string
		args       map[string]any
		want       string
	}{
		{"goalie win streaks", playerStreaksToolName, scopeArgs(map[string]any{"kind": "goalie_wins"}),
			`invalid curiosity query: streak kind "goalie_wins" is not points, goals or assists`},
		{"team shutout streaks", teamStreaksToolName, scopeArgs(map[string]any{"kind": "shutouts"}),
			`invalid curiosity query: team streak kind "shutouts" is not wins, points, regulation_losses or winless`},
		{"missing kind", teamStreaksToolName, scopeArgs(nil),
			`invalid curiosity query: team streak kind "" is not wins, points, regulation_losses or winless`},
		{"comeback loss", comebacksToolName, scopeArgs(map[string]any{"min_deficit": float64(2), "outcome": "loss"}),
			`invalid curiosity query: outcome "loss" is not "win" or "point"`},
		{"entering the first period", comebacksToolName, scopeArgs(map[string]any{"min_deficit": float64(2), "entering_period": float64(1)}),
			"invalid curiosity query: entering period 1 is outside 2-4"},
		{"fights stat", statLinesToolName, scopeArgs(map[string]any{"conditions": []any{"fights>=1"}}),
			"invalid curiosity query: unknown stat \"fights\""},
		{"too many conditions", statLinesToolName, scopeArgs(map[string]any{
			"conditions": []any{"goals>=1", "assists>=1", "points>=1", "hits>=1", "shots_on_goal>=1"}}),
			"invalid curiosity query: a stat line needs 1-4 conditions"},
		{"skater decision", statLinesToolName, scopeArgs(map[string]any{"conditions": []any{"goals>=1"}, "decision": "w"}),
			"invalid curiosity query: a decision applies to goalie stats only"},
		{"hat tricks as a milestone", milestonesToolName, map[string]any{"stat": "hat_tricks", "value": float64(10)},
			`invalid curiosity query: unknown milestone stat "hat_tricks"`},
		{"off-step milestone", milestonesToolName, map[string]any{"stat": "goals", "value": float64(150)},
			"invalid curiosity query: goals milestones are multiples of 100 up to 4000, not 150"},
		{"milestone order", milestonesToolName, map[string]any{"stat": "goals", "value": float64(100), "order": "latest"},
			`invalid curiosity query: order "latest" is not earliest, fastest, youngest or oldest`},
		{"player milestone stat", playerMilestonesToolName, map[string]any{"stat": "plus_minus", "player_id": float64(8471214)},
			`invalid curiosity query: unknown milestone stat "plus_minus"`},
		{"margin above the step", upcomingMilestonesToolName, map[string]any{"stat": "goalie_shutouts", "margin": float64(11)},
			"invalid curiosity query: margin 11 is outside 1-10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, text := curiosityCall(t, store, tt.tool, tt.args)
			assert.True(t, result.IsError)
			assert.True(t, strings.HasPrefix(text, tt.want), "got %q", text)
		})
	}
}

func TestCuriosityStoreErrorIsAToolError(t *testing.T) {
	reader := &fakeCuriosityReader{err: errors.New("read comebacks: connection refused")}
	result, text := curiosityCall(t, reader, comebacksToolName, scopeArgs(map[string]any{"min_deficit": float64(2)}))
	assert.True(t, result.IsError)
	assert.Equal(t, "read comebacks: connection refused", text)
}

func TestCuriosityPlayerStreaksReportStaleAndUnbuiltSeasons(t *testing.T) {
	reader := &fakeCuriosityReader{playerStreaks: curiosity.PlayerStreakAnswer{
		Version:  curiosity.StreaksVersion,
		Coverage: curiosity.Coverage{Cutoff: day("2025-12-01"), FinalGames: 50, EligibleGames: 50},
		Unbuilt:  []int{20212022, 20222023},
		Stale:    []int{20242025},
		Streaks: []curiosity.PlayerStreak{{Rank: 1, Season: 20242025, Kind: curiosity.StreakPoints, PlayerID: 8478402,
			Name: "Connor McDavid", Position: "C", StartGameID: 2024020010, EndGameID: 2024020200,
			StartDate: day("2024-10-12"), EndDate: day("2024-12-01"), Games: 20, StatTotal: 41,
			TeamIDs: []int64{22, 10}, Censored: false, Active: true}},
		Page:        curiosity.Page{Total: 1},
		OpenLeftOut: 4,
	}}
	_, text := curiosityCall(t, reader, playerStreaksToolName, scopeArgs(map[string]any{
		"kind": "Points", "position": " c ", "player_id": float64(8478402), "include_open": true, "team_id": float64(22),
	}))

	require.Len(t, reader.queries, 1)
	assert.Equal(t, curiosity.PlayerStreakQuery{
		Scope: curiosity.Scope{GameType: curiosity.RegularSeason, FromSeason: 19171918, ToSeason: 20252026},
		Kind:  curiosity.StreakPoints, PlayerID: 8478402, Position: "C", TeamID: 22, IncludeOpen: true,
		Limit: curiosityDefaultLimit,
	}, reader.queries[0])
	assert.Equal(t, "# family=player_streaks version=streaks-v1 game_type=regular_season from_season=19171918 "+
		"to_season=20252026 kind=points cutoff=2025-12-01 final_games=50 eligible_games=50 excluded=none "+
		"unsupported_seasons=none unbuilt_seasons=20212022-20222023 stale_seasons=20242025 "+
		"total=1 offset=0 listed=1 more_at_last_rank=0 open_left_out=4\n"+
		"# "+playerStreaksDefinition+"\n"+
		"# warning: no streak build of seasons 20212022-20222023: they are not counted, which does not mean no streak\n"+
		"# warning: the streaks of seasons 20242025 were built before the latest import and may be out of date\n"+
		"# streaks\n"+
		"rank,player_id,player,position,season,games,stat_total,start_date,end_date,start_game_id,end_game_id,team_ids,censored,active\n"+
		"1,8478402,Connor McDavid,C,20242025,20,41,2024-10-12,2024-12-01,2024020010,2024020200,22|10,false,true\n", text)
}

func TestCuriosityFreshPlayerStreaksCarryNoWarning(t *testing.T) {
	_, text := curiosityCall(t, &fakeCuriosityReader{}, playerStreaksToolName, scopeArgs(map[string]any{"kind": "goals"}))
	assert.Contains(t, text, " unbuilt_seasons=none stale_seasons=none ")
	assert.NotContains(t, text, "warning")
}

func TestCuriosityTeamStreaksKeepTiedRanksInStoreOrder(t *testing.T) {
	reader := &fakeCuriosityReader{teamStreaks: curiosity.TeamStreakAnswer{
		Version: curiosity.StreaksVersion,
		Streaks: []curiosity.TeamStreak{
			{Rank: 1, TeamID: 5, Team: "PIT", Season: 19921993, Games: 17},
			{Rank: 2, TeamID: 4, Team: "PHI", Season: 19851986, Games: 13},
			{Rank: 2, TeamID: 6, Team: "BOS", Season: 19291930, Games: 13},
		},
		Page: curiosity.Page{Total: 5, MoreAtLastRank: 1}, ActiveLeftOut: 2,
	}}
	_, text := curiosityCall(t, reader, teamStreaksToolName, scopeArgs(map[string]any{
		"kind": "wins", "limit": float64(3), "include_open": true, "team_id": float64(5)}))
	lines := strings.Split(text, "\n")
	assert.Contains(t, lines[0], " kind=wins ")
	assert.Contains(t, lines[0], " total=5 offset=0 listed=3 more_at_last_rank=1 next_offset=3 active_left_out=2")
	assert.Equal(t, []string{"1,5", "2,4", "2,6"}, firstTwoColumns(lines[4:7]))
	assert.Equal(t, curiosity.TeamStreakQuery{
		Scope: curiosity.Scope{GameType: curiosity.RegularSeason, FromSeason: 19171918, ToSeason: 20252026},
		Kind:  curiosity.TeamStreakWins, TeamID: 5, IncludeActive: true, Limit: 3,
	}, reader.queries[0])
}

func TestCuriosityTeamFirstShotsListExampleGames(t *testing.T) {
	goals := make([]curiosity.ShotEvent, 5)
	for i := range goals {
		goals[i] = curiosity.ShotEvent{GameID: int64(2024020001 + i), Date: day("2024-10-10").AddDate(0, 0, i),
			TeamID: 8, Team: "MTL", OpponentID: 10, Opponent: "TOR", Period: 1, Clock: "00:45", ShooterID: 8480018, Goal: true}
	}
	reader := &fakeCuriosityReader{firstShots: curiosity.FirstShotAnswer{
		Version:  curiosity.FirstShotsVersion,
		Coverage: curiosity.Coverage{FinalGames: 82, EligibleGames: 80, Excluded: []curiosity.Exclusion{{Reason: curiosity.ExcludedShotsIncomplete, Games: 2}}},
		Teams: []curiosity.TeamFirstShots{{Rank: 1, TeamID: 8, Team: "MTL", Games: 80, Goals: 7, Rate: 7.0 / 80,
			SourceGames: goals}},
		Page: curiosity.Page{Total: 1}, GameFirstShotGoals: 9,
	}}
	_, text := curiosityCall(t, reader, teamFirstShotsToolName, scopeArgs(map[string]any{"team_id": float64(8)}))
	assert.Contains(t, text, " cutoff=none final_games=82 eligible_games=80 excluded=shots_incomplete:2 unsupported_seasons=none game_first_shot_goals=9 ")
	assert.Contains(t, text, "# teams\nrank,team_id,team,games,first_shot_goals,rate,unlisted_goal_games\n1,8,MTL,80,7,0.0875,4\n")
	assert.Contains(t, text, "# example first-shot goals (earliest first)\n"+
		"team_id,game_id,date,team,opponent_id,opponent,period,clock,shooter_id,goal\n"+
		"8,2024020001,2024-10-10,MTL,10,TOR,1,00:45,8480018,true\n"+
		"8,2024020002,2024-10-11,MTL,10,TOR,1,00:45,8480018,true\n"+
		"8,2024020003,2024-10-12,MTL,10,TOR,1,00:45,8480018,true\n")
	assert.NotContains(t, text, "2024020004")
	assert.Equal(t, int64(8), reader.queries[0].(curiosity.FirstShotQuery).TeamID)
}

func TestCuriosityPlayerFirstShots(t *testing.T) {
	reader := &fakeCuriosityReader{playerShots: curiosity.PlayerFirstShotAnswer{
		Version: curiosity.FirstShotsVersion, Cutoff: day("2025-04-10"), Debuts: 120, Eligible: 100, Goals: 6,
		Excluded: []curiosity.Exclusion{{Reason: curiosity.ExcludedNoShotYet, Games: 15}, {Reason: curiosity.ExcludedShotsIncomplete, Games: 5}},
		Players: []curiosity.PlayerFirstShot{{PlayerID: 8484000, Name: "A Rookie", DebutGameID: 2024020100,
			DebutDate: day("2024-10-20"), GamesPlayed: 2, Shot: curiosity.ShotEvent{GameID: 2024020120,
				Date: day("2024-10-22"), TeamID: 8, Team: "MTL", OpponentID: 6, Opponent: "BOS", Period: 2, Clock: "05:01",
				ShooterID: 8484000, Goal: true}}},
		Page: curiosity.Page{Total: 6},
	}}
	_, text := curiosityCall(t, reader, playerFirstShotsToolName, scopeArgs(map[string]any{"goals_only": true, "limit": float64(1)}))
	assert.Contains(t, text, " latest_debut=2025-04-10 debuts=120 eligible_players=100 first_shot_goals=6 "+
		"excluded=no_shot_yet:15,shots_incomplete:5 total=6 offset=0 listed=1 more_at_last_rank=0 next_offset=1\n")
	assert.Contains(t, text, "player_id,player,debut_game_id,debut_date,games_to_first_shot,team_id,game_id,date,team,opponent_id,opponent,period,clock,shooter_id,goal\n"+
		"8484000,A Rookie,2024020100,2024-10-20,2,8,2024020120,2024-10-22,MTL,6,BOS,2,05:01,8484000,true\n")
	q := reader.queries[0].(curiosity.PlayerFirstShotQuery)
	assert.True(t, q.GoalsOnly)
	assert.Equal(t, 1, q.Limit)
}

func TestCuriosityStatLinesParseConditionsAndRender(t *testing.T) {
	reader := &fakeCuriosityReader{statLines: curiosity.StatLineAnswer{
		Version: curiosity.StatLinesVersion, Cutoff: day("2026-04-16"), SearchedFrom: 19971998, SearchedTo: 20252026,
		UnsupportedSeasons: []int{19951996, 19961997}, EligibleRows: 2000000, Matches: 3, Rarity: 3.0 / 2000000,
		Lines: []curiosity.StatLine{{PlayerID: 8471675, Name: "Sidney Crosby", Position: "C", GameID: 2010020500,
			Date: day("2011-01-01"), Season: 20102011, Team: "PIT", Opponent: "WSH", Result: curiosity.ResultWin,
			TeamScore: 5, OppScore: 2, Stats: map[string]int{"hits": 10, "goals": 2, "points": 4, "assists": 2}}},
		Page: curiosity.Page{Total: 3},
	}}
	_, text := curiosityCall(t, reader, statLinesToolName, scopeArgs(map[string]any{
		"from_season": float64(19951996), "conditions": []any{" Points >= 4", "hits>=+10", "plus_minus<=-3"},
		"position": "d", "opponent_id": float64(15), "outcome": "Win", "before_game_id": float64(2025020001),
	}))

	assert.Equal(t, curiosity.StatLineQuery{
		Scope: curiosity.Scope{GameType: curiosity.RegularSeason, FromSeason: 19951996, ToSeason: 20252026},
		Conditions: []curiosity.StatCondition{{Stat: "points", Op: curiosity.AtLeast, Value: 4},
			{Stat: "hits", Op: curiosity.AtLeast, Value: 10}, {Stat: "plus_minus", Op: curiosity.AtMost, Value: -3}},
		Position: "D", OpponentID: 15, Outcome: curiosity.ResultWin, BeforeGameID: 2025020001, Limit: curiosityDefaultLimit,
	}, reader.queries[0])
	assert.Contains(t, text, " to_season=20252026 conditions=\"points>=4;hits>=10;plus_minus<=-3\" position=D "+
		"opponent_id=15 outcome=win before_game_id=2025020001 cutoff=2026-04-16 searched_seasons=19971998-20252026 unsupported_seasons=19951996-19961997 "+
		"eligible_player_games=2000000 matches=3 rarity=1.5e-06 total=3 ")
	assert.Contains(t, text, "player_id,player,position,game_id,date,season,team,opponent,result,score,decision,line\n"+
		"8471675,Sidney Crosby,C,2010020500,2011-01-01,20102011,PIT,WSH,win,5-2,,goals=2;assists=2;points=4;hits=10\n")
}

func TestCuriosityStatLinesGoalieDecisionAndTeam(t *testing.T) {
	reader := &fakeCuriosityReader{statLines: curiosity.StatLineAnswer{
		Version: curiosity.StatLinesVersion, Cutoff: day("2026-04-16"), SearchedFrom: 19551956, SearchedTo: 20252026,
		EligibleRows: 500, Matches: 1, Rarity: 1.0 / 500,
		Lines: []curiosity.StatLine{{PlayerID: 8471679, Name: "Carey Price", Position: "G", GameID: 2014020100,
			Date: day("2014-11-01"), Season: 20142015, Team: "MTL", Opponent: "TOR", Result: curiosity.ResultWin,
			TeamScore: 3, OppScore: 1, Decision: "W", Stats: map[string]int{"saves": 50}}},
		Page: curiosity.Page{Total: 1},
	}}
	_, text := curiosityCall(t, reader, statLinesToolName, scopeArgs(map[string]any{
		"conditions": []any{"saves>=50"}, "team_id": float64(8), "decision": "w",
	}))

	assert.Equal(t, curiosity.StatLineQuery{
		Scope:      curiosity.Scope{GameType: curiosity.RegularSeason, FromSeason: 19171918, ToSeason: 20252026},
		Conditions: []curiosity.StatCondition{{Stat: "saves", Op: curiosity.AtLeast, Value: 50}},
		TeamID:     8, Decision: "W", Limit: curiosityDefaultLimit,
	}, reader.queries[0])
	assert.Contains(t, text, " to_season=20252026 conditions=\"saves>=50\" team_id=8 decision=W cutoff=2026-04-16 ")
	assert.Contains(t, text, "8471679,Carey Price,G,2014020100,2014-11-01,20142015,MTL,TOR,win,3-1,W,saves=50\n")
}

func TestCuriosityStatLinesRefuseMalformedConditions(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"missing", nil, "conditions is required"},
		{"not an array", "goals>=5", `invalid conditions "goals>=5": want an array of strings`},
		{"equality", []any{"goals=5"}, `invalid conditions[0] "goals=5": want "stat>=value" or "stat<=value"`},
		{"decimal", []any{"goals>=1", "toi_seconds>=1.5"}, `invalid conditions[1] "toi_seconds>=1.5": want "stat>=value" or "stat<=value"`},
		{"not a string", []any{float64(5)}, `invalid conditions[0] 5: want "stat>=value" or "stat<=value"`},
		{"huge value", []any{"goals>=99999999999999999999"}, `invalid conditions[0] "goals>=99999999999999999999": value out of range`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &fakeCuriosityReader{}
			args := scopeArgs(nil)
			if tt.value != nil {
				args[conditionsArg] = tt.value
			}
			result, text := curiosityCall(t, reader, statLinesToolName, args)
			assert.True(t, result.IsError)
			assert.Equal(t, tt.want, text)
			assert.Empty(t, reader.queries)
		})
	}
}

func TestCuriosityMilestonesListUnverifiablePlayersApart(t *testing.T) {
	unverifiable := make([]curiosity.Unverifiable, maxUnverifiableListed+5)
	for i := range unverifiable {
		unverifiable[i] = curiosity.Unverifiable{PlayerID: int64(i + 1), Name: fmt.Sprintf("P%d", i+1),
			Reason: curiosity.UnverifiableTotalsMismatch, Seasons: []int{19801981, 19811982}}
	}
	reader := &fakeCuriosityReader{milestones: curiosity.MilestoneAnswer{
		Version: curiosity.MilestonesVersion, Cutoff: day("2026-04-16"),
		Milestones: []curiosity.Milestone{
			{Rank: 1, PlayerID: 8447400, Name: "Wayne Gretzky", Value: 1000, GameID: 1984020500, Date: day("1984-12-19"),
				Season: 19841985, Team: "EDM", Opponent: "LAK", InGame: 4, Total: 1002, GamesPlayed: 424,
				AgeDays: 8732, AgeYears: 23, AgeRemainderDays: 330},
			{Rank: 2, PlayerID: 1, Name: "No Birth", Value: 1000, GameID: 1, AgeDays: -1},
		},
		Page: curiosity.Page{Total: 2}, NoBirthDate: 0, Unverifiable: unverifiable, UnverifiableTotal: 30,
	}}
	_, text := curiosityCall(t, reader, milestonesToolName, map[string]any{"stat": "Points", "value": float64(1000), "order": "fastest"})

	assert.Equal(t, curiosity.MilestoneQuery{GameType: curiosity.RegularSeason, Stat: curiosity.MilestonePoints,
		Value: 1000, Order: curiosity.OrderFastest, Limit: curiosityDefaultLimit}, reader.queries[0])
	assert.Contains(t, text, "# family=milestones version=milestones-v1 game_type=regular_season stat=points value=1000 "+
		"order=fastest cutoff=2026-04-16 total=2 offset=0 listed=2 more_at_last_rank=0 no_birth_date=0 unverifiable_total=30\n")
	assert.Contains(t, text, "1,8447400,Wayne Gretzky,1000,1984020500,1984-12-19,19841985,EDM,LAK,4,1002,424,23y 330d\n")
	assert.Contains(t, text, "2,1,No Birth,1000,1,,0,,,0,0,0,\n")
	assert.Contains(t, text, "# unverifiable players (first 20)\nplayer_id,player,reason,failing_seasons\n1,P1,totals_mismatch,19801981|19811982\n")
	assert.Contains(t, text, "\n20,P20,")
	assert.NotContains(t, text, "\n21,P21,")
}

func TestCuriosityPlayerMilestonesWarnWhenUnverifiable(t *testing.T) {
	reader := &fakeCuriosityReader{playerMiles: curiosity.PlayerMilestoneAnswer{
		Version: curiosity.MilestonesVersion, Cutoff: day("2026-04-16"), PlayerID: 8471214, Name: "Alex Ovechkin",
		Unverifiable: &curiosity.Unverifiable{Reason: curiosity.UnverifiableTotalsMissing, Seasons: []int{20242025}},
		Milestones:   []curiosity.Milestone{{Rank: 1, Value: 900, GameID: 2025020214, Date: day("2025-11-05"), AgeDays: -1}},
	}}
	_, text := curiosityCall(t, reader, playerMilestonesToolName, map[string]any{"stat": "goals", "player_id": float64(8471214)})
	assert.Equal(t, curiosity.PlayerMilestoneQuery{GameType: curiosity.RegularSeason, Stat: curiosity.MilestoneGoals,
		PlayerID: 8471214}, reader.queries[0])
	assert.Contains(t, text, " player_id=8471214 player=\"Alex Ovechkin\" cutoff=2026-04-16 verified=false\n")
	assert.Contains(t, text, "# warning: unverifiable (totals_missing) in seasons 20242025: the milestones may sit in the wrong game\n")
}

func TestCuriosityMilestonesHeaderStatesTheDefaultOrder(t *testing.T) {
	reader := &fakeCuriosityReader{}
	_, text := curiosityCall(t, reader, milestonesToolName, map[string]any{"stat": "goals", "value": float64(500)})
	assert.Equal(t, curiosity.MilestoneOrder(""), reader.queries[0].(curiosity.MilestoneQuery).Order,
		"the store applies the default")
	assert.Contains(t, text, " value=500 order=earliest cutoff=")
}

func TestCuriosityVerifiedPlayerMilestonesCarryNoWarning(t *testing.T) {
	reader := &fakeCuriosityReader{playerMiles: curiosity.PlayerMilestoneAnswer{
		Version: curiosity.MilestonesVersion, Cutoff: day("2026-04-16"), PlayerID: 8478402, Name: "Connor McDavid",
		Verified:   true,
		Milestones: []curiosity.Milestone{{Rank: 1, Value: 1000, GameID: 2024020500, Date: day("2025-01-01"), AgeDays: -1}},
	}}
	_, text := curiosityCall(t, reader, playerMilestonesToolName, map[string]any{"stat": "points", "player_id": float64(8478402)})
	assert.Contains(t, text, " player_id=8478402 player=\"Connor McDavid\" cutoff=2026-04-16 verified=true\n")
	assert.NotContains(t, text, "warning")
}

func TestCuriosityUpcomingMilestones(t *testing.T) {
	reader := &fakeCuriosityReader{upcoming: curiosity.UpcomingAnswer{
		Version: curiosity.MilestonesVersion, Cutoff: day("2026-04-16"),
		Players: []curiosity.UpcomingMilestone{{Rank: 1, PlayerID: 8478402, Name: "Connor McDavid", Total: 1196,
			Next: 1200, Remaining: 4, GamesPlayed: 760, LastGameDate: day("2026-04-15")}},
		Page: curiosity.Page{Total: 1},
	}}
	_, text := curiosityCall(t, reader, upcomingMilestonesToolName, map[string]any{
		"stat": "points", "margin": float64(10), "game_type": "playoffs"})
	assert.Equal(t, curiosity.UpcomingQuery{GameType: curiosity.Playoffs, Stat: curiosity.MilestonePoints, Margin: 10,
		Limit: curiosityDefaultLimit}, reader.queries[0])
	assert.Contains(t, text, "rank,player_id,player,total,next,remaining,games_played,last_game_date\n"+
		"1,8478402,Connor McDavid,1196,1200,4,760,2026-04-15\n")
	assert.Contains(t, text, "# unverifiable players (first 20)\nno results\n")
}

func TestSeasonRanges(t *testing.T) {
	assert.Equal(t, "none", seasonRanges(nil))
	assert.Equal(t, "20042005", seasonRanges([]int{20042005}))
	assert.Equal(t, "19171918-19191920,20042005,20202021-20212022",
		seasonRanges([]int{19171918, 19181919, 19191920, 20042005, 20202021, 20212022}))
}
