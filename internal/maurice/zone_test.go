package maurice

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/llm"
)

// zoneTestNow is the fixed clock of the time zone tests: still January 1 in
// the Americas, already January 2 in UTC and Europe.
var zoneTestNow = time.Date(2027, 1, 2, 0, 50, 0, 0, time.UTC)

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	require.NoError(t, err)
	return loc
}

// fakeZones is a ZoneLookup over a fixed map, failing for failUser.
type fakeZones struct {
	zones    map[string]string
	failUser string
}

func (f fakeZones) ForUser(_ context.Context, userID string) (string, error) {
	if userID == f.failUser {
		return "", errors.New("database down")
	}
	return f.zones[userID], nil
}

func TestPromptClock(t *testing.T) {
	cases := map[string]struct {
		loc  *time.Location
		want string
	}{
		"Los Angeles": {mustLoad(t, "America/Los_Angeles"),
			"Today's date is Friday, January 1, 2027 (2027-01-01) in the user's time zone, America/Los_Angeles: " +
				"give dates and times in that time zone, unless the user asks for another."},
		"New York": {mustLoad(t, "America/New_York"),
			"Today's date is Friday, January 1, 2027 (2027-01-01) in the user's time zone, America/New_York: " +
				"give dates and times in that time zone, unless the user asks for another."},
		"UTC": {time.UTC,
			"Today's date is Saturday, January 2, 2027 (2027-01-02) in the user's time zone, UTC: " +
				"give dates and times in that time zone, unless the user asks for another."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, promptClock(zoneTestNow, c.loc))
			assert.Contains(t, SystemPrompt(nil, zoneTestNow, c.loc), "\n\n"+c.want+" The current NHL season ID is ")
		})
	}
}

func TestDatedUserContent(t *testing.T) {
	assert.Equal(t, "[2027-01-01 16:50 PST, 2027-01-02 00:50 UTC] hi",
		datedUserContent("hi", zoneTestNow, mustLoad(t, "America/Los_Angeles")))
	assert.Equal(t, "[2027-01-01 19:50 EST, 2027-01-02 00:50 UTC] hi",
		datedUserContent("hi", zoneTestNow, mustLoad(t, "America/New_York")))
	assert.Equal(t, "[2027-01-02 00:50 UTC] hi", datedUserContent("hi", zoneTestNow, time.UTC))
	// Daylight saving time shows in the abbreviation.
	assert.Equal(t, "[2027-07-01 17:50 PDT, 2027-07-02 00:50 UTC] hi",
		datedUserContent("hi", time.Date(2027, 7, 2, 0, 50, 0, 0, time.UTC), mustLoad(t, "America/Los_Angeles")))
}

// TestLoadHistory_UsesUserZone: each user's turn is dated in their stored
// zone; a user with none, a failed lookup or a stored name that no longer
// loads takes the instance default.
func TestLoadHistory_UsesUserZone(t *testing.T) {
	zones := fakeZones{zones: map[string]string{
		"la": "America/Los_Angeles", "ny": "America/New_York", "stale": "Mars/Olympus",
	}, failUser: "broken"}
	cases := map[string]struct{ user, today, prefix string }{
		"Los Angeles member":  {"la", "Friday, January 1, 2027 (2027-01-01) in the user's time zone, America/Los_Angeles", "[2027-01-01 16:50 PST, 2027-01-02 00:50 UTC] "},
		"New York member":     {"ny", "Friday, January 1, 2027 (2027-01-01) in the user's time zone, America/New_York", "[2027-01-01 19:50 EST, 2027-01-02 00:50 UTC] "},
		"no zone: default":    {"none", "Saturday, January 2, 2027 (2027-01-02) in the user's time zone, Europe/Paris", "[2027-01-02 01:50 CET, 2027-01-02 00:50 UTC] "},
		"lookup fails":        {"broken", "Saturday, January 2, 2027 (2027-01-02) in the user's time zone, Europe/Paris", "[2027-01-02 01:50 CET, 2027-01-02 00:50 UTC] "},
		"stored zone unknown": {"stale", "Saturday, January 2, 2027 (2027-01-02) in the user's time zone, Europe/Paris", "[2027-01-02 01:50 CET, 2027-01-02 00:50 UTC] "},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := testConfig
			cfg.Zones = zones
			cfg.DefaultLocation = mustLoad(t, "Europe/Paris")
			llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
			svc := NewService(llmMock, newMockMCP(), newTestDB(t), cfg)
			svc.(*service).now = func() time.Time { return zoneTestNow }
			req := ask("Qui joue ce soir?")
			req.UserID = c.user
			_, err := svc.Chat(context.Background(), req)
			require.NoError(t, err)

			msgs := llmMock.requests[0].Messages
			assert.Contains(t, msgs[0].Content, "Today's date is "+c.today+":")
			assert.Equal(t, c.prefix+"Qui joue ce soir?", msgs[len(msgs)-1].Content)
		})
	}
}

// A replayed user message is dated in the member's zone too, from its
// stored created_at.
func TestLoadHistory_ReplaysInUserZone(t *testing.T) {
	db := newTestDB(t)
	convID := seedConversation(t, db,
		TurnMessage{Role: "user", Content: "classement"},
		TurnMessage{Role: "assistant", Content: "table"},
	)
	dated := &datedHistoryDB{DB: db, createdAt: []time.Time{
		time.Date(2026, 12, 1, 3, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 1, 3, 31, 0, 0, time.UTC),
	}}
	cfg := testConfig
	cfg.Zones = fakeZones{zones: map[string]string{testUser: "America/Los_Angeles"}}
	cfg.DefaultLocation = mustLoad(t, "Europe/Paris")
	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
	svc := NewService(llmMock, newMockMCP(), dated, cfg)
	svc.(*service).now = func() time.Time { return zoneTestNow }
	_, err := svc.Chat(context.Background(), askIn(convID, "Et Boston?"))
	require.NoError(t, err)

	assert.Equal(t, []llm.Message{
		{Role: "user", Content: "[2026-11-30 19:30 PST, 2026-12-01 03:30 UTC] classement"},
		{Role: "assistant", Content: "table"},
		{Role: "user", Content: "[2027-01-01 16:50 PST, 2027-01-02 00:50 UTC] Et Boston?", Cacheable: true},
	}, llmMock.requests[0].Messages[1:])
}

// Without a ZoneLookup or a default, a turn is dated in UTC, as before.
func TestLoadHistory_DefaultsToUTC(t *testing.T) {
	llmMock := &mockLLMClient{responses: []*llm.Response{{Content: "ok"}}}
	svc := NewService(llmMock, newMockMCP(), newTestDB(t), testConfig)
	svc.(*service).now = func() time.Time { return zoneTestNow }
	_, err := svc.Chat(context.Background(), ask("Et Boston?"))
	require.NoError(t, err)
	msgs := llmMock.requests[0].Messages
	assert.Contains(t, msgs[0].Content, "Today's date is Saturday, January 2, 2027 (2027-01-02) in the user's time zone, UTC:")
	assert.Equal(t, "[2027-01-02 00:50 UTC] Et Boston?", msgs[len(msgs)-1].Content)
}
