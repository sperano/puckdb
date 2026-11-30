package simulation

import (
	"testing"

	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	posC  = sqlcdb.PlayerPositionC
	posLW = sqlcdb.PlayerPositionLW
	posRW = sqlcdb.PlayerPositionRW
	posD  = sqlcdb.PlayerPositionD
	posG  = sqlcdb.PlayerPositionG
)

// cand builds one LineupCandidate.
func cand(id int64, pos sqlcdb.PlayerPosition, slot RosterSlot, plays bool, score int) LineupCandidate {
	return LineupCandidate{PlayerID: id, Position: pos, Slot: slot, PlaysToday: plays, Score: score}
}

// selectAndApply runs the whole autopilot rule over candidates: select a
// target, plan the moves, run them through the set_lineup validator and
// return the resulting placements, so each case checks what the
// validator would commit.
func selectAndApply(t *testing.T, candidates []LineupCandidate, limits map[RosterSlot]int) (map[int64]RosterSlot, []LineupMoveArg) {
	t.Helper()
	target, err := SelectAutopilotLineup(candidates, limits)
	require.NoError(t, err)
	current := make(map[int64]RosterSlot, len(candidates))
	positions := make(mapPositionCatalog, len(candidates))
	for _, c := range candidates {
		current[c.PlayerID] = c.Slot
		if c.Position != "" {
			positions[c.PlayerID] = c.Position
		}
	}
	moves, final, err := PlanAutopilotMoves(current, target, limits, FixedLineupPlayers(candidates))
	require.NoError(t, err)
	resolved, err := ValidateAndResolveLineup(SetLineupArgs{Moves: moves},
		RosterState{Placements: current, Limits: limits}, positions)
	require.NoError(t, err)
	require.NoError(t, checkResolvedLineup(current, resolved, final))
	return final, moves
}

// activeSet lists the players of placements in an active slot.
func activeSet(placements map[int64]RosterSlot) map[int64]bool {
	out := map[int64]bool{}
	for id, s := range placements {
		if s != SlotBN && s != SlotIR {
			out[id] = true
		}
	}
	return out
}

func TestSelectAutopilotLineup_PlayersWithAGameFillActiveSlotsBestFirst(t *testing.T) {
	got, _ := selectAndApply(t, []LineupCandidate{
		cand(1, posC, SlotBN, true, 10),
		cand(2, posC, SlotBN, true, 8),
		cand(3, posC, SlotBN, true, 6),  // third C: Util
		cand(4, posC, SlotBN, true, 4),  // fourth C: no slot left
		cand(5, posC, SlotC, false, 30), // best C, but no game: BN
		cand(6, posLW, SlotLW, true, 1),
		cand(7, posD, SlotD, false, 9),
		cand(8, posD, SlotBN, true, 2),
	}, v1FixedRoster)

	assert.Equal(t, map[int64]RosterSlot{
		1: SlotC, 2: SlotC, 3: SlotUtil, 4: SlotBN, 5: SlotBN,
		6: SlotLW, 7: SlotBN, 8: SlotD,
	}, got)
}

func TestSelectAutopilotLineup_GoaliesFillOnlyGBestFirst(t *testing.T) {
	got, _ := selectAndApply(t, []LineupCandidate{
		cand(1, posG, SlotG, true, 3),
		cand(2, posG, SlotBN, true, 9),
		cand(3, posG, SlotBN, true, 5),
		cand(4, posG, SlotG, false, 20),
	}, v1FixedRoster)

	assert.Equal(t, map[int64]RosterSlot{1: SlotBN, 2: SlotG, 3: SlotG, 4: SlotBN}, got,
		"two goalies with a game start, best W first; Util never takes a goalie")
}

func TestSelectAutopilotLineup_TiesGoToTheLowerPlayerID(t *testing.T) {
	got, _ := selectAndApply(t, []LineupCandidate{
		cand(14, posRW, SlotBN, true, 5),
		cand(12, posRW, SlotBN, true, 5),
		cand(11, posRW, SlotBN, true, 5),
		cand(13, posRW, SlotBN, true, 5),
	}, v1FixedRoster)

	assert.Equal(t, map[int64]bool{11: true, 12: true, 13: true}, activeSet(got),
		"RW, RW and Util go to the three lowest IDs")
	assert.Equal(t, SlotBN, got[14])
}

func TestSelectAutopilotLineup_IRIsNeverTouched(t *testing.T) {
	got, moves := selectAndApply(t, []LineupCandidate{
		cand(1, posC, SlotIR, true, 50), // best player, has a game: stays on IR
		cand(2, posD, SlotIR, false, 0),
		cand(3, posC, SlotBN, true, 1),
	}, v1FixedRoster)

	assert.Equal(t, map[int64]RosterSlot{1: SlotIR, 2: SlotIR, 3: SlotC}, got)
	for _, m := range moves {
		assert.NotEqual(t, SlotIR, m.Slot)
		assert.NotContains(t, []int64{1, 2}, m.PlayerID)
	}
}

// A player whose position fits no slot table (NULL, F) keeps the slot
// they are in, and that slot stays occupied.
func TestSelectAutopilotLineup_UnknownPositionStaysPut(t *testing.T) {
	limits := map[RosterSlot]int{SlotC: 1, SlotUtil: 1, SlotBN: 2}
	got, _ := selectAndApply(t, []LineupCandidate{
		cand(1, "", SlotC, false, 0),
		cand(2, sqlcdb.PlayerPositionF, SlotBN, true, 99),
		cand(3, posC, SlotBN, true, 1),
	}, limits)

	assert.Equal(t, map[int64]RosterSlot{1: SlotC, 2: SlotBN, 3: SlotUtil}, got)
}

// An unchanged situation yields no move: every player already sits in a
// slot the rule allows them.
func TestSelectAutopilotLineup_StableLineupHasNoMoves(t *testing.T) {
	candidates := []LineupCandidate{
		cand(1, posC, SlotUtil, true, 9),
		cand(2, posC, SlotC, true, 1),
		cand(3, posLW, SlotBN, false, 20),
		cand(4, posG, SlotG, true, 2),
	}
	got, moves := selectAndApply(t, candidates, v1FixedRoster)
	assert.Empty(t, moves)
	assert.Equal(t, map[int64]RosterSlot{1: SlotUtil, 2: SlotC, 3: SlotBN, 4: SlotG}, got)
}

// A player is placed by moving already placed ones to other slots they
// allow: the C leaves Util for C so both LWs (LW and Util) play.
func TestSelectAutopilotLineup_RearrangesToPlaceEveryPlayingPlayer(t *testing.T) {
	limits := map[RosterSlot]int{SlotC: 1, SlotLW: 1, SlotUtil: 1, SlotBN: 3}
	got, _ := selectAndApply(t, []LineupCandidate{
		cand(1, posC, SlotUtil, true, 10),
		cand(2, posLW, SlotBN, true, 9),
		cand(3, posLW, SlotLW, true, 8),
	}, limits)

	assert.Equal(t, SlotC, got[1])
	assert.Equal(t, map[int64]bool{1: true, 2: true, 3: true}, activeSet(got))
}

// With BN full, players without a game stay in active slots rather than
// failing: they score nothing there either.
func TestSelectAutopilotLineup_BenchFullKeepsIdlePlayersActive(t *testing.T) {
	limits := map[RosterSlot]int{SlotC: 2, SlotBN: 1}
	got, moves := selectAndApply(t, []LineupCandidate{
		cand(1, posC, SlotC, false, 5),
		cand(2, posC, SlotC, false, 4),
		cand(3, posC, SlotBN, false, 9),
	}, limits)

	assert.Empty(t, moves)
	assert.Equal(t, map[int64]RosterSlot{1: SlotC, 2: SlotC, 3: SlotBN}, got)
}

func TestSelectAutopilotLineup_RejectsARosterLargerThanItsSlots(t *testing.T) {
	_, err := SelectAutopilotLineup([]LineupCandidate{
		cand(1, posG, SlotG, true, 1),
		cand(2, posG, SlotBN, false, 1),
		cand(3, posG, SlotBN, false, 1),
	}, map[RosterSlot]int{SlotG: 1, SlotBN: 1})
	require.ErrorIs(t, err, ErrSlotCapacityExceeded)
	assert.Contains(t, err.Error(), "no legal slot for players [3]")
}

// BN and every active slot are full: a BN player with a game can only
// get in by displacement. The D slot's lowest-ID occupant (1) stays, so
// the plan moves them straight back and the idle D (3) goes to BN.
func TestPlanAutopilotMoves_SwapsThroughAFullBench(t *testing.T) {
	limits := map[RosterSlot]int{SlotD: 2, SlotBN: 1}
	got, moves := selectAndApply(t, []LineupCandidate{
		cand(1, posD, SlotD, true, 9),
		cand(3, posD, SlotD, false, 9),
		cand(2, posD, SlotBN, true, 1),
	}, limits)

	assert.Equal(t, map[int64]RosterSlot{1: SlotD, 2: SlotD, 3: SlotBN}, got)
	assert.Equal(t, []LineupMoveArg{{PlayerID: 2, Slot: SlotD}, {PlayerID: 1, Slot: SlotD}}, moves)
}

// Two players whose targets only trade active slots keep their slots:
// the plan changes no active set and needs no free BN place.
func TestPlanAutopilotMoves_KeepsPlayersThatOnlyTradeActiveSlots(t *testing.T) {
	limits := map[RosterSlot]int{SlotC: 1, SlotUtil: 1, SlotBN: 0}
	current := map[int64]RosterSlot{1: SlotC, 2: SlotUtil}
	target := map[int64]RosterSlot{1: SlotUtil, 2: SlotC}

	moves, final, err := PlanAutopilotMoves(current, target, limits, nil)
	require.NoError(t, err)
	assert.Empty(t, moves)
	assert.Equal(t, current, final)
}

func TestPlanAutopilotMoves_MovesIntoRoomFirst(t *testing.T) {
	limits := map[RosterSlot]int{SlotC: 1, SlotBN: 2}
	current := map[int64]RosterSlot{1: SlotC, 2: SlotBN}
	target := map[int64]RosterSlot{1: SlotBN, 2: SlotC}

	moves, final, err := PlanAutopilotMoves(current, target, limits, nil)
	require.NoError(t, err)
	assert.Equal(t, []LineupMoveArg{{PlayerID: 1, Slot: SlotBN}, {PlayerID: 2, Slot: SlotC}}, moves)
	assert.Equal(t, target, final)
}

// A full supported roster (BN full, every active slot full) where every
// active skater is idle and every BN skater plays: each swap goes
// through displacement and the validator accepts the whole plan. BN
// holds six, so four idle starters stay in active slots.
func TestSelectAutopilotLineup_FullRosterTurnover(t *testing.T) {
	candidates := []LineupCandidate{
		// Idle starters.
		cand(1, posC, SlotC, false, 1), cand(2, posC, SlotC, false, 1),
		cand(3, posLW, SlotLW, false, 1), cand(4, posLW, SlotLW, false, 1),
		cand(5, posRW, SlotRW, false, 1), cand(6, posRW, SlotRW, false, 1),
		cand(7, posD, SlotD, false, 1), cand(8, posD, SlotD, false, 1), cand(9, posD, SlotD, false, 1),
		cand(10, posD, SlotUtil, false, 1),
		cand(11, posG, SlotG, true, 1), cand(12, posG, SlotG, true, 1),
		// Bench with games.
		cand(21, posC, SlotBN, true, 5), cand(22, posLW, SlotBN, true, 5), cand(23, posRW, SlotBN, true, 5),
		cand(24, posD, SlotBN, true, 5), cand(25, posD, SlotBN, true, 5), cand(26, posC, SlotBN, true, 5),
		// IR.
		cand(31, posC, SlotIR, true, 50),
	}
	got, _ := selectAndApply(t, candidates, v1FixedRoster)

	active := activeSet(got)
	for _, id := range []int64{11, 12, 21, 22, 23, 24, 25, 26} {
		assert.True(t, active[id], "player %d has a game and must start", id)
	}
	assert.Len(t, active, 12, "every active slot stays filled")
	assert.Equal(t, SlotIR, got[31])
	bench := 0
	for _, s := range got {
		if s == SlotBN {
			bench++
		}
	}
	assert.Equal(t, v1FixedRoster[SlotBN], bench)
}

// A BN player with a game targets a full Util whose lowest-ID occupant
// has no slot table: the validator would displace that player first and
// cannot move them back, so the BN player stays on BN and the idle C (3)
// keeps Util. Before the fix the plan moved the fixed player and the
// validator refused it.
func TestPlanAutopilotMoves_NeverDisplacesAPlayerWithoutASlotTable(t *testing.T) {
	for _, pos := range []sqlcdb.PlayerPosition{"", sqlcdb.PlayerPositionF} {
		limits := map[RosterSlot]int{SlotC: 1, SlotUtil: 2, SlotBN: 1}
		got, moves := selectAndApply(t, []LineupCandidate{
			cand(1, pos, SlotUtil, false, 0),
			cand(2, posC, SlotC, true, 9),
			cand(3, posC, SlotUtil, false, 1),
			cand(4, posC, SlotBN, true, 5),
		}, limits)

		assert.Empty(t, moves, "position %q", pos)
		assert.Equal(t, map[int64]RosterSlot{1: SlotUtil, 2: SlotC, 3: SlotUtil, 4: SlotBN}, got, "position %q", pos)
	}
}

// When no occupant of the blocked slot is planned for BN, keeping the BN
// player there would overfill BN: the plan fails instead.
func TestPlanAutopilotMoves_FixedOccupantWithNoBenchSwapFails(t *testing.T) {
	limits := map[RosterSlot]int{SlotC: 1, SlotUtil: 2, SlotBN: 1}
	current := map[int64]RosterSlot{1: SlotUtil, 3: SlotUtil, 4: SlotBN, 5: SlotC}
	target := map[int64]RosterSlot{1: SlotUtil, 3: SlotC, 4: SlotUtil, 5: SlotBN}

	_, _, err := PlanAutopilotMoves(current, target, limits, map[int64]bool{1: true})
	require.ErrorIs(t, err, ErrSlotCapacityExceeded)
	assert.Contains(t, err.Error(), "moving player 4 into Util would displace a player who cannot move")
}
