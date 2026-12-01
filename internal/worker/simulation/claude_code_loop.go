package simulation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/llm/agentloop"
	"github.com/sperano/puckdb/internal/metrics"
)

// claudeCodeToolCallsPerRound bounds a claude-code turn's tool calls at
// this many per round of its cap: a model turn may hold several calls,
// and --max-turns bounds only the model turns.
const claudeCodeToolCallsPerRound = 4

// claudeCodeToolCallIDPrefix numbers a claude-code turn's tool calls in
// the audit and transcript (the CLI does not pass its own IDs to the
// MCP server).
const claudeCodeToolCallIDPrefix = "claude-code-"

// claudeCodeDefaultSystemPrompt is the system prompt of a turn whose
// messages carry none (the team-name turn): without --system-prompt the
// CLI would use its own coding-assistant prompt.
const claudeCodeDefaultSystemPrompt = "You manage a team in a fantasy hockey pool simulation. Act only through the tools you are given."

// claudeCodeLoop runs a turn as one `claude -p` run whose only tools are
// the phase's, served by a per-turn MCP server that hands every call to
// the turn's executor.
type claudeCodeLoop struct {
	runner    ClaudeCodeRunner
	agentName string
	timeout   time.Duration
}

func (l claudeCodeLoop) run(ctx context.Context, msgs []llm.Message, exec agentloop.ToolExecutor, cfg turnLoopConfig) turnRun {
	turn := &claudeCodeTurn{exec: exec, maxCalls: cfg.MaxToolRounds * claudeCodeToolCallsPerRound}
	if cfg.budget != nil {
		cfg.budget.useRound(turn.round)
	}
	srv, err := startTurnMCPServer(ctx, cfg.Tools, turn.dispatch)
	if err != nil {
		return turnRun{err: err}
	}
	mcpConfig, err := srv.mcpConfig()
	if err != nil {
		srv.close()
		return turnRun{err: fmt.Errorf("simulation: turn mcp config: %w", err)}
	}
	system, prompt := claudeCodePrompts(msgs)
	start := time.Now()
	out, runErr := l.runner.Run(ctx, ClaudeCodeRequest{
		Model:        cfg.agent.Model,
		SystemPrompt: system,
		Prompt:       prompt,
		MCPConfig:    mcpConfig,
		AllowedTools: claudeCodeAllowedTools(cfg.Tools),
		MaxTurns:     cfg.MaxToolRounds + claudeCodeFinalReplyTurns,
		MaxBudgetUSD: MaxClaudeCodeTurnCostUSD,
		Timeout:      l.timeout,
	})
	latency := time.Since(start)
	srv.close()
	l.observe(cfg.agent, latency, runErr)
	return turn.result(msgs, out, runErr, latency)
}

// observe records the run in the same metrics as an API agent's calls.
func (l claudeCodeLoop) observe(agent AgentConfig, latency time.Duration, err error) {
	metrics.ObserveSimLLMCallDuration(agent.Provider, agent.Model, l.agentName, latency)
	switch {
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded):
		metrics.IncSimLLMFailure(agent.Provider, agent.Model, metrics.SimFailureTimeout)
	default:
		metrics.IncSimLLMFailure(agent.Provider, agent.Model, metrics.SimFailureAPIError)
	}
}

// claudeCodePrompts splits a turn's messages into the system prompt and
// the stdin prompt (the user messages, in order).
func claudeCodePrompts(msgs []llm.Message) (system, prompt string) {
	var user []string
	for _, m := range msgs {
		switch m.Role {
		case "system":
			if system == "" {
				system = m.Content
			}
		case "user":
			user = append(user, m.Content)
		}
	}
	if system == "" {
		system = claudeCodeDefaultSystemPrompt
	}
	return system, strings.Join(user, "\n\n")
}

// claudeCodeAllowedTools lists the tools' full MCP names for
// --allowedTools.
func claudeCodeAllowedTools(tools []llm.Tool) []string {
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = claudeCodeToolPrefix + t.Function.Name
	}
	return names
}

// claudeCodeTurn collects one claude-code turn's tool calls. dispatch is
// only called under the MCP server's lock and never after it closed, so
// the fields need no lock of their own.
type claudeCodeTurn struct {
	exec     agentloop.ToolExecutor
	maxCalls int

	calls      int
	audit      []agentloop.Audit
	transcript []llm.Message
	execErr    error
}

// round numbers the turn's rounds for its budget: each tool call is its
// own round (the MCP server cannot see which calls one model turn made).
func (t *claudeCodeTurn) round() int { return t.calls }

// dispatch runs one call through the executor and records it, or refuses
// it once maxCalls calls ran (unrecorded: it never reached the executor).
func (t *claudeCodeTurn) dispatch(ctx context.Context, name, arguments string) string {
	if t.calls >= t.maxCalls {
		return fmt.Sprintf("%s tool call budget used: at most %d tool calls per turn; reply now", toolErrorPrefix, t.maxCalls)
	}
	call := llm.ToolCall{
		ID:       fmt.Sprintf("%s%d", claudeCodeToolCallIDPrefix, t.calls),
		Type:     "function",
		Function: llm.ToolCallFunction{Name: name, Arguments: arguments},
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
	return result
}

// result assembles the turn's agentloop-shaped result: the calls as one
// assistant message each (so a recorded transcript links each to its
// result), the final text, and one capture carrying the run's usage when
// it reported any; the spend is the cost the CLI reported.
//
// A run that reported nothing (killed at its timeout or with the
// activity) but made tool calls still gets one capture, without usage:
// the model did run, and an aborted turn is written only with a capture
// (recordErroredTurn), so its tool-call rows are kept. Its spend stays
// zero: the CLI never said what it billed.
func (t *claudeCodeTurn) result(msgs []llm.Message, out ClaudeCodeResult, runErr error, latency time.Duration) turnRun {
	messages := append(append([]llm.Message(nil), msgs...), t.transcript...)
	res := &agentloop.Result{Messages: messages, Audit: t.audit, Usage: out.Usage, Rounds: out.NumTurns}
	var captures []roundCapture
	switch {
	case out != (ClaudeCodeResult{}):
		usage := out.Usage
		res.Final = &llm.Response{Content: out.Text, Usage: &usage, FinishReason: out.Subtype}
		if out.Text != "" {
			res.Messages = append(res.Messages, llm.Message{Role: "assistant", Content: out.Text})
		}
		captures = []roundCapture{{Response: res.Final, Latency: latency}}
	case len(t.audit) > 0:
		captures = []roundCapture{{Latency: latency}}
	}
	err := runErr
	if err == nil {
		err = t.execErr
	}
	return turnRun{res: res, captures: captures, spend: TurnSpend{Usage: out.Usage, CostUsd: out.CostUSD}, err: err}
}
