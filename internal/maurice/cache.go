package maurice

import "github.com/sperano/puckdb/internal/llm"

// withCacheBreakpoints returns a copy of req marking up to three
// prompt-cache breakpoints, each only when its part exists
// (llm.Message.Cacheable, honoured by the Anthropic client, ignored by the
// others), in the order Anthropic builds the cached prefix:
//   - the last tool: the tool definitions, the bulk of every request's
//     prefix, are shared by every user and conversation of the process;
//   - the system prompt (a leading system message): it names the date and
//     the user's teams, so it is cached per user and day after the tools;
//   - the last message, unless it is the system prompt: the next round of the turn (and the next turn of
//     the conversation) starts with this whole request as its prefix.
//
// req and its slices are left untouched: the tool slice is the turn's
// discovery snapshot, shared with other turns, and the messages are
// agentloop's history.
func withCacheBreakpoints(req *llm.Request) *llm.Request {
	marked := *req
	if n := len(req.Tools); n > 0 {
		marked.Tools = append([]llm.Tool(nil), req.Tools...)
		marked.Tools[n-1].Cacheable = true
	}
	if n := len(req.Messages); n > 0 {
		marked.Messages = append([]llm.Message(nil), req.Messages...)
		if marked.Messages[0].Role == "system" {
			marked.Messages[0].Cacheable = true
		}
		if last := &marked.Messages[n-1]; last.Role != "system" {
			last.Cacheable = true
		}
	}
	return &marked
}
