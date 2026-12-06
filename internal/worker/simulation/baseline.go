package simulation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/llm/agentloop"
)

// ProviderBaseline is the agent provider whose turns run a deterministic
// baseline policy instead of a model (wiki puckdb/simulation.md >
// "Baseline policies"). The agent's model names the policy. A baseline
// turn calls no model, costs nothing and reads nothing but the turn's
// input, which the activities build from data before the turn's cutoff;
// its actions go through the same tool executors, so the same validators
// enforce the league's rules.
const ProviderBaseline = "baseline"

// BaselinePolicy is a baseline agent's model: the policy its turns run.
type BaselinePolicy string

const (
	// BaselineBestAvailable drafts the best-ranked available player at
	// the position of greatest remaining starter need, then holds its
	// roster: no adds, no drops.
	BaselineBestAvailable BaselinePolicy = "best-available"
	// BaselineStreamer drafts like BaselineBestAvailable, then streams
	// skaters: at most one add a turn, the free agent with the most games
	// over the next 7 days, dropping a non-core bench skater with fewer.
	BaselineStreamer BaselinePolicy = "streamer"
	// BaselinePuntGoalies drafts skaters only and never adds a goalie,
	// conceding W and GAA for the top GA rank (no goalie time, no goals
	// against) and skater depth; otherwise it holds its roster.
	BaselinePuntGoalies BaselinePolicy = "punt-goalies"
)

// baselinePolicies lists every policy, in the order errors name them.
var baselinePolicies = []BaselinePolicy{BaselineBestAvailable, BaselineStreamer, BaselinePuntGoalies}

// ErrUnknownBaselinePolicy marks a baseline agent model that names no
// policy.
var ErrUnknownBaselinePolicy = errors.New("unknown baseline policy")

// ParseBaselinePolicy returns the policy a baseline agent's model names.
func ParseBaselinePolicy(model string) (BaselinePolicy, error) {
	p := BaselinePolicy(strings.TrimSpace(model))
	if slices.Contains(baselinePolicies, p) {
		return p, nil
	}
	names := make([]string, len(baselinePolicies))
	for i, known := range baselinePolicies {
		names[i] = string(known)
	}
	return "", fmt.Errorf("%w %q: want one of %s", ErrUnknownBaselinePolicy, model, strings.Join(names, ", "))
}

// isBaselineProvider reports whether provider names ProviderBaseline.
func isBaselineProvider(provider string) bool {
	return canonicalProviderName(provider) == ProviderBaseline
}

// newBaselineAgent builds a baseline agent: the prompts and tool lists of
// any agent (the activities read its tool lists), and a baselineLoop
// instead of a client.
func newBaselineAgent(agentID int32, agent AgentConfig, numTeams int) (*Agent, error) {
	policy, err := ParseBaselinePolicy(agent.Model)
	if err != nil {
		return nil, fmt.Errorf("simulation: agent #%d: %w", agentID, err)
	}
	a := newAgentPrompts(agentID, agent, numTeams)
	a.loop = baselineLoop{agentID: agentID, policy: policy}
	return a, nil
}

// turnInput is the structured input of the turn a loop runs, set by the
// activity running it; exactly one field is set. Only a baselineLoop
// reads it: a model reads the messages rendered from it.
type turnInput struct {
	teamName *PickTeamNameInput
	draft    *DraftPickInput
	daily    *ManageRosterInput
}

// baselineToolCallIDPrefix numbers a baseline turn's tool calls in the
// audit and transcript.
const baselineToolCallIDPrefix = "baseline-"

// baselineLoop runs one turn of a deterministic policy: it issues the
// policy's tool calls, one per round, through the turn's executor and
// reports no usage and no spend.
type baselineLoop struct {
	agentID int32
	policy  BaselinePolicy
}

func (l baselineLoop) run(ctx context.Context, msgs []llm.Message, exec agentloop.ToolExecutor, cfg turnLoopConfig) turnRun {
	turn := &baselineTurn{exec: exec, maxCalls: cfg.MaxToolRounds}
	if cfg.budget != nil {
		cfg.budget.useRound(turn.round)
	}
	var summary string
	switch in := cfg.input; {
	case in.teamName != nil:
		summary = baselineTeamNameTurn(ctx, turn, l.agentID, l.policy)
	case in.draft != nil:
		summary = baselineDraftTurn(ctx, turn, l.policy, *in.draft)
	case in.daily != nil:
		summary = baselineDailyTurn(ctx, turn, l.policy, *in.daily)
	default:
		return turnRun{err: errors.New("simulation: baseline turn without input")}
	}
	return turn.result(msgs, summary)
}

// baselineTurn collects one baseline turn's tool calls.
type baselineTurn struct {
	exec     agentloop.ToolExecutor
	maxCalls int

	calls      int
	audit      []agentloop.Audit
	transcript []llm.Message
	execErr    error
}

// round numbers the turn's rounds for its budget: one call per round.
func (t *baselineTurn) round() int { return t.calls }

// errBaselineCallBudget marks a policy call past the phase's round cap: a
// policy bug, never sent to the executor.
var errBaselineCallBudget = errors.New("simulation: baseline policy exceeded the turn's tool rounds")

// call runs one tool call through the executor and reports whether it was
// accepted (its result is not a tool error).
func (t *baselineTurn) call(ctx context.Context, name string, args any) bool {
	if t.calls >= t.maxCalls {
		t.execErr = errors.Join(t.execErr, fmt.Errorf("%w: %s", errBaselineCallBudget, name))
		return false
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.execErr = errors.Join(t.execErr, fmt.Errorf("simulation: baseline %s arguments: %w", name, err))
		return false
	}
	call := llm.ToolCall{
		ID:       fmt.Sprintf("%s%d", baselineToolCallIDPrefix, t.calls),
		Type:     "function",
		Function: llm.ToolCallFunction{Name: name, Arguments: string(raw)},
	}
	result, err := t.exec(ctx, call)
	if err != nil {
		t.execErr = errors.Join(t.execErr, fmt.Errorf("tool executor %q: %w", name, err))
		result = fmt.Sprintf("%s %v", toolErrorPrefix, err)
	}
	t.audit = append(t.audit, agentloop.Audit{Round: t.calls, Call: call, Result: result})
	t.transcript = append(t.transcript,
		llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call}},
		llm.Message{Role: "tool", Content: result, ToolCallID: call.ID},
	)
	t.calls++
	return err == nil && !strings.HasPrefix(result, toolErrorPrefix)
}

// result assembles the turn's agentloop-shaped result: each call as its
// own assistant message, the policy's summary as the final text, and one
// capture without usage (a baseline turn bills nothing), so the turn
// telemetry has its round.
func (t *baselineTurn) result(msgs []llm.Message, summary string) turnRun {
	messages := append(append([]llm.Message(nil), msgs...), t.transcript...)
	final := &llm.Response{Content: summary, FinishReason: "stop", Usage: &llm.Usage{}}
	messages = append(messages, llm.Message{Role: "assistant", Content: summary})
	res := &agentloop.Result{Final: final, Messages: messages, Audit: t.audit, Rounds: t.calls}
	return turnRun{res: res, captures: []roundCapture{{Response: final}}, err: t.execErr}
}

// baselineTeamNameTitle is each policy's team name, before the agent ID
// that keeps two agents of one policy apart.
var baselineTeamNameTitle = map[BaselinePolicy]string{
	BaselineBestAvailable: "Best Available",
	BaselineStreamer:      "Streamers",
	BaselinePuntGoalies:   "Goalie Punters",
}

// baselineTeamNameTurn names the team after its policy and agent ID; the
// summary is the policy name.
func baselineTeamNameTurn(ctx context.Context, turn *baselineTurn, agentID int32, policy BaselinePolicy) string {
	turn.call(ctx, ToolSetTeamName, SetTeamNameArgs{
		Name:    fmt.Sprintf("%s #%d", baselineTeamNameTitle[policy], agentID),
		Summary: string(policy),
	})
	return fmt.Sprintf("baseline %s: team named", policy)
}
