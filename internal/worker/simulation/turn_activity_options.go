package simulation

import (
	"time"

	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// Activity options of a claude-code agent's turns: a whole `claude -p`
// run per activity (its own timeout, at most MaxClaudeCodeTurnTimeout,
// ends before claudeCodeActivityTimeout), heartbeating while it runs, a
// turn left unstarted for claudeCodeScheduleToStartTimeout (no sim
// worker polling TaskQueueSim) failing instead of waiting forever, and
// enough attempts for a usage limit to reset (each rate-limited attempt
// sets its own next retry delay, see claudeCodeRetryError).
const (
	claudeCodeActivityTimeout        = 30 * time.Minute
	claudeCodeScheduleToStartTimeout = time.Hour
	claudeCodeHeartbeatTimeout       = time.Minute
	claudeCodeRetryInitial           = 30 * time.Second
	claudeCodeRetryMaxInterval       = 15 * time.Minute
	claudeCodeRetryMaximumAttempt    = 10
)

// turnActivityOptions are the options of one agent's turn activity
// (PickTeamName, DraftPick, ManageRoster), chosen from the agent config
// the workflow loaded: llmActivityOptions for an API agent; for a
// claude-code agent, claudeCodeActivityOptions on TaskQueueSim.
func turnActivityOptions(agent AgentConfig) workflow.ActivityOptions {
	if isClaudeCodeProvider(agent.Provider) {
		return claudeCodeActivityOptions()
	}
	return llmActivityOptions()
}

// claudeCodeActivityOptions run a claude-code turn on TaskQueueSim.
func claudeCodeActivityOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		TaskQueue:              shared.TaskQueueSim,
		ScheduleToStartTimeout: claudeCodeScheduleToStartTimeout,
		StartToCloseTimeout:    claudeCodeActivityTimeout,
		HeartbeatTimeout:       claudeCodeHeartbeatTimeout,
		WaitForCancellation:    true,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    claudeCodeRetryInitial,
			BackoffCoefficient: 2.0,
			MaximumInterval:    claudeCodeRetryMaxInterval,
			MaximumAttempts:    claudeCodeRetryMaximumAttempt,
		},
	}
}
