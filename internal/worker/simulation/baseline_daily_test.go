package simulation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Player IDs of the daily fixture.
const (
	dailyCoreC     int64 = 101 // active C, season score 30
	dailyCoreLW    int64 = 102 // active LW, score 20, no game today
	dailyCoreD     int64 = 103 // active D, score 10
	dailyBenchC    int64 = 104 // BN, score 8, 1 game ahead
	dailyBenchD    int64 = 105 // BN, score 5, 4 games ahead
	dailyGoalie    int64 = 106 // active G
	dailyFreeLW    int64 = 201 // free agent LW, 4 games ahead
	dailyFreeRW    int64 = 202 // free agent RW, 3 games ahead, best recent
	dailyFreeG     int64 = 203 // free agent goalie listed among skaters
	dailyNotFree   int64 = 204 // listed, but rostered since
	dailyNoGame    int64 = 205 // free agent with no game ahead
	dailyFixtureBN       = 2
)

// baselineDailyFixture is a full-bench roster (C, LW, D, G active; two
// skaters on BN) in a pool whose roster is 1 C, 1 LW, 1 D, 1 G, 2 BN:
// three active skater slots, so the core is the three best skaters.
func baselineDailyFixture() ManageRosterInput {
	skater := func(id int64, slot RosterSlot, score, gamesAhead int, plays bool) RosterRow {
		return RosterRow{ID: id, Slot: slot, Season: SkaterStats{G: score}, GamesNext7Days: gamesAhead, PlaysToday: plays}
	}
	fa := func(id int64, gamesAhead, recent, season int) FreeAgentSkaterCandidate {
		return FreeAgentSkaterCandidate{ID: id, GamesNext7Days: gamesAhead, RecentScore: recent,
			Season: SkaterStats{G: season}, PlaysToday: gamesAhead > 0}
	}
	return ManageRosterInput{
		TurnScope: TurnScope{PoolID: 1, AgentID: 7,
			PoolConfig:  PoolConfig{Season: 20242025, NumTeams: 2, LineupMode: LineupModeAgent},
			AgentConfig: AgentConfig{Provider: ProviderBaseline, Model: string(BaselineStreamer)}},
		DailyPrompt: DailyPromptInput{
			YourRoster: []RosterRow{
				skater(dailyCoreC, SlotC, 30, 3, true),
				skater(dailyCoreLW, SlotLW, 20, 3, false),
				skater(dailyCoreD, SlotD, 10, 2, true),
				skater(dailyBenchC, SlotBN, 8, 1, true),
				skater(dailyBenchD, SlotBN, 5, 4, true),
				{ID: dailyGoalie, Slot: SlotG, Season: GoalieStats{W: 3}, GamesNext7Days: 3, PlaysToday: true},
			},
			TopFreeAgents: TopFreeAgents{Skaters: []FreeAgentSkaterCandidate{
				fa(dailyFreeRW, 3, 9, 4),
				fa(dailyFreeLW, 4, 2, 12),
				fa(dailyFreeG, 6, 0, 0),
				fa(dailyNotFree, 7, 0, 0),
				fa(dailyNoGame, 0, 12, 20),
			}},
		},
		Roster: RosterState{
			Placements: map[int64]RosterSlot{
				dailyCoreC: SlotC, dailyCoreLW: SlotLW, dailyCoreD: SlotD,
				dailyBenchC: SlotBN, dailyBenchD: SlotBN, dailyGoalie: SlotG,
			},
			Limits: map[RosterSlot]int{SlotC: 1, SlotLW: 1, SlotRW: 0, SlotD: 1, SlotG: 1, SlotUtil: 0, SlotBN: dailyFixtureBN, SlotIR: 1},
		},
		FreeAgents: []int64{dailyFreeLW, dailyFreeRW, dailyFreeG, dailyNoGame},
		Positions: map[int64]sqlcdb.PlayerPosition{
			dailyCoreC: sqlcdb.PlayerPositionC, dailyCoreLW: sqlcdb.PlayerPositionLW, dailyCoreD: sqlcdb.PlayerPositionD,
			dailyBenchC: sqlcdb.PlayerPositionC, dailyBenchD: sqlcdb.PlayerPositionD, dailyGoalie: sqlcdb.PlayerPositionG,
			dailyFreeLW: sqlcdb.PlayerPositionLW, dailyFreeRW: sqlcdb.PlayerPositionRW, dailyFreeG: sqlcdb.PlayerPositionG,
			dailyNotFree: sqlcdb.PlayerPositionC, dailyNoGame: sqlcdb.PlayerPositionC,
		},
	}
}

func dropOf(id int64) *int64 { return &id }

// The candidate with the most games ahead (not the goalie, not a player
// rostered since the list was built) replaces the non-core bench skater
// with the fewest games ahead.
func TestStreamerAddSwapsTheFewestGamesBenchSkater(t *testing.T) {
	add, ok := StreamerAdd(baselineDailyFixture())
	require.True(t, ok)
	assert.Equal(t, AddPlayerArgs{PlayerID: dailyFreeLW, DropPlayerID: dropOf(dailyBenchC), Reason: streamerReason}, add)
}

func TestStreamerAddBreaksAGamesTieByRecentScore(t *testing.T) {
	in := baselineDailyFixture()
	in.DailyPrompt.TopFreeAgents.Skaters[1].GamesNext7Days = 3
	add, ok := StreamerAdd(in)
	require.True(t, ok)
	assert.Equal(t, dailyFreeRW, add.PlayerID)
}

func TestStreamerAddAddsWithoutADropWhenBenchHasRoom(t *testing.T) {
	in := baselineDailyFixture()
	delete(in.Roster.Placements, dailyBenchD)
	add, ok := StreamerAdd(in)
	require.True(t, ok)
	assert.Equal(t, AddPlayerArgs{PlayerID: dailyFreeLW, Reason: streamerReason}, add)
}

func TestStreamerAddKeepsTheRosterWithoutMoreGamesAhead(t *testing.T) {
	in := baselineDailyFixture()
	in.DailyPrompt.TopFreeAgents.Skaters[0].GamesNext7Days = 1
	in.DailyPrompt.TopFreeAgents.Skaters[1].GamesNext7Days = 1
	_, ok := StreamerAdd(in)
	assert.False(t, ok, "1 game ahead does not beat the drop's 1")
}

// A bench skater among the roster's three best is core and never
// dropped: the drop is then the other bench skater, who has 4 games
// ahead, so a candidate needs 5.
func TestStreamerAddNeverDropsACoreSkater(t *testing.T) {
	in := baselineDailyFixture()
	in.DailyPrompt.YourRoster[3].Season = SkaterStats{G: 50}
	_, ok := StreamerAdd(in)
	assert.False(t, ok)

	in.DailyPrompt.TopFreeAgents.Skaters[1].GamesNext7Days = 5
	add, ok := StreamerAdd(in)
	require.True(t, ok)
	assert.Equal(t, dropOf(dailyBenchD), add.DropPlayerID)
}

func TestStreamerAddNeedsACandidateWithAGameAhead(t *testing.T) {
	in := baselineDailyFixture()
	in.FreeAgents = []int64{dailyNoGame}
	_, ok := StreamerAdd(in)
	assert.False(t, ok)
}

func TestStreamerAddNeedsADroppableBenchSkater(t *testing.T) {
	in := baselineDailyFixture()
	in.Roster.Placements[dailyBenchC] = SlotIR
	in.Roster.Placements[dailyBenchD] = SlotIR
	in.Roster.Placements[dailyCoreC] = SlotBN
	in.Roster.Placements[dailyCoreLW] = SlotBN
	_, ok := StreamerAdd(in)
	assert.False(t, ok, "both bench skaters are core")
}

// The streamer's daily turn issues the add, then the lineup reaching the
// autopilot rule over the roster after it: the added LW plays today and
// takes LW from the core LW, who has no game; the dropped C is gone.
func TestStreamerDailyTurnAddsThenSetsTheLineup(t *testing.T) {
	rec := &recordingExecutor{results: []string{"ok: added", "ok: lineup set"}}
	turn := &baselineTurn{exec: rec.exec, maxCalls: MaxDailyToolRounds}
	summary := baselineDailyTurn(context.Background(), turn, BaselineStreamer, baselineDailyFixture())

	require.Len(t, rec.calls, 2)
	assert.Equal(t, ToolAddPlayer, rec.calls[0].Function.Name)
	assert.JSONEq(t, `{"player_id":201,"drop_player_id":104,"reason":"`+streamerReason+`"}`, rec.calls[0].Function.Arguments)
	assert.Equal(t, ToolSetLineup, rec.calls[1].Function.Name)
	assert.JSONEq(t, `{"moves":[{"player_id":201,"slot":"LW"}],"reason":"`+baselineLineupReason+`"}`, rec.calls[1].Function.Arguments)
	assert.Equal(t, "baseline streamer: added 201; set 1 lineup moves", summary)
}

// A refused add leaves the roster as it was, and that roster is already
// at the rule (the core LW has no game, but the bench C and D who play
// cannot take LW), so the turn makes no lineup call.
func TestStreamerDailyTurnPlansTheLineupWithoutARefusedAdd(t *testing.T) {
	rec := &recordingExecutor{results: []string{"error: no"}}
	turn := &baselineTurn{exec: rec.exec, maxCalls: MaxDailyToolRounds}
	summary := baselineDailyTurn(context.Background(), turn, BaselineStreamer, baselineDailyFixture())

	require.Len(t, rec.calls, 1)
	assert.Equal(t, ToolAddPlayer, rec.calls[0].Function.Name)
	assert.Equal(t, "baseline streamer: no change", summary)
}

// best-available and punt-goalies hold the roster: no add, only the
// lineup in an agent-lineup pool: the core C has no game today, so the
// bench C, who has one, takes C.
func TestHoldingPoliciesOnlySetTheLineup(t *testing.T) {
	in := baselineDailyFixture()
	in.DailyPrompt.YourRoster[0].PlaysToday = false
	for _, policy := range []BaselinePolicy{BaselineBestAvailable, BaselinePuntGoalies} {
		rec := &recordingExecutor{results: []string{"ok: lineup set"}}
		turn := &baselineTurn{exec: rec.exec, maxCalls: MaxDailyToolRounds}
		baselineDailyTurn(context.Background(), turn, policy, in)
		require.Len(t, rec.calls, 1, policy)
		assert.Equal(t, ToolSetLineup, rec.calls[0].Function.Name, policy)
		assert.JSONEq(t, `{"moves":[{"player_id":104,"slot":"C"}],"reason":"`+baselineLineupReason+`"}`,
			rec.calls[0].Function.Arguments, policy)
	}
}

// In an autopilot pool the lineup is the autopilot's: a holding policy
// makes no call at all.
func TestHoldingPolicyInAnAutopilotPoolMakesNoCall(t *testing.T) {
	in := baselineDailyFixture()
	in.PoolConfig.LineupMode = LineupModeAutopilot
	rec := &recordingExecutor{}
	turn := &baselineTurn{exec: rec.exec, maxCalls: MaxDailyToolRounds}
	summary := baselineDailyTurn(context.Background(), turn, BaselineBestAvailable, in)
	assert.Empty(t, rec.calls)
	assert.Equal(t, "baseline best-available: no change", summary)
}

// A lineup already at the rule makes no set_lineup call.
func TestBaselineLineupAlreadyAtTheRuleMakesNoMove(t *testing.T) {
	moves, err := newBaselineRoster(baselineDailyFixture()).lineupMoves()
	require.NoError(t, err)
	assert.Empty(t, moves)
}

// An activity input crosses Temporal as JSON, which turns RosterRow's
// stats into maps: the policy decides the same on the decoded input.
func TestBaselineDailyTurnDecidesTheSameAfterAJSONRoundTrip(t *testing.T) {
	raw, err := json.Marshal(baselineDailyFixture())
	require.NoError(t, err)
	var decoded ManageRosterInput
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.IsType(t, map[string]any{}, decoded.DailyPrompt.YourRoster[0].Season)

	run := func(in ManageRosterInput) []llm.ToolCall {
		rec := &recordingExecutor{results: []string{"ok", "ok"}}
		baselineDailyTurn(context.Background(), &baselineTurn{exec: rec.exec, maxCalls: MaxDailyToolRounds}, BaselineStreamer, in)
		return rec.calls
	}
	assert.Equal(t, run(baselineDailyFixture()), run(decoded))
}

func TestSeasonScoreReadsSkaterAndGoalieStatsInEitherForm(t *testing.T) {
	for _, tc := range []struct {
		stats      any
		score      int
		skaterWant bool
	}{
		{SkaterStats{G: 2, A: 3, PPP: 1, SOG: 9}, 6, true},
		{map[string]any{"G": 2.0, "A": 3.0, "PPP": 1.0, "SOG": 9.0}, 6, true},
		{GoalieStats{W: 4, GA: 7}, 4, false},
		{map[string]any{"W": 4.0, "GA": 7.0, "GAA": 2.1}, 4, false},
		{nil, 0, false},
	} {
		score, skater := seasonScore(tc.stats)
		assert.Equal(t, tc.score, score, "%v", tc.stats)
		assert.Equal(t, tc.skaterWant, skater, "%v", tc.stats)
	}
}
