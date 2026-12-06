package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type timelineQueries struct {
	*fakeYahooQueries
	summaries       []sqlcdb.YahooTeamSummary
	rosters         []sqlcdb.YahooTeamRoster
	transactions    []sqlcdb.YahooTransaction
	games           []sqlcdb.GetGamesBySeasonRow
	seasonCalls     []int32
	summariesErr    error
	rostersErr      error
	transactionsErr error
	gamesErr        error
}

func newTimelineQueries() *timelineQueries {
	base := newFakeYahooQueries()
	base.leagues[0] = sqlcdb.YahooLeague{
		ID: allowedLeagueID, LeagueKey: allowedLeagueKey, Season: 2026, NumTeams: 1,
		StartDate: pgDate("2026-10-01"), EndDate: pgDate("2026-10-02"),
	}
	return &timelineQueries{fakeYahooQueries: base}
}

func (q *timelineQueries) GetYahooTeamSummariesByLeague(context.Context, int32) ([]sqlcdb.YahooTeamSummary, error) {
	return q.summaries, q.summariesErr
}

func (q *timelineQueries) GetYahooTeamRostersByLeague(context.Context, int32) ([]sqlcdb.YahooTeamRoster, error) {
	return q.rosters, q.rostersErr
}

func (q *timelineQueries) GetYahooTransactionsByLeague(context.Context, int32) ([]sqlcdb.YahooTransaction, error) {
	return q.transactions, q.transactionsErr
}

func (q *timelineQueries) GetGamesBySeason(_ context.Context, season int32) ([]sqlcdb.GetGamesBySeasonRow, error) {
	q.seasonCalls = append(q.seasonCalls, season)
	return q.games, q.gamesErr
}

func TestYahooSeasonTimelineToolBuildsExactEvidence(t *testing.T) {
	q := newTimelineQueries()
	created := pgInstant("2026-10-01T12:00:00Z")
	updated := pgInstant("2026-10-02T12:00:00Z")
	q.summaries = []sqlcdb.YahooTeamSummary{
		{TeamID: 1, Date: pgDate("2026-10-01"), StandingsCapturedAt: created,
			CreatedAt: created, UpdatedAt: updated},
		{TeamID: 1, Date: pgDate("2026-10-02")},
	}
	q.rosters = []sqlcdb.YahooTeamRoster{{TeamID: 1, Date: pgDate("2026-10-01")}}
	q.transactions = []sqlcdb.YahooTransaction{
		{TransactionKey: "465.l.1001.tr.1", Type: "add",
			Timestamp: pgtype.Int8{Int64: mustInstant("2026-10-01T17:00:00Z").Unix(), Valid: true}},
		{TransactionKey: "465.l.1001.tr.2", Type: "drop"},
	}
	q.games = []sqlcdb.GetGamesBySeasonRow{
		{ID: 2026020001, GameType: sqlcdb.GameTypeRegularSeason, GameDate: pgDate("2026-10-01"),
			GameState: sqlcdb.GameStateFINAL, AwayTeamScore: 2},
		{ID: 2026030001, GameType: sqlcdb.GameTypePlayoffs, GameDate: pgDate("2026-10-01"),
			GameState: sqlcdb.GameStateFINAL, HomeTeamScore: 4, AwayTeamScore: 2},
	}

	result := callTimelineTool(t, q, nil)
	require.False(t, result.IsError, resultText(t, result))
	raw := resultText(t, result)
	var got documentary.Timeline
	require.NoError(t, json.Unmarshal([]byte(raw), &got))
	assert.Equal(t, int32(20262027), got.Season)
	assert.Equal(t, []int32{20262027}, q.seasonCalls)
	assert.Equal(t, 2, got.Coverage.ExpectedDates)
	assert.Equal(t, 1, got.Coverage.StandingsMissingDates)
	assert.Equal(t, 1, got.Coverage.RosterMissingDates)
	assert.Equal(t, 2, got.Coverage.AmbiguousTransactions)
	assert.Equal(t, 1, got.Coverage.UndatedTransactions)
	assert.Equal(t, 1, got.Coverage.NHLFinalGames)
	assert.Len(t, eventsOfTimelineKind(got.Events, documentary.SourceNHLGame), 1)
	assert.True(t, timelineEvent(t, got.Events, documentary.SourceStandings).Revised)
	assert.Contains(t, raw, `"intraday_ambiguous":true`)
	assert.Contains(t, raw, `"revised":true`)
	assert.Contains(t, raw, `"home_score":0`)
}

func TestYahooSeasonTimelineToolAppliesBounds(t *testing.T) {
	q := newTimelineQueries()
	q.transactions = []sqlcdb.YahooTransaction{
		{TransactionKey: "before", Timestamp: pgtype.Int8{Int64: mustInstant("2026-10-01T17:00:00Z").Unix(), Valid: true}},
		{TransactionKey: "inside", Timestamp: pgtype.Int8{Int64: mustInstant("2026-10-02T17:00:00Z").Unix(), Valid: true}},
	}
	result := callTimelineTool(t, q, map[string]any{timelineFromArg: "2026-10-02", timelineThroughArg: "2026-10-02"})
	require.False(t, result.IsError, resultText(t, result))

	var got documentary.Timeline
	require.NoError(t, json.Unmarshal([]byte(resultText(t, result)), &got))
	assert.Equal(t, "2026-10-02", got.From)
	assert.Equal(t, "2026-10-02", got.To)
	assert.Equal(t, 1, got.Coverage.ExpectedDates)
	require.Len(t, got.Events, 3)
	for _, event := range got.Events {
		assert.Equal(t, "2026-10-02", event.Date)
	}
}

func TestYahooSeasonTimelineToolRejectsInvalidRanges(t *testing.T) {
	q := newTimelineQueries()
	tests := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{timelineFromArg: "not-a-date"}, "invalid from \"not-a-date\": want a date as YYYY-MM-DD"},
		{map[string]any{timelineThroughArg: "not-a-date"}, "invalid through \"not-a-date\": want a date as YYYY-MM-DD"},
		{map[string]any{timelineFromArg: "2026-09-30"},
			"invalid timeline range 2026-09-30 through 2026-10-02: league range is 2026-10-01 through 2026-10-02"},
		{map[string]any{timelineThroughArg: "2026-10-03"},
			"invalid timeline range 2026-10-01 through 2026-10-03: league range is 2026-10-01 through 2026-10-02"},
		{map[string]any{timelineFromArg: "2026-10-02", timelineThroughArg: "2026-10-01"},
			"invalid timeline range 2026-10-02 through 2026-10-01: league range is 2026-10-01 through 2026-10-02"},
	}
	for _, test := range tests {
		result := callTimelineTool(t, q, test.args)
		assert.True(t, result.IsError)
		assert.Equal(t, test.want, resultText(t, result))
	}
}

func TestYahooSeasonTimelineToolEnforcesDayLimit(t *testing.T) {
	q := newTimelineQueries()
	q.leagues[0].StartDate = pgDate("2025-10-01")
	q.leagues[0].EndDate = pgDate("2026-10-06")

	accepted := callTimelineTool(t, q, map[string]any{timelineThroughArg: "2026-10-05"})
	require.False(t, accepted.IsError, resultText(t, accepted))
	rejected := callTimelineTool(t, q, nil)
	assert.True(t, rejected.IsError)
	assert.Equal(t, "timeline range has 371 days; maximum is 370", resultText(t, rejected))
}

func TestYahooSeasonTimelineToolRejectsMissingLeagueRange(t *testing.T) {
	q := newTimelineQueries()
	q.leagues[0].StartDate = pgtype.Date{}
	result := callTimelineTool(t, q, nil)
	assert.True(t, result.IsError)
	assert.Equal(t, "league 1001 has no season date range", resultText(t, result))
}

func TestYahooSeasonTimelineToolReportsQueryFailures(t *testing.T) {
	queryErr := errors.New("database down")
	tests := []struct {
		set  func(*timelineQueries)
		want string
	}{
		{func(q *timelineQueries) { q.summariesErr = queryErr }, "load standings timeline of league 1001: database down"},
		{func(q *timelineQueries) { q.rostersErr = queryErr }, "load roster timeline of league 1001: database down"},
		{func(q *timelineQueries) { q.transactionsErr = queryErr }, "load transaction timeline of league 1001: database down"},
		{func(q *timelineQueries) { q.gamesErr = queryErr }, "load NHL result timeline of league 1001: database down"},
	}
	for _, test := range tests {
		q := newTimelineQueries()
		test.set(q)
		result := callTimelineTool(t, q, nil)
		assert.True(t, result.IsError)
		assert.Equal(t, test.want, resultText(t, result))
	}
}

func TestFullSeasonID(t *testing.T) {
	assert.Equal(t, int32(20262027), fullSeasonID(2026))
	assert.Equal(t, int32(20262027), fullSeasonID(20262027))
}

func callTimelineTool(t *testing.T, q yahooQueries, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	tool := yahooTestServer(q, nil).GetTool(yahooSeasonTimelineToolName)
	require.NotNil(t, tool)
	all := map[string]any{leagueIDArg: float64(allowedLeagueID)}
	for name, value := range args {
		all[name] = value
	}
	return callTool(t, tool.Handler, all)
}

func timelineEvent(t *testing.T, events []documentary.Event, kind string) documentary.Event {
	t.Helper()
	for _, event := range events {
		if event.Source.Kind == kind && event.Date == "2026-10-01" {
			return event
		}
	}
	require.FailNow(t, "event not found", kind)
	return documentary.Event{}
}

func eventsOfTimelineKind(events []documentary.Event, kind string) []documentary.Event {
	var result []documentary.Event
	for _, event := range events {
		if event.Source.Kind == kind {
			result = append(result, event)
		}
	}
	return result
}

func pgDate(value string) pgtype.Date {
	return pgtype.Date{Time: timelineDate(value), Valid: true}
}

func pgInstant(value string) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: mustInstant(value), Valid: true}
}

func timelineDate(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}

func mustInstant(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return parsed
}
