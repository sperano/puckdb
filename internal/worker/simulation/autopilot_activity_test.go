package simulation

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

// autopilotQueriesFake is SetAutopilotLineups' query group over the
// shared roster, player and schedule fakes.
type autopilotQueriesFake struct {
	*rosterFake
	*playerFake
	*playsTodayFake

	markerErr   error
	markerCalls []sqlcdb.InsertSimTransactionAutopilotLineupDoneParams

	skaterStats []sqlcdb.ListSimFreeAgentSkaterStatsRow
	goalieStats []sqlcdb.ListSimFreeAgentGoalieStatsRow
	skaterArgs  []sqlcdb.ListSimFreeAgentSkaterStatsParams
	goalieArgs  []sqlcdb.ListSimFreeAgentGoalieStatsParams

	lineupSets []sqlcdb.InsertSimTransactionLineupSetParams
	slotWrites []sqlcdb.UpdateSimRosterSlotParams
	moveWrites []sqlcdb.InsertSimLineupMoveParams
}

var _ autopilotQueries = (*autopilotQueriesFake)(nil)

func newAutopilotQueriesFake() *autopilotQueriesFake {
	return &autopilotQueriesFake{rosterFake: &rosterFake{}, playerFake: &playerFake{}, playsTodayFake: &playsTodayFake{}}
}

func (s *autopilotQueriesFake) InsertSimTransactionAutopilotLineupDone(_ context.Context, arg sqlcdb.InsertSimTransactionAutopilotLineupDoneParams) error {
	s.markerCalls = append(s.markerCalls, arg)
	return s.markerErr
}

func (s *autopilotQueriesFake) ListSimFreeAgentSkaterStats(_ context.Context, arg sqlcdb.ListSimFreeAgentSkaterStatsParams) ([]sqlcdb.ListSimFreeAgentSkaterStatsRow, error) {
	s.skaterArgs = append(s.skaterArgs, arg)
	return s.skaterStats, nil
}

func (s *autopilotQueriesFake) ListSimFreeAgentGoalieStats(_ context.Context, arg sqlcdb.ListSimFreeAgentGoalieStatsParams) ([]sqlcdb.ListSimFreeAgentGoalieStatsRow, error) {
	s.goalieArgs = append(s.goalieArgs, arg)
	return s.goalieStats, nil
}

func (s *autopilotQueriesFake) InsertSimTransactionLineupSet(_ context.Context, arg sqlcdb.InsertSimTransactionLineupSetParams) (sqlcdb.SimTransaction, error) {
	s.lineupSets = append(s.lineupSets, arg)
	return sqlcdb.SimTransaction{ID: int32(len(s.lineupSets))}, nil
}

func (s *autopilotQueriesFake) UpdateSimRosterSlot(_ context.Context, arg sqlcdb.UpdateSimRosterSlotParams) error {
	s.slotWrites = append(s.slotWrites, arg)
	return nil
}

func (s *autopilotQueriesFake) InsertSimLineupMove(_ context.Context, arg sqlcdb.InsertSimLineupMoveParams) error {
	s.moveWrites = append(s.moveWrites, arg)
	return nil
}

const autopilotTestAgent = 7

func runAutopilotFake(t *testing.T, q *autopilotQueriesFake) (SetAutopilotLineupsResult, error) {
	t.Helper()
	act := autopilotActivity{tx: &stubTransactor[autopilotQueries]{queries: q}}
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	env.RegisterActivity(act.SetAutopilotLineups)
	future, err := env.ExecuteActivity(act.SetAutopilotLineups, SetAutopilotLineupsInput{
		PoolID:     1,
		SimDate:    pgDate(t, "2024-11-05"),
		PoolConfig: PoolConfig{Season: 20242025, RosterPositions: v1FixedRoster},
		AgentIDs:   []int32{autopilotTestAgent},
	})
	if err != nil {
		return SetAutopilotLineupsResult{}, err
	}
	var res SetAutopilotLineupsResult
	return res, future.Get(&res)
}

func position(p sqlcdb.PlayerPosition) sqlcdb.NullPlayerPosition {
	return sqlcdb.NullPlayerPosition{PlayerPosition: p, Valid: true}
}

// The season-to-date score is G + A + PPP for a skater and W for a
// goalie, read for the pool's season strictly before the sim date: the
// two best Cs start in C, the third-best (player 1) goes to Util and the
// fourth to BN.
func TestSetAutopilotLineupsRanksBySeasonScore(t *testing.T) {
	q := newAutopilotQueriesFake()
	q.listFullRosterByAgent = map[int32][]sqlcdb.SimRoster{autopilotTestAgent: {
		{PlayerID: 1, Slot: string(SlotBN)}, {PlayerID: 2, Slot: string(SlotBN)},
		{PlayerID: 3, Slot: string(SlotBN)}, {PlayerID: 4, Slot: string(SlotBN)},
	}}
	q.getPlayerByID = map[int64]sqlcdb.Player{
		1: {Position: position(posC)}, 2: {Position: position(posC)},
		3: {Position: position(posC)}, 4: {Position: position(posC)},
	}
	q.playsToday = map[int64]bool{1: true, 2: true, 3: true, 4: true}
	// SOG and +/- do not count: player 3 has the most shots and still sits.
	q.skaterStats = []sqlcdb.ListSimFreeAgentSkaterStatsRow{
		{PlayerID: 1, SeasonGoals: 1, SeasonAssists: 1, SeasonPpp: 1},
		{PlayerID: 2, SeasonGoals: 3, SeasonAssists: 2, SeasonPpp: 1},
		{PlayerID: 3, SeasonSog: 90, SeasonPlusMinus: 9},
		{PlayerID: 4, SeasonAssists: 4},
	}

	res, err := runAutopilotFake(t, q)
	require.NoError(t, err)
	assert.Equal(t, SetAutopilotLineupsResult{AgentsChanged: 1}, res)

	slots := map[int64]string{}
	for _, w := range q.slotWrites {
		slots[w.PlayerID] = w.Slot
	}
	assert.Equal(t, map[int64]string{1: string(SlotUtil), 2: string(SlotC), 4: string(SlotC)}, slots)
	require.Len(t, q.lineupSets, 1)
	assert.Equal(t, AutopilotLineupReasoning, q.lineupSets[0].Reasoning)
	assert.Equal(t, int32(autopilotTestAgent), q.lineupSets[0].AgentID)
	assert.Len(t, q.moveWrites, 3)
	date := pgDate(t, "2024-11-05")
	assert.Equal(t, []sqlcdb.ListSimFreeAgentSkaterStatsParams{
		{PlayerIds: []int64{1, 2, 3, 4}, Season: 20242025, GameDate: date},
	}, q.skaterArgs)
	assert.Equal(t, []sqlcdb.InsertSimTransactionAutopilotLineupDoneParams{
		{PoolID: 1, AgentID: autopilotTestAgent, Date: date},
	}, q.markerCalls)
}

func TestLoadSeasonScoresCountsGoalieWins(t *testing.T) {
	q := newAutopilotQueriesFake()
	q.goalieStats = []sqlcdb.ListSimFreeAgentGoalieStatsRow{{PlayerID: 30, SeasonWins: 4, SeasonGa: 40}}
	q.skaterStats = []sqlcdb.ListSimFreeAgentSkaterStatsRow{{PlayerID: 10, SeasonGoals: 1, SeasonPpp: 2}}

	got, err := loadSeasonScores(context.Background(), q, 20242025, pgDate(t, "2024-11-05"), []int64{10, 30, 40})
	require.NoError(t, err)
	assert.Equal(t, map[int64]int{10: 3, 30: 4}, got)
}

// A unique violation of another index is a real failure, not the
// already-set marker.
func TestSetAutopilotLineupsFailsOnOtherUniqueViolation(t *testing.T) {
	q := newAutopilotQueriesFake()
	q.markerErr = &pgconn.PgError{Code: pgUniqueViolation, ConstraintName: dailyTurnMarkerIndex}

	_, err := runAutopilotFake(t, q)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulation: autopilot lineup (agent 7)")
	assert.Empty(t, q.lineupSets)
}

func TestSetAutopilotLineupsSkipsAnAgentWhoseMarkerExists(t *testing.T) {
	q := newAutopilotQueriesFake()
	q.markerErr = &pgconn.PgError{Code: pgUniqueViolation, ConstraintName: autopilotLineupMarkerIndex}

	res, err := runAutopilotFake(t, q)
	require.NoError(t, err)
	assert.Equal(t, SetAutopilotLineupsResult{AlreadySet: 1}, res)
	assert.Empty(t, q.playsTodayFake.args, "nothing is read after the marker conflict")
}

func TestSetAutopilotLineupsFailsOnScheduleError(t *testing.T) {
	q := newAutopilotQueriesFake()
	q.listFullRosterByAgent = map[int32][]sqlcdb.SimRoster{autopilotTestAgent: {{PlayerID: 1, Slot: string(SlotBN)}}}
	q.getPlayerByID = map[int64]sqlcdb.Player{1: {Position: position(posC)}}
	q.playsTodayFake.err = errors.New("schedule down")

	_, err := runAutopilotFake(t, q)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "list players playing on date: schedule down")
	assert.Empty(t, q.lineupSets)
}

func TestCheckResolvedLineupRejectsAMismatch(t *testing.T) {
	err := checkResolvedLineup(
		map[int64]RosterSlot{1: SlotBN},
		[]ResolvedLineupMove{{PlayerID: 1, FromSlot: SlotBN, ToSlot: SlotUtil}},
		map[int64]RosterSlot{1: SlotC},
	)
	require.ErrorIs(t, err, errAutopilotPlanMismatch)
}

// The activity passes the roster's fixed players to the planner: a
// player with no position (lowest ID in a full C) is never displaced,
// so the C who plays stays on the full BN and nothing is written.
func TestSetAutopilotLineupsNeverDisplacesAPlayerWithoutPosition(t *testing.T) {
	const fixedID, idleC, playingC = 1, 2, 3
	q := newAutopilotQueriesFake()
	roster := []sqlcdb.SimRoster{
		{PlayerID: fixedID, Slot: string(SlotC)},
		{PlayerID: idleC, Slot: string(SlotC)},
		{PlayerID: playingC, Slot: string(SlotBN)},
	}
	q.getPlayerByID = map[int64]sqlcdb.Player{
		fixedID: {}, idleC: {Position: position(posC)}, playingC: {Position: position(posC)},
	}
	// Fill the rest of BN with idle Cs so the swap must go through a
	// full BN's displacement.
	for id := int64(playingC + 1); len(roster) < 2+v1FixedRoster[SlotBN]; id++ {
		roster = append(roster, sqlcdb.SimRoster{PlayerID: id, Slot: string(SlotBN)})
		q.getPlayerByID[id] = sqlcdb.Player{Position: position(posC)}
	}
	q.listFullRosterByAgent = map[int32][]sqlcdb.SimRoster{autopilotTestAgent: roster}
	q.playsToday = map[int64]bool{playingC: true}

	res, err := runAutopilotFake(t, q)
	require.NoError(t, err)
	assert.Equal(t, SetAutopilotLineupsResult{}, res)
	assert.Empty(t, q.lineupSets)
	assert.Empty(t, q.slotWrites)
	assert.Len(t, q.markerCalls, 1)
}
