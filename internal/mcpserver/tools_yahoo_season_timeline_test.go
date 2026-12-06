package mcpserver

import (
	"context"
	"encoding/json"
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
	summaries    []sqlcdb.YahooTeamSummary
	rosters      []sqlcdb.YahooTeamRoster
	transactions []sqlcdb.YahooTransaction
	games        []sqlcdb.GetGamesBySeasonRow
	seasonCalls  []int32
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
	return q.summaries, nil
}

func (q *timelineQueries) GetYahooTeamRostersByLeague(context.Context, int32) ([]sqlcdb.YahooTeamRoster, error) {
	return q.rosters, nil
}

func (q *timelineQueries) GetYahooTransactionsByLeague(context.Context, int32) ([]sqlcdb.YahooTransaction, error) {
	return q.transactions, nil
}

func (q *timelineQueries) GetGamesBySeason(_ context.Context, season int32) ([]sqlcdb.GetGamesBySeasonRow, error) {
	q.seasonCalls = append(q.seasonCalls, season)
	return q.games, nil
}

func TestYahooSeasonTimelineToolBuildsExactEvidence(t *testing.T) {
	q := newTimelineQueries()
	created := pgInstant("2026-10-01T12:00:00Z")
	updated := pgInstant("2026-10-02T12:00:00Z")
	q.summaries = []sqlcdb.YahooTeamSummary{{
		TeamID: 1, Date: pgDate("2026-10-01"), StandingsCapturedAt: created,
		CreatedAt: created, UpdatedAt: updated,
	}}
	q.rosters = []sqlcdb.YahooTeamRoster{{TeamID: 1, Date: pgDate("2026-10-01")}}
	q.transactions = []sqlcdb.YahooTransaction{{
		TransactionKey: "465.l.1001.tr.1", Type: "add",
		Timestamp: pgtype.Int8{Int64: mustInstant("2026-10-01T17:00:00Z").Unix(), Valid: true},
	}}
	q.games = []sqlcdb.GetGamesBySeasonRow{{
		ID: 2026020001, GameType: sqlcdb.GameTypeRegularSeason, GameDate: pgDate("2026-10-01"),
		GameState: sqlcdb.GameStateFINAL, HomeTeamScore: 3, AwayTeamScore: 2,
	}}

	result := callTimelineTool(t, q, nil)
	require.False(t, result.IsError, resultText(t, result))
	var got documentary.Timeline
	require.NoError(t, json.Unmarshal([]byte(resultText(t, result)), &got))
	assert.Equal(t, int32(20262027), got.Season)
	assert.Equal(t, []int32{20262027}, q.seasonCalls)
	assert.Equal(t, 2, got.Coverage.ExpectedDates)
	assert.Equal(t, 1, got.Coverage.StandingsMissingDates)
	assert.Equal(t, 1, got.Coverage.RosterMissingDates)
	assert.Equal(t, 1, got.Coverage.AmbiguousTransactions)
	assert.Equal(t, 1, got.Coverage.NHLFinalGames)
	assert.True(t, timelineEvent(t, got.Events, documentary.SourceStandings).Revised)
}

func TestYahooSeasonTimelineToolRejectsInvalidRanges(t *testing.T) {
	q := newTimelineQueries()
	tests := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{timelineFromArg: "not-a-date"}, "invalid from \"not-a-date\": want a date as YYYY-MM-DD"},
		{map[string]any{timelineFromArg: "2026-09-30"},
			"invalid timeline range 2026-09-30 through 2026-10-02: league range is 2026-10-01 through 2026-10-02"},
		{map[string]any{timelineFromArg: "2026-10-02", timelineThroughArg: "2026-10-01"},
			"invalid timeline range 2026-10-02 through 2026-10-01: league range is 2026-10-01 through 2026-10-02"},
	}
	for _, test := range tests {
		result := callTimelineTool(t, q, test.args)
		assert.True(t, result.IsError)
		assert.Equal(t, test.want, resultText(t, result))
	}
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
