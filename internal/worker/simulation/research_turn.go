package simulation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"
	"github.com/sperano/puckdb/internal/llm"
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
// calls, so research-only rounds never take an action round: each round
// holding an admitted research call spends at least one of those calls,
// and once they are spent the research tools are withheld from the
// model's next requests (withResearchGate), so it is left with the
// action tools and the action rounds. Without research nothing is
// enforced here: the loop's round cap alone bounds the turn, as before.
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
// maxActionRounds rounds; round reports the current round (nil: the
// turn's loop sets it, see useRound).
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

// useRound sets how the budget numbers the turn's rounds: the loop
// running the turn knows (turnLoop).
func (b *turnBudget) useRound(round func() int) { b.round = round }

// researchSpent reports whether the turn's research calls are used up.
func (b *turnBudget) researchSpent() bool {
	return b.researchCalls >= MaxResearchCallsPerTurn
}

// admitResearch counts a research call, refusing it past the turn's
// budget.
func (b *turnBudget) admitResearch() error {
	if b.researchSpent() {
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

// researchQueryFailed is the tool result of a failed research query: the
// cause (a database error) never reaches the model or the result column.
const researchQueryFailed = "error: research query failed; try again later in the turn or carry on without it"

// Failure kinds a failed research query stores in failure_reason, which
// the GraphQL sim turn feed serves: a bounded label, never the database
// error's text (the full error goes to the log).
const (
	researchFailureKind         = "research query failed"
	researchFailureKindCanceled = researchFailureKind + ": canceled"
	researchFailureKindTimeout  = researchFailureKind + ": timeout"
	researchFailureKindSQLState = researchFailureKind + ": SQLSTATE "
)

// researchFailureReason is the failure_reason of a failed research query:
// its cancellation, timeout or SQLSTATE, else researchFailureKind.
func researchFailureReason(err error) string {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, context.Canceled):
		return researchFailureKindCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return researchFailureKindTimeout
	case errors.As(err, &pgErr):
		return researchFailureKindSQLState + pgErr.Code
	default:
		return researchFailureKind
	}
}

// execute answers one research call, filling capture's outcome and
// result. An argument error (or the spent budget) is a
// validation_rejected call the model can correct; a failed query is an
// unhandled one, answered with researchQueryFailed, its failure_reason a
// bounded kind (researchFailureReason) and its error logged. Neither
// aborts the turn.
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
		// The executor also runs outside an activity context, so it logs
		// through zerolog rather than activity.GetLogger.
		log.Warn().Err(err).Str("tool", act.ToolName()).Str("provider", t.agentCfg.Provider).
			Str("model", t.agentCfg.Model).Msg("simulation: research query failed")
		t.reject(capture, metrics.SimFailureToolUseFailure, ToolCallOutcomeUnhandled, errors.New(researchFailureReason(err)))
		capture.Result = researchQueryFailed
		return capture.Result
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

// withResearchGate returns the client a research turn's loop calls:
// once the turn's research budget is spent, each request leaves the
// research tools out, so a model that kept researching would not spend
// the loop's remaining rounds, which are the action rounds, on refused
// calls. A research call the model still makes without the tool being
// offered is refused like any spent-budget call. Outside a research pool
// it returns inner unchanged.
func withResearchGate(inner llm.Client, budget *turnBudget) llm.Client {
	if !budget.enabled {
		return inner
	}
	return researchGateClient{inner: inner, budget: budget}
}

type researchGateClient struct {
	inner  llm.Client
	budget *turnBudget
}

func (c researchGateClient) Complete(ctx context.Context, req *llm.Request) (*llm.Response, error) {
	if c.budget.researchSpent() {
		gated := *req
		gated.Tools = withoutResearchTools(req.Tools)
		req = &gated
	}
	return c.inner.Complete(ctx, req)
}

// withoutResearchTools returns tools without the research tools, the
// cache boundary on the new last tool. tools is not modified.
func withoutResearchTools(tools []llm.Tool) []llm.Tool {
	out := make([]llm.Tool, 0, len(tools))
	for _, t := range tools {
		if IsResearchTool(t.Function.Name) {
			continue
		}
		t.Cacheable = false
		out = append(out, t)
	}
	return markCacheBoundary(out)
}
