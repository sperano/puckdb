package simulation

import (
	"context"
	"fmt"

	"github.com/sperano/puckdb/internal/metrics"
)

// turnBudget enforces a research-enabled turn's two budgets (wiki
// puckdb/simulation.md > "Research tools"):
//
//   - actions: the rounds holding an action call (any tool that is not a
//     research tool) stay capped at the phase's usual round cap, so a
//     turn acts no more than it does without research;
//   - research: at most MaxResearchCallsPerTurn research calls.
//
// The loop's round cap (roundCap) is the action cap plus the research
// calls, so research-only rounds never take an action round. Without
// research nothing is enforced here: the loop's round cap alone bounds
// the turn, as before.
type turnBudget struct {
	enabled         bool
	maxActionRounds int
	// round returns the 0-based index of the round the current call
	// belongs to.
	round func() int

	actionRounds    int
	lastActionRound int
	researchCalls   int
}

// newTurnBudget builds the budget of a turn whose phase allows
// maxActionRounds rounds; round reports the current round.
func newTurnBudget(research bool, maxActionRounds int, round func() int) *turnBudget {
	return &turnBudget{enabled: research, maxActionRounds: maxActionRounds, round: round, lastActionRound: -1}
}

// roundCap is the turn's agent-loop round cap.
func (b *turnBudget) roundCap() int {
	if b.enabled {
		return b.maxActionRounds + MaxResearchCallsPerTurn
	}
	return b.maxActionRounds
}

// admitAction counts an action call's round, refusing it once
// maxActionRounds earlier rounds held an action.
func (b *turnBudget) admitAction() error {
	if !b.enabled {
		return nil
	}
	r := b.round()
	if r == b.lastActionRound {
		return nil
	}
	if b.actionRounds >= b.maxActionRounds {
		return fmt.Errorf("action round budget used: actions are accepted in at most %d rounds of a turn", b.maxActionRounds)
	}
	b.actionRounds++
	b.lastActionRound = r
	return nil
}

// admitResearch counts a research call, refusing it past the turn's
// budget.
func (b *turnBudget) admitResearch() error {
	if b.researchCalls >= MaxResearchCallsPerTurn {
		return fmt.Errorf("research budget used: at most %d research calls per turn; act or reply now", MaxResearchCallsPerTurn)
	}
	b.researchCalls++
	return nil
}

// researchTurn runs the research calls of one turn.
type researchTurn struct {
	r        researcher
	budget   *turnBudget
	agentCfg AgentConfig
}

// execute answers one research call, filling capture's outcome and
// result. An argument error (or the spent budget) is a
// validation_rejected call the model can correct; a failed query is an
// unhandled one, whose cause is kept in failure_reason. Neither aborts
// the turn.
func (t *researchTurn) execute(ctx context.Context, act researchAction, capture *ToolCallCapture) string {
	if err := t.budget.admitResearch(); err != nil {
		return t.reject(capture, metrics.SimFailureValidation, ToolCallOutcomeValidationRejected, err)
	}
	result, err := t.r.run(ctx, act)
	switch {
	case err == nil:
		capture.Outcome = ToolCallOutcomeAccepted
		capture.Result = result
		return result
	case isResearchArgError(err):
		return t.reject(capture, metrics.SimFailureValidation, ToolCallOutcomeValidationRejected, err)
	default:
		return t.reject(capture, metrics.SimFailureToolUseFailure, ToolCallOutcomeUnhandled, err)
	}
}

func (t *researchTurn) reject(capture *ToolCallCapture, reason string, outcome ToolCallOutcome, err error) string {
	metrics.IncSimLLMFailure(t.agentCfg.Provider, t.agentCfg.Model, reason)
	capture.Outcome = outcome
	capture.FailureReason = err.Error()
	capture.Result = "error: " + err.Error()
	return capture.Result
}

// dailyResearcher is the researcher of a daily turn: free agents and
// availability from the turn's working state, so a player added earlier
// in the turn is no longer listed as a free agent.
func dailyResearcher(q researchQueries, in ManageRosterInput, work *dailyWorkingState) researcher {
	return researcher{
		q: q, season: int32(in.PoolConfig.Season), asOf: in.SimDate,
		freeAgents: func() []int64 { return sortedIDs(work.fa.FreeAgents) },
		availability: func(id int64) string {
			if _, ok := work.roster.Placements[id]; ok {
				return availabilityYours
			}
			if _, ok := work.pendingClaims[id]; ok {
				return availabilityPendingClaim
			}
			if _, ok := work.fa.FreeAgents[id]; ok {
				return availabilityFreeAgent
			}
			if _, ok := work.fa.OnWaivers[id]; ok {
				return availabilityOnWaivers
			}
			return availabilityUnavailable
		},
	}
}

// draftResearcher is the researcher of a draft pick: a player is
// available when draft_player would accept them. The draft does not
// offer free_agents.
func draftResearcher(q researchQueries, in DraftPickInput, available map[int64]struct{}) researcher {
	return researcher{
		q: q, season: int32(in.PoolConfig.Season), asOf: in.SimDate,
		availability: func(id int64) string {
			if _, ok := available[id]; ok {
				return availabilityAvailable
			}
			return availabilityUnavailable
		},
	}
}

// newResearchTurn returns the research runner of a turn, nil in a pool
// without research tools.
func newResearchTurn(enabled bool, r researcher, budget *turnBudget, agentCfg AgentConfig) *researchTurn {
	if !enabled {
		return nil
	}
	return &researchTurn{r: r, budget: budget, agentCfg: agentCfg}
}

// latencyRound returns the index of the recorder's current round: the
// executor runs after the round's completion was recorded.
func latencyRound(rec *latencyRecordingClient) func() int {
	return func() int { return len(rec.Captures()) - 1 }
}
