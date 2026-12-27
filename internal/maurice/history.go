package maurice

import "time"

// capHistory keeps at most maxHistory of the newest msgs, cut at the start
// of a turn: leading messages are dropped up to the first "user" message, so
// a turn's tool_use/tool_result pairs never split and the replay never starts
// on an assistant or tool message (Anthropic requires the first non-system
// message to be the user's). The last message is the current prompt, so at
// least it is kept.
func capHistory(msgs []*Message, maxHistory int) []*Message {
	if len(msgs) > maxHistory {
		msgs = msgs[len(msgs)-maxHistory:]
	}
	for len(msgs) > 1 && msgs[0].Role != "user" {
		msgs = msgs[1:]
	}
	return msgs
}

// historyDateLayout formats the date that prefixes every user message of a
// request (datedUserContent).
const historyDateLayout = "2006-01-02"

// datedUserContent prefixes a user message's content with the UTC date it was
// sent ("[2026-12-01] ..."), so the model sees how old an earlier turn, and
// the tool results answering it, are. The date comes from the stored
// created_at alone, so a replayed message reads the same in every later
// request and the prompt cache's prefix holds; the current prompt gets its
// send time's date, the time it is stored under (TurnMessage.CreatedAt), even
// when the turn finishes after midnight UTC. The prefix is never stored: the
// reporting API's retained call inputs show the stored content without it.
func datedUserContent(content string, sentAt time.Time) string {
	return "[" + sentAt.UTC().Format(historyDateLayout) + "] " + content
}
