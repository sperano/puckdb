package maurice

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/sperano/puckdb/internal/llm"
	"github.com/sperano/puckdb/internal/llm/agentloop"
)

// maxFinalAnswerAttempts is how many completions a turn's final answer gets
// in total: the first final response (the loop's terminating response or the
// forced final answer) and then retries without tools (nudgedFinalAnswer)
// while the answer has no text.
const maxFinalAnswerAttempts = 3

// emptyAnswerNudge is the trailing instruction of each retry a turn gets
// when its final response has no text (nudgedFinalAnswer).
const emptyAnswerNudge = "Your last response contained no text. Using the information gathered above, " +
	"write your answer to my last question now, as text for me to read, in the language I asked it in. " +
	"Do not call tools and do not leave the response empty."

// answerTokensGrowth multiplies the token budget of a retry after a reply
// with no text that stopped at its budget (FinishReasonMaxTokens): the model
// spent it all, typically on thinking, so the same budget would end the same
// way.
const answerTokensGrowth = 2

// maxAnswerTokens caps the token budget a truncated empty reply's or a
// truncated tool call's retries may grow to: one growth step above
// DefaultMaxTokens, within the output limit of every model in the Maurice
// model list. A configured budget at or above it is never grown.
const maxAnswerTokens = answerTokensGrowth * DefaultMaxTokens

// ErrEmptyAnswer fails a turn whose final response had no text in every one
// of its maxFinalAnswerAttempts attempts, the last one not cut off at its
// token budget.
var ErrEmptyAnswer = errors.New("LLM returned no answer text")

// ErrAnswerTruncated fails a turn whose final response had no text and
// stopped at its token budget on the last attempt or at maxAnswerTokens.
var ErrAnswerTruncated = errors.New("LLM answer ran out of tokens before any text")

// finalAnswer returns the turn's answer. A terminating response with no tool
// calls is the final answer; a max-rounds termination, where res.Final still
// requests tools, forces one more completion (forcedFinalAnswer). While the
// answer has no text, completions without tools ask for it
// (nudgedFinalAnswer), up to maxFinalAnswerAttempts attempts in all; the tool
// chain never runs again. A reply with no text that stopped at its token
// budget gets a retry with answerTokensGrowth times that budget, up to
// maxAnswerTokens. When no attempt has text the turn fails instead of
// succeeding with no content: as ErrorClassAnswerTruncated when the last
// reply was cut off (or was at maxAnswerTokens already), else as
// ErrorClassEmptyAnswer.
func (s *service) finalAnswer(ctx context.Context, convID string, res *agentloop.Result, rec *turnRecorder) (string, error) {
	resp := res.Final
	if resp == nil || resp.HasToolCalls() {
		forced, err := s.forcedFinalAnswer(ctx, convID, res.Messages, rec)
		if err != nil {
			return "", err
		}
		resp = forced
	}
	budget := s.maxTokens
	for attempt := 1; ; attempt++ {
		if hasAnswer(convID, attempt, resp) {
			return resp.Content, nil
		}
		truncated := resp.Truncated()
		if attempt == maxFinalAnswerAttempts || (truncated && budget >= maxAnswerTokens) {
			return "", noAnswerError(truncated)
		}
		if truncated {
			budget = min(budget*answerTokensGrowth, maxAnswerTokens)
		}
		nudged, err := s.nudgedFinalAnswer(ctx, res.Messages, budget, rec)
		if err != nil {
			return "", err
		}
		resp = nudged
	}
}

// noAnswerError is the classified failure of a turn whose last final answer
// attempt had no text; truncated reports whether it stopped at its budget.
func noAnswerError(truncated bool) error {
	if truncated {
		return classify(ErrorClassAnswerTruncated, ErrAnswerTruncated)
	}
	return classify(ErrorClassEmptyAnswer, ErrEmptyAnswer)
}

// hasAnswer reports whether resp, the final answer's attempt-th attempt,
// carries answer text, logging why not, with the stop reason and the
// attempt, when it does not, and warning of an answer cut off at MaxTokens.
func hasAnswer(convID string, attempt int, resp *llm.Response) bool {
	if strings.TrimSpace(resp.Content) == "" {
		evt := log.Warn().Str("conversation", convID).Str("finish_reason", resp.FinishReason).
			Int("tool_calls", len(resp.ToolCalls)).Int("attempt", attempt).
			Int("max_attempts", maxFinalAnswerAttempts)
		if resp.Usage != nil {
			evt = evt.Int("completion_tokens", resp.Usage.CompletionTokens)
		}
		evt.Msg("LLM final response has no text")
		return false
	}
	if resp.Truncated() {
		log.Warn().Str("conversation", convID).Str("finish_reason", resp.FinishReason).
			Msg("LLM final response cut off at max tokens")
	}
	log.Debug().Str("conversation", convID).Str("content", truncateLog(resp.Content, maxLogMessageLen)).Msg("LLM final response")
	return true
}

// forcedFinalAnswer asks for a text answer without tools after the tool
// rounds ran out. messages is the loop's whole request history, so the call
// records the last round's tool calls and results as turn messages before the
// answer, and is recorded as CallForcedFinal. It runs at the final-answer
// effort: the answer is to be written from the results, not reasoned further.
func (s *service) forcedFinalAnswer(ctx context.Context, convID string, messages []llm.Message, rec *turnRecorder) (*llm.Response, error) {
	log.Warn().Str("conversation", convID).Int("max_rounds", s.maxToolRounds).Msg("tool rounds exhausted, forcing final response without tools")
	rec.nextCallIsForcedFinal()
	resp, err := rec.Complete(ctx, &llm.Request{Messages: messages, MaxTokens: s.maxTokens, Effort: s.finalAnswerEffort})
	if err != nil {
		return nil, fmt.Errorf("LLM forced final completion: %w", err)
	}
	return resp, nil
}

// nudgedFinalAnswer retries an empty final answer, without tools, with
// maxTokens as its budget and the final-answer effort, sending the loop's request history followed by
// emptyAnswerNudge. The empty
// response itself is left out: a provider may reject an assistant message
// without content. The call is recorded as CallForcedFinal with the nudge as
// its instruction, so the nudge never becomes a turn message.
func (s *service) nudgedFinalAnswer(ctx context.Context, messages []llm.Message, maxTokens int, rec *turnRecorder) (*llm.Response, error) {
	rec.nextCallIsForcedFinal()
	resp, err := rec.completeWithInstruction(ctx, messages, emptyAnswerNudge, maxTokens, s.finalAnswerEffort)
	if err != nil {
		return nil, fmt.Errorf("LLM empty answer retry: %w", err)
	}
	return resp, nil
}
