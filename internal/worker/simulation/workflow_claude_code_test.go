package simulation

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// claudeCodeAgentID / apiAgentID are minState's agents, the first made a
// claude-code agent by claudeCodePoolState.
const (
	claudeCodeAgentID int32 = 1
	apiAgentID        int32 = 2
)

// claudeCodePoolState is minState with agent 1 on claude-code and agent 2
// on Anthropic's API, running one day.
func claudeCodePoolState() LoadPoolStateResult {
	state := minState()
	state.PoolConfig.MaxSeasonDays = 1
	state.Agents[0] = AgentConfig{Provider: ProviderClaudeCode, Model: "sonnet"}
	return state
}

// activityRun is where and how one activity attempt ran.
type activityRun struct {
	name             string
	agentID          int32 // 0 for an activity that is not an agent's turn
	taskQueue        string
	heartbeatTimeout time.Duration
}

// recordActivityRuns records every activity start, with the agent of the
// turn activities read from their input.
func (s *SimPoolWorkflowTestSuite) recordActivityRuns() *[]activityRun {
	var runs []activityRun
	s.env.SetOnActivityStartedListener(func(info *activity.Info, _ context.Context, args converter.EncodedValues) {
		run := activityRun{
			name:             info.ActivityType.Name,
			taskQueue:        info.TaskQueue,
			heartbeatTimeout: info.HeartbeatTimeout,
		}
		switch run.name {
		case activityNamePickTeamName:
			var in PickTeamNameInput
			s.Require().NoError(args.Get(&in))
			run.agentID = in.AgentID
		case activityNameDraftPick:
			var in DraftPickInput
			s.Require().NoError(args.Get(&in))
			run.agentID = in.AgentID
		case activityNameManageRoster:
			var in ManageRosterInput
			s.Require().NoError(args.Get(&in))
			run.agentID = in.AgentID
		}
		runs = append(runs, run)
	})
	return &runs
}

// A claude-code agent's turns run on the sim queue with a heartbeat
// timeout; the API agent's turns and every database activity stay on
// the workflow's queue without one.
func (s *SimPoolWorkflowTestSuite) TestClaudeCodeAgentTurns_RunOnSimQueue() {
	t := s.T()
	state := claudeCodePoolState()
	runs := s.recordActivityRuns()
	// The daily context carries the turn's agent into ManageRoster.
	s.env.OnActivity(s.acts.BuildManageRosterContext, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in BuildManageRosterContextInput) (ManageRosterInput, error) {
			return ManageRosterInput{TurnScope: in.TurnScope}, nil
		}).Maybe()
	s.stubActivityResults(state)
	s.stubManageRosterPassThrough()

	s.env.ExecuteWorkflow(SimPoolWorkflow, SimPoolWorkflowInput{PoolID: 1})
	require.True(t, s.env.IsWorkflowCompleted())
	require.NoError(t, s.env.GetWorkflowError())

	var workflowQueue string
	for _, r := range *runs {
		if r.name == activityNameLoadPoolState {
			workflowQueue = r.taskQueue
		}
	}
	require.NotEmpty(t, workflowQueue)
	require.NotEqual(t, shared.TaskQueueSim, workflowQueue)

	turns := map[string]bool{activityNamePickTeamName: true, activityNameDraftPick: true, activityNameManageRoster: true}
	seen := map[activityRun]int{}
	for _, r := range *runs {
		if turns[r.name] {
			seen[r]++
			continue
		}
		assert.Equal(t, workflowQueue, r.taskQueue, "%s", r.name)
	}
	for name := range turns {
		claudeCode := activityRun{name: name, agentID: claudeCodeAgentID,
			taskQueue: shared.TaskQueueSim, heartbeatTimeout: claudeCodeHeartbeatTimeout}
		api := activityRun{name: name, agentID: apiAgentID, taskQueue: workflowQueue}
		assert.Equal(t, 1, seen[claudeCode], "claude-code %s", name)
		assert.Equal(t, 1, seen[api], "api %s", name)
	}
	assert.Len(t, seen, 6, "each turn activity ran once per agent, exactly as above")
}

func TestTurnActivityOptions_ClaudeCodeAgent(t *testing.T) {
	t.Parallel()
	got := turnActivityOptions(AgentConfig{Provider: ProviderClaudeCode, Model: "sonnet"})
	assert.Equal(t, workflow.ActivityOptions{
		TaskQueue:              shared.TaskQueueSim,
		ScheduleToStartTimeout: time.Hour,
		StartToCloseTimeout:    30 * time.Minute,
		HeartbeatTimeout:       time.Minute,
		WaitForCancellation:    true,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    30 * time.Second,
			BackoffCoefficient: 2.0,
			MaximumInterval:    15 * time.Minute,
			MaximumAttempts:    10,
		},
	}, got)
	// The provider is matched like every other provider name.
	assert.Equal(t, got, turnActivityOptions(AgentConfig{Provider: " Claude-Code ", Model: "sonnet"}))
	// The longest turn an agent may configure ends inside the activity.
	assert.Less(t, MaxClaudeCodeTurnTimeout, got.StartToCloseTimeout)
}

func TestTurnActivityOptions_APIAgentKeepsLLMOptions(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"anthropic", "openai", "ollama", "google"} {
		got := turnActivityOptions(AgentConfig{Provider: provider, Model: "m"})
		assert.Equal(t, workflow.ActivityOptions{
			StartToCloseTimeout: 5 * time.Minute,
			WaitForCancellation: true,
			RetryPolicy: &temporal.RetryPolicy{
				InitialInterval:    2 * time.Second,
				BackoffCoefficient: 2.0,
				MaximumInterval:    time.Minute,
				MaximumAttempts:    2,
			},
		}, got, provider)
	}
}
