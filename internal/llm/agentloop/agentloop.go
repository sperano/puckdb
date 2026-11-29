// Package agentloop runs an LLM tool-use conversation loop until the model
// produces a final text reply or a configured round limit is hit.
//
// The package is deliberately DB-, MCP-, and persistence-agnostic: the
// caller supplies a ToolExecutor callback that resolves each tool call
// however it wants (call MCP, query Postgres, run a workflow activity),
// and the caller persists the audit trail / message list returned in
// Result. This is the same loop that lives inside maurice.service.Chat;
// extracting it lets the simulation package consume it on day one and
// lets Maurice migrate to it as a separate follow-up without changing
// behavior.
package agentloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/sperano/puckdb/internal/llm"
)

// DefaultMaxToolRounds is the loop cap when Config.MaxToolRounds is zero or
// negative. It was Maurice's default when the loop was extracted; Maurice
// now always passes its own (maurice.DefaultMaxToolRounds).
const DefaultMaxToolRounds = 10

// maxTokensGrowth multiplies the token budget of a retry after a response
// stopped at its budget (llm.Response.Truncated) with an incomplete tool
// call as its last content block: the model spent the whole budget forming
// that call, so the same budget would cut it again.
const maxTokensGrowth = 2

// ErrToolCallTruncated is returned by Run when a response's last tool call
// is still incomplete after retrying with a growing token budget up to
// Config.MaxTokensCap: the caller's turn/run should fail instead of
// executing a tool call built from partial arguments.
var ErrToolCallTruncated = errors.New("tool call truncated at max tokens")

// ToolExecutor resolves a single tool call.
//
// Returning a non-nil error aborts the loop and Run wraps and returns it.
// To surface a recoverable tool failure to the LLM (so it can react to the
// error in the next round), format the failure into resultJSON and return
// nil — the same pattern maurice uses today.
type ToolExecutor func(ctx context.Context, call llm.ToolCall) (resultJSON string, err error)

// Audit records one tool call and its serialized result, in execution order.
type Audit struct {
	Round  int
	Call   llm.ToolCall
	Result string
}

// Result captures everything the loop produced.
//
// Final is the last *llm.Response observed — either the no-tool-call
// terminating response, or the response from the last round if MaxToolRounds
// was hit while the model was still requesting tools.
//
// Messages is the full conversation slice, including the caller's input plus
// every assistant message and tool-result message appended during the loop.
// Callers that persist messages real-time can diff against the input length;
// callers that persist post-loop can iterate the suffix.
//
// Usage is the sum (llm.Usage.Add) of every round's reported usage. Cache
// fields stay zero for providers that don't report cache accounting
// (OpenAI, Ollama).
type Result struct {
	Final    *llm.Response
	Messages []llm.Message
	Audit    []Audit
	Usage    llm.Usage
	Rounds   int
}

// Config controls a single Run.
type Config struct {
	Tools         []llm.Tool
	MaxToolRounds int
	MaxTokens     int
	Temperature   *float64
	// Effort is every round's llm.Request.Effort, retries included.
	Effort string
	// MaxTokensCap enables the truncated-tool-call retry: when a round's
	// response stops at its token budget with an incomplete tool call as
	// its last block, Run retries that round's completion with
	// maxTokensGrowth times the previous budget, up to MaxTokensCap,
	// before running any tool call from it. Zero (the default) disables
	// the retry, so the loop runs the response's tool calls as returned,
	// as it always did.
	MaxTokensCap int
}

// Run drives the tool-use loop. The caller supplies the initial messages
// (including the system prompt and any prior conversation history). Run
// appends its own messages and returns them in Result.Messages.
//
// Termination conditions, in priority order:
//  1. The model returns a response with no tool calls — return success.
//  2. exec returns a non-nil error — abort and return the wrapped error.
//  3. client.Complete returns an error — abort and return the wrapped error.
//  4. ctx ends between rounds — abort and return ctx.Err().
//  5. The loop has executed Config.MaxToolRounds rounds — return success
//     with the final tool-requesting response in Result.Final and the full
//     audit trail. The caller can decide whether to coerce a final text
//     reply (e.g. by sending a follow-up Complete with no tools).
func Run(ctx context.Context, client llm.Client, messages []llm.Message, exec ToolExecutor, cfg Config) (*Result, error) {
	if cfg.MaxToolRounds <= 0 {
		cfg.MaxToolRounds = DefaultMaxToolRounds
	}

	// Defensive copy — the caller's slice should not be mutated.
	history := append([]llm.Message(nil), messages...)
	var audit []Audit
	var usage llm.Usage
	var lastResp *llm.Response

	for round := 0; round < cfg.MaxToolRounds; round++ {
		// Honor cancellation between rounds. client.Complete and exec are
		// expected to honor ctx themselves, but a misbehaving executor that
		// ignores ctx would otherwise let the loop run unbounded once the
		// caller cancels. The partial result carries the rounds already
		// billed and the audit of the tools they ran, as on every other
		// error path.
		if err := ctx.Err(); err != nil {
			return &Result{
				Final:    lastResp,
				Messages: history,
				Audit:    audit,
				Usage:    usage,
				Rounds:   round,
			}, err
		}

		resp, attemptUsage, err := completeWithBudgetRetry(ctx, client, history, cfg)
		// Bill every attempt's usage, including a discarded truncated one:
		// the provider spent those tokens even though the response is not
		// used.
		usage.Add(&attemptUsage)
		if err != nil {
			// Return partial result so callers can bill accumulated usage from
			// prior rounds (and any attempt of this one) even when this
			// round's completion fails.
			return &Result{
				Final:    lastResp,
				Messages: history,
				Audit:    audit,
				Usage:    usage,
				Rounds:   round,
			}, fmt.Errorf("LLM completion (round %d): %w", round, err)
		}
		lastResp = resp

		if !resp.HasToolCalls() {
			return &Result{
				Final:    resp,
				Messages: history,
				Audit:    audit,
				Usage:    usage,
				Rounds:   round,
			}, nil
		}

		history = append(history, llm.Message{
			Role:      "assistant",
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		for _, tc := range resp.ToolCalls {
			result, err := exec(ctx, tc)
			if err != nil {
				// Return partial result so callers can bill accumulated usage
				// from all rounds including the current one (already accumulated
				// above before entering the tool loop).
				return &Result{
					Final:    lastResp,
					Messages: history,
					Audit:    audit,
					Usage:    usage,
					Rounds:   round,
				}, fmt.Errorf("tool executor %q (round %d): %w", tc.Function.Name, round, err)
			}
			audit = append(audit, Audit{Round: round, Call: tc, Result: result})
			history = append(history, llm.Message{
				Role:       "tool",
				Content:    result,
				ToolCallID: tc.ID,
			})
		}
	}

	return &Result{
		Final:    lastResp,
		Messages: history,
		Audit:    audit,
		Usage:    usage,
		Rounds:   cfg.MaxToolRounds,
	}, nil
}

// completeWithBudgetRetry calls client.Complete, retrying with a larger
// token budget while the response is a truncatedToolCall, up to
// cfg.MaxTokensCap (Config.MaxTokensCap <= 0 disables the retry: the first
// response is returned as-is, truncated tool call included, matching Run's
// behavior before the retry existed). It returns the usable response and
// the summed usage of every attempt it made, or ErrToolCallTruncated if the
// last attempt, at or above the cap, is still a truncated tool call.
func completeWithBudgetRetry(ctx context.Context, client llm.Client, history []llm.Message, cfg Config) (*llm.Response, llm.Usage, error) {
	budget := cfg.MaxTokens
	var usage llm.Usage
	for {
		resp, err := client.Complete(ctx, &llm.Request{
			Messages:    history,
			Tools:       cfg.Tools,
			MaxTokens:   budget,
			Temperature: cfg.Temperature,
			Effort:      cfg.Effort,
		})
		if err != nil {
			return nil, usage, err
		}
		usage.Add(resp.Usage)
		if cfg.MaxTokensCap <= 0 || !truncatedToolCall(resp) {
			return resp, usage, nil
		}
		if budget >= cfg.MaxTokensCap {
			return nil, usage, fmt.Errorf("%w: budget %d", ErrToolCallTruncated, budget)
		}
		// max(budget, 1) so a zero Config.MaxTokens (its zero value) still
		// grows the budget on each retry instead of repeating the same
		// request forever.
		budget = min(max(budget, 1)*maxTokensGrowth, cfg.MaxTokensCap)
	}
}

// truncatedToolCall reports whether resp stopped at its token budget
// (llm.Response.Truncated) with an incomplete tool call as its last content
// block: the model spent the budget mid-call, so the call's arguments
// stopped short of valid JSON. A response that stopped at its budget right
// after fully forming its last tool call is not truncated by this
// definition — its arguments parse as complete JSON — so it runs normally.
func truncatedToolCall(resp *llm.Response) bool {
	if !resp.Truncated() || !resp.HasToolCalls() {
		return false
	}
	last := resp.ToolCalls[len(resp.ToolCalls)-1]
	return !json.Valid([]byte(last.Function.Arguments))
}
