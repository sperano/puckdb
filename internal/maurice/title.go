package maurice

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/rs/zerolog/log"

	"github.com/sperano/puckdb/internal/llm"
)

const (
	titleGenerationHint = "Summarize this conversation in 5 words or fewer. Reply with only the title, no quotes."
	// titleMaxTokens caps the title completion, thinking included: models
	// with adaptive thinking think before the text even at low effort, and a
	// budget of 20 tokens left the reply cut off with no text at all.
	titleMaxTokens = 1024
	// fallbackTitleMaxRunes bounds the first-message title a new
	// conversation starts with, until the summary title replaces it.
	fallbackTitleMaxRunes = 60
	// summaryTitleMaxRunes bounds a summary title, should the model ignore
	// the five-word instruction.
	summaryTitleMaxRunes = 80
	// titleEllipsis marks a title cut short.
	titleEllipsis = "…"
	// titleQuotes are stripped around a summary title.
	titleQuotes = "\"'“”‘’«» "
	// titleGenTimeout caps how long a detached title generation may run before
	// its context is cancelled.
	titleGenTimeout = 30 * time.Second
)

// titleJob is the first exchange of a new conversation, with the stored IDs
// of its two messages so the title call's exact request can be recorded.
type titleJob struct {
	userID         string
	conversationID string
	userMessageID  string
	answerID       string
	userMessage    string
	answer         string
}

// startTitleGeneration launches a bounded, detached title generation. It
// derives the context from context.WithoutCancel(ctx) so the title survives the
// request returning, but bounds it with titleGenTimeout and ties it to
// shutdownCtx so Close can abandon it. Concurrency is capped by the errgroup's
// limit; if the cap is reached the (best-effort) title is skipped.
func (s *service) startTitleGeneration(ctx context.Context, job titleJob) {
	titleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), titleGenTimeout)
	started := s.titleGroup.TryGo(func() error {
		stop := context.AfterFunc(s.shutdownCtx, cancel)
		defer stop()
		defer cancel()
		s.generateTitle(titleCtx, job)
		return nil
	})
	if !started {
		cancel()
		log.Debug().Str("conversation", job.conversationID).Msg("title generation skipped: concurrency limit reached")
	}
}

// generateTitle asks the LLM for a short title and records the call, failed
// or not: its tokens count toward the user's usage.
func (s *service) generateTitle(ctx context.Context, job titleJob) {
	instruction := titleGenerationHint
	req := &llm.Request{
		Messages: []llm.Message{
			{Role: "user", Content: job.userMessage},
			{Role: "assistant", Content: job.answer},
			{Role: "user", Content: instruction},
		},
		MaxTokens: titleMaxTokens,
		Effort:    s.finalAnswerEffort,
	}
	call := newCallRecord(CallTitleGeneration, nil, s.provider, s.model)
	call.Instruction = &instruction
	call.Inputs = []MessageRef{{MessageID: job.userMessageID}, {MessageID: job.answerID}}
	call.StartedAt = s.now()
	resp, err := s.llmClient.Complete(ctx, req)
	call.CompletedAt = s.now()
	completeCallRecord(&call, resp, err)

	record := TitleRecord{UserID: job.userID, ConversationID: job.conversationID, Call: call}
	switch {
	case err != nil:
		log.Warn().Err(err).Str("conversation", job.conversationID).Msg("failed to generate conversation title")
	default:
		record.Title = summaryTitle(resp.Content)
		if record.Title == "" {
			log.Warn().Str("conversation", job.conversationID).Str("finish_reason", resp.FinishReason).
				Msg("conversation title generation returned no text; keeping the first-message title")
		}
	}

	// Recording outlives a cancelled generation so the usage is kept.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.persistTimeout)
	defer cancel()
	if err := s.db.RecordTitle(persistCtx, record); err != nil {
		log.Warn().Err(err).Msg("failed to record conversation title")
	}
}

// fallbackTitle is the title a new conversation starts with: the first
// message with its whitespace collapsed, at most fallbackTitleMaxRunes code
// points, cut at a word boundary when one exists.
func fallbackTitle(message string) string {
	return shortenTitle(strings.Join(strings.Fields(message), " "), fallbackTitleMaxRunes)
}

// summaryTitle cleans the summary model's reply: whitespace collapsed,
// surrounding quotes dropped, at most summaryTitleMaxRunes code points.
func summaryTitle(reply string) string {
	title := strings.Trim(strings.Join(strings.Fields(reply), " "), titleQuotes)
	return shortenTitle(title, summaryTitleMaxRunes)
}

// shortenTitle returns title unchanged when it has at most maxRunes code
// points; otherwise it cuts it to at most maxRunes code points, ellipsis
// included, at the last space when there is one (else mid-word), never
// inside a code point.
func shortenTitle(title string, maxRunes int) string {
	runes := []rune(title)
	if len(runes) <= maxRunes {
		return title
	}
	ellipsis := []rune(titleEllipsis)
	cut := runes[:maxRunes-len(ellipsis)]
	// A space right after the cut means the cut already ends a word.
	if !unicode.IsSpace(runes[len(cut)]) {
		if i := lastSpace(cut); i > 0 {
			cut = cut[:i]
		}
	}
	return strings.TrimRightFunc(string(cut), unicode.IsSpace) + titleEllipsis
}

// lastSpace is the index of the last space in runes, or -1.
func lastSpace(runes []rune) int {
	for i := len(runes) - 1; i >= 0; i-- {
		if unicode.IsSpace(runes[i]) {
			return i
		}
	}
	return -1
}
