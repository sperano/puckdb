package maurice

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestFallbackTitle(t *testing.T) {
	sixty := strings.Repeat("a", fallbackTitleMaxRunes)
	for _, tc := range []struct {
		name, message, want string
	}{
		{"short message kept", "who leads in goals?", "who leads in goals?"},
		{"whitespace collapsed", "  who\tleads\n\nin   goals?  ", "who leads in goals?"},
		{"empty message gives no title", " \n\t ", ""},
		{"exactly the limit kept", sixty, sixty},
		{
			"long message cut at the last word boundary",
			"Which defensemen had the most power play points in the 2023-24 regular season?",
			"Which defensemen had the most power play points in the…",
		},
		{
			"cut right before a space keeps the whole word",
			strings.Repeat("abcd ", 11) + "efgh ijkl",
			strings.Repeat("abcd ", 11) + "efgh…",
		},
		{
			"single long word cut on a code point boundary",
			strings.Repeat("é", fallbackTitleMaxRunes+5),
			strings.Repeat("é", fallbackTitleMaxRunes-1) + titleEllipsis,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := fallbackTitle(tc.message)
			assert.Equal(t, tc.want, got)
			assert.True(t, utf8.ValidString(got))
			assert.LessOrEqual(t, utf8.RuneCountInString(got), fallbackTitleMaxRunes)
		})
	}
}

func TestSummaryTitle(t *testing.T) {
	for _, tc := range []struct {
		name, reply, want string
	}{
		{"plain title kept", "Goal Leaders", "Goal Leaders"},
		{"quotes and whitespace dropped", " \"Goal Leaders\"\n", "Goal Leaders"},
		{"curly quotes dropped", "“Goal Leaders”", "Goal Leaders"},
		{"empty reply gives no title", "", ""},
		{"only quotes gives no title", "\"\"", ""},
		{"long reply bounded", strings.Repeat("word ", 30), strings.TrimSpace(strings.Repeat("word ", 16)) + titleEllipsis},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, summaryTitle(tc.reply))
		})
	}
}
