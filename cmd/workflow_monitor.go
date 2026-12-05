package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/graph/model"
)

// monitorConfig groups the workflow monitor's polling knobs. Production paths use defaultMonitorConfig; tests
// shrink the delays to keep polling loops fast.
type monitorConfig struct {
	startupDelay time.Duration
	pollInterval time.Duration
	maxBackoff   time.Duration
	maxFailures  int
}

func defaultMonitorConfig() monitorConfig {
	return monitorConfig{
		startupDelay: config.DefaultWorkflowStartupDelay,
		pollInterval: config.DefaultWorkflowPollInterval,
		maxBackoff:   config.MaxWorkflowPollBackoff,
		maxFailures:  config.MaxConsecutiveQueryFailures,
	}
}

// pollDelay returns the poll interval, backing off exponentially on consecutive failures.
func (c monitorConfig) pollDelay(consecutiveFailures int) time.Duration {
	if consecutiveFailures == 0 {
		return c.pollInterval
	}
	delay := c.pollInterval << consecutiveFailures
	if delay > c.maxBackoff {
		return c.maxBackoff
	}
	return delay
}

// runnerPollState tracks one monitored workflow's consecutive query
// failures.
type runnerPollState struct {
	consecutiveFailures int
}

// recordFailure increments the counter and reports whether the
// consecutive-failure limit has been reached.
func (s *runnerPollState) recordFailure(limit int) bool {
	s.consecutiveFailures++
	return s.consecutiveFailures >= limit
}

// recordSuccess resets the failure counter.
func (s *runnerPollState) recordSuccess() {
	s.consecutiveFailures = 0
}

// classifyWorkflowStatus is the single source of truth for which Temporal
// workflow statuses are terminal. It returns terminal=false while the
// workflow should keep being polled; for terminal statuses, err is nil only
// for COMPLETED.
func classifyWorkflowStatus(status *WorkflowStatus) (terminal bool, err error) {
	switch status.Result.Status {
	case model.TemporalWorkflowStatusCompleted:
		return true, nil
	case model.TemporalWorkflowStatusFailed:
		if status.Result.FailureReason != nil {
			return true, fmt.Errorf("workflow failed: %s", *status.Result.FailureReason)
		}
		return true, fmt.Errorf("workflow failed")
	case model.TemporalWorkflowStatusCanceled:
		return true, fmt.Errorf("workflow was canceled")
	case model.TemporalWorkflowStatusTerminated:
		return true, fmt.Errorf("workflow was terminated")
	case model.TemporalWorkflowStatusTimedOut:
		return true, fmt.Errorf("workflow timed out")
	case model.TemporalWorkflowStatusRunning, model.TemporalWorkflowStatusContinuedAsNew:
		return false, nil
	case model.TemporalWorkflowStatusUnspecified:
		// Workflow might not have started yet or doesn't exist.
		log.Debug().Msg("Workflow status unspecified")
		return false, nil
	default:
		log.Debug().Str("status", string(status.Result.Status)).Msg("Unknown workflow status, continuing to poll")
		return false, nil
	}
}

// monitorWorkflow polls a single workflow's status until it reaches a
// terminal state, showing it on view.
func (c monitorConfig) monitorWorkflow(ctx context.Context, view progressView, getStatus statusFetcher, wt workflowType) error {
	// Wait briefly for workflow to start and register query handlers
	time.Sleep(c.startupDelay)

	var state runnerPollState

	for {
		status, err := getStatus(ctx)
		if err != nil {
			if state.recordFailure(c.maxFailures) {
				view.Cancel()
				return fmt.Errorf("workflow query failed %d times consecutively: %w", state.consecutiveFailures, err)
			}
			view.PrintAbove(func() {
				log.Warn().Err(err).Int("attempt", state.consecutiveFailures).Msg("Failed to get status, retrying...")
			})
		} else {
			state.recordSuccess()
			view.SetStatus(formatStatusMessage(status, wt), yahooWarning(status))

			if terminal, terminalErr := classifyWorkflowStatus(status); terminal {
				if terminalErr == nil {
					view.Stop()
					return nil
				}
				view.Cancel()
				return terminalErr
			}
		}

		select {
		case <-ctx.Done():
			view.Cancel()
			return ctx.Err()
		case <-time.After(c.pollDelay(state.consecutiveFailures)):
		}
	}
}
