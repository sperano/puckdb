package graph

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/mauricefixtures"
	"github.com/sperano/puckdb/internal/mauricereport"
)

const surveysQuery = `query($filter: MauriceReportingSurveyFilter!) {
	mauriceReportingSurveys(filter: $filter) {
		total { offered bad fine good dismissed unanswered }
		days { day counts { offered good unanswered } }
		models { provider model counts { offered good dismissed unanswered } }
		dayModels { day provider model counts { offered } }
	}
}`

// seedSurveys adds to reportingWorld's public user: a sonnet turn offered a
// survey at reportingT0, rated good; in another conversation, a turn with no
// LLM call offered one the next day, unanswered. The full instance's user gets a dismissed survey,
// never counted on the public instance.
func seedSurveys(seed *mauricefixtures.Seeder) reportingWorld {
	w := seedReportingWorld(seed)
	rated := seed.Turn(mauricefixtures.Turn{ConversationID: w.publicConv, UserID: w.publicUser, Number: 1,
		Status: mauricefixtures.StatusSucceeded, StartedAt: reportingT0})
	seed.Call(mauricefixtures.Call{ConversationID: w.publicConv, TurnID: rated, Provider: "anthropic", Model: "claude-sonnet-5-5", StartedAt: reportingT0})
	seed.Survey(mauricefixtures.Survey{TurnID: rated, OfferedAt: reportingT0, Rating: "good", AnsweredAt: reportingT0})
	laterConv := seed.Conversation(mauricefixtures.Conversation{UserID: w.publicUser, Title: "later", CreatedAt: reportingT0})
	later := seed.Turn(mauricefixtures.Turn{ConversationID: laterConv, UserID: w.publicUser,
		Status: mauricefixtures.StatusSucceeded, StartedAt: reportingT0})
	seed.Survey(mauricefixtures.Survey{TurnID: later, OfferedAt: reportingT0.Add(24 * time.Hour)})
	full := seed.Turn(mauricefixtures.Turn{ConversationID: w.fullConv, UserID: w.fullUser,
		Status: mauricefixtures.StatusSucceeded, StartedAt: reportingT0})
	seed.Survey(mauricefixtures.Survey{TurnID: full, OfferedAt: reportingT0, Rating: "dismissed", AnsweredAt: reportingT0})
	return w
}

func TestReportingSurveysCountPerDayAndModel(t *testing.T) {
	t.Parallel()
	server, seed, _ := newReportingDB(t)
	w := seedSurveys(seed)

	resp := postGraphQL(t, server, adminHeaders(), surveysQuery,
		map[string]any{"filter": map[string]any{"instance": "maurice-crapettes"}})
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceReportingSurveys": {
		"total": {"offered": 2, "bad": 0, "fine": 0, "good": 1, "dismissed": 0, "unanswered": 1},
		"days": [
			{"day": "2026-11-10", "counts": {"offered": 1, "good": 1, "unanswered": 0}},
			{"day": "2026-11-11", "counts": {"offered": 1, "good": 0, "unanswered": 1}}
		],
		"models": [
			{"provider": "anthropic", "model": "claude-sonnet-5-5", "counts": {"offered": 1, "good": 1, "dismissed": 0, "unanswered": 0}},
			{"provider": null, "model": null, "counts": {"offered": 1, "good": 0, "dismissed": 0, "unanswered": 1}}
		],
		"dayModels": [
			{"day": "2026-11-10", "provider": "anthropic", "model": "claude-sonnet-5-5", "counts": {"offered": 1}},
			{"day": "2026-11-11", "provider": null, "model": null, "counts": {"offered": 1}}
		]
	}}`, string(resp.Data))

	resp = postGraphQL(t, server, adminHeaders(), surveysQuery,
		map[string]any{"filter": map[string]any{"instance": "maurice", "from": "2026-11-10", "to": "2026-11-10"}})
	require.Empty(t, resp.Errors)
	assert.Contains(t, string(resp.Data), `"total":{"offered":1,"bad":0,"fine":0,"good":0,"dismissed":1,"unanswered":0}`)

	resp = postGraphQL(t, server, adminHeaders(), surveysQuery,
		map[string]any{"filter": map[string]any{"instance": "maurice-crapettes", "userId": w.fullUser}})
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, mauricereport.ErrUserNotInInstance.Error(), resp.Errors[0].Message)
	assert.JSONEq(t, "null", string(resp.Data))
}
