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

// historyDateLayout formats the dates of the system prompt (promptClock)
// and of every user message's prefix (datedUserContent).
const historyDateLayout = "2006-01-02"

// historyTimeLayout formats the send time of a user message's prefix, with
// its zone's abbreviation (PST, EDT; a zone without one shows its offset).
const historyTimeLayout = historyDateLayout + " 15:04 MST"

// datedUserContent prefixes a user message's content with the date and time
// it was sent in the user's time zone loc, with UTC beside it ("[2026-12-01
// 19:30 EST, 2026-12-02 00:30 UTC] ...", or only the UTC one when loc is
// UTC), so the model sees the current time and how old an earlier turn, and
// the tool results answering it, are. The prefix comes from the stored
// created_at and the zone alone, so a replayed message reads the same in
// every later request while the user's zone stays, and the prompt cache's
// prefix holds; the current prompt gets its send time, the time it is stored
// under (TurnMessage.CreatedAt), even when the turn finishes after midnight.
// The prefix is never stored: the reporting API's retained call inputs show
// the stored content without it.
func datedUserContent(content string, sentAt time.Time, loc *time.Location) string {
	utc := sentAt.UTC().Format(historyDateLayout+" 15:04") + " UTC"
	if loc == time.UTC {
		return "[" + utc + "] " + content
	}
	return "[" + sentAt.In(loc).Format(historyTimeLayout) + ", " + utc + "] " + content
}
