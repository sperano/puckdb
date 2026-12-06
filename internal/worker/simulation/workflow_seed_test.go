package simulation

import (
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// A seeded pool drafts in its agents' stored order (LoadPoolState lists
// them by draft_position) and processes each day's turns in the order
// seededOrder derives from the seed and the day's offset in the window.
func (s *SimPoolWorkflowTestSuite) TestSeededPool_KeepsTheDraftOrderAndSeedsTheDailyOrder() {
	t := s.T()
	const poolSeed = 1234
	state := minState()
	seed := int64(poolSeed)
	state.PoolConfig.Seed = &seed
	state.PoolConfig.NumTeams = 4
	state.AgentIDs = []int32{7, 3, 9, 5}
	state.Agents = append(state.Agents, state.Agents...)

	var draftOrder []int32
	s.env.OnActivity(s.acts.RecordDraftOrder, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) { draftOrder = args.Get(1).(RecordDraftOrderInput).AgentIDs }).
		Return(nil)
	var turns []int32
	s.env.OnActivity(s.acts.BuildManageRosterContext, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			turns = append(turns, args.Get(1).(BuildManageRosterContextInput).TurnScope.AgentID)
		}).
		Return(ManageRosterInput{}, nil)
	s.stubActivityResults(state)
	s.stubManageRosterPassThrough()

	s.env.ExecuteWorkflow(SimPoolWorkflow, SimPoolWorkflowInput{PoolID: 1})
	require.True(t, s.env.IsWorkflowCompleted())
	require.NoError(t, s.env.GetWorkflowError())

	require.Equal(t, []int32{7, 3, 9, 5}, draftOrder)
	// seededOrder(ids, 1234, day) for the window's days 0, 1 and 2,
	// pinned by TestSeededOrderGolden's mixing.
	want := []int32{5, 9, 3, 7, 3, 5, 9, 7, 9, 3, 7, 5}
	require.Equal(t, want, turns)
}
