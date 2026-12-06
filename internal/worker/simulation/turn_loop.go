package simulation

import (
	"context"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/llm/agentloop"
)

// turnLoop runs one turn's model work: the tool-use conversation of the
// team-name, draft and daily activities. An API agent runs agentloop.Run
// over its llm.Client (apiLoop); a claude-code agent runs `claude -p`
// (claudeCodeLoop); a baseline agent runs its policy (baselineLoop). Either way exec validates and records every tool
// call, so the activities' checks, executors and commits are shared.
type turnLoop interface {
	run(ctx context.Context, msgs []llm.Message, exec agentloop.ToolExecutor, cfg turnLoopConfig) turnRun
}

// turnLoopConfig is one turn's loop settings. MaxToolRounds is the
// phase's round cap (turnBudget.roundCap in a draft or daily turn).
type turnLoopConfig struct {
	agentloop.Config
	agent AgentConfig
	// budget is the draft or daily turn's research budget, nil in a
	// team-name turn. The loop tells it how to number the turn's rounds.
	budget *turnBudget
	// input is the turn's structured input, read by a baselineLoop only.
	input turnInput
}

// turnRun is what a turn's loop produced: the agentloop-shaped result
// (nil when the loop never ran), one capture per billed model call (or
// one per claude-code run), what the turn cost, and the loop's error.
type turnRun struct {
	res      *agentloop.Result
	captures []roundCapture
	spend    TurnSpend
	err      error
}

// apiLoop runs agentloop.Run over an API client, recording each round's
// response and latency and pricing the turn from the pricing table.
type apiLoop struct {
	client llm.Client
}

func (l apiLoop) run(ctx context.Context, msgs []llm.Message, exec agentloop.ToolExecutor, cfg turnLoopConfig) turnRun {
	recorder := newLatencyRecordingClient(l.client)
	var client llm.Client = recorder
	if cfg.budget != nil {
		cfg.budget.useRound(latencyRound(recorder))
		client = withResearchGate(recorder, cfg.budget)
	}
	res, err := agentloop.Run(ctx, client, msgs, exec, cfg.Config)
	captures := recorder.Captures()
	return turnRun{res: res, captures: captures, spend: turnSpendOf(cfg.agent, captures), err: err}
}
