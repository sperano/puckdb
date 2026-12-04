package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unrosteredYahooQueries records the unrostered queries.
type unrosteredYahooQueries struct {
	*fakeYahooQueries
	skaters []sqlcdb.GetUnrosteredSkatersParams
	goalies []sqlcdb.GetUnrosteredGoaliesParams
	// skaterRows and goalieRows are what the queries return, or queryErr.
	skaterRows []sqlcdb.GetUnrosteredSkatersRow
	goalieRows []sqlcdb.GetUnrosteredGoaliesRow
	queryErr   error
}

func (q *unrosteredYahooQueries) GetUnrosteredSkaters(_ context.Context, arg sqlcdb.GetUnrosteredSkatersParams) ([]sqlcdb.GetUnrosteredSkatersRow, error) {
	q.skaters = append(q.skaters, arg)
	return q.skaterRows, q.queryErr
}

func (q *unrosteredYahooQueries) GetUnrosteredGoalies(_ context.Context, arg sqlcdb.GetUnrosteredGoaliesParams) ([]sqlcdb.GetUnrosteredGoaliesRow, error) {
	q.goalies = append(q.goalies, arg)
	return q.goalieRows, q.queryErr
}

// unrosteredTestDate is the reference date the tests pass.
const unrosteredTestDate = "2025-10-08"

func unrosteredTestArgs() map[string]any {
	return map[string]any{leagueIDArg: float64(allowedLeagueID), "season": float64(testSeasonID), "date": unrosteredTestDate}
}

func TestUnrosteredSkatersToolPassesDefaults(t *testing.T) {
	q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries()}
	tool := yahooTestServer(q, nil).GetTool(unrosteredSkatersToolName)

	result := callTool(t, tool.Handler, unrosteredTestArgs())
	require.False(t, result.IsError, resultText(t, result))
	assert.Equal(t, []sqlcdb.GetUnrosteredSkatersParams{{
		AsOf: mustDate(unrosteredTestDate), RecentDays: defaultRecentFormDays, Season: testSeasonID,
		LeagueID: allowedLeagueID, ResultLimit: defaultResultLimit,
	}}, q.skaters)
}

func TestUnrosteredGoaliesToolPassesMinToiAndRecentDays(t *testing.T) {
	const recentDays = 14
	q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries()}
	tool := yahooTestServer(q, nil).GetTool(unrosteredGoaliesToolName)

	result := callTool(t, tool.Handler, withArg(unrosteredTestArgs(), unrosteredRecentDaysArg, float64(recentDays)))
	require.False(t, result.IsError, resultText(t, result))
	assert.Equal(t, []sqlcdb.GetUnrosteredGoaliesParams{{
		AsOf: mustDate(unrosteredTestDate), RecentDays: recentDays, Season: testSeasonID,
		MinToiSeconds: minGoalieAppearanceSeconds, LeagueID: allowedLeagueID, ResultLimit: defaultResultLimit,
	}}, q.goalies)
}

func TestUnrosteredToolPassesExplicitZeroLimit(t *testing.T) {
	q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries()}
	tool := yahooTestServer(q, nil).GetTool(unrosteredSkatersToolName)

	result := callTool(t, tool.Handler, withArg(unrosteredTestArgs(), "limit", float64(0)))
	require.False(t, result.IsError, resultText(t, result))
	require.Len(t, q.skaters, 1)
	assert.Zero(t, q.skaters[0].ResultLimit, "an explicit 0 limit is passed on")
}

func TestUnrosteredToolsRejectInvalidArguments(t *testing.T) {
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		for argName, change := range map[string][2]any{
			"wrapped season":         {"season", float64(wrappedSeasonID)},
			"fractional season":      {"season", 20252026.9},
			"negative limit":         {"limit", float64(-1)},
			"fractional limit":       {"limit", 2.5},
			"zero recent_days":       {unrosteredRecentDaysArg, float64(0)},
			"fractional recent_days": {unrosteredRecentDaysArg, 7.5},
			"oversized recent_days":  {unrosteredRecentDaysArg, float64(maxRecentFormDays + 1)},
			"malformed date":         {"date", "2025-02-30"},
		} {
			t.Run(name+"/"+argName, func(t *testing.T) {
				q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries()}
				tool := yahooTestServer(q, nil).GetTool(name)
				result := callTool(t, tool.Handler, withArg(unrosteredTestArgs(), change[0].(string), change[1]))
				assert.True(t, result.IsError)
				assert.Contains(t, resultText(t, result), change[0].(string))
				assert.Empty(t, q.skaters)
				assert.Empty(t, q.goalies)
			})
		}
	}
}

func TestUnrosteredSkatersToolAddsStatusColumns(t *testing.T) {
	q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries(), skaterRows: []sqlcdb.GetUnrosteredSkatersRow{
		{PlayerID: statusHealthyNHLID, FirstName: "Healthy", LastName: "Skater", YahooID: pgtype.Int8{Int64: int64(statusHealthyYahooID), Valid: true}},
		{PlayerID: statusUnlistedNHLID, FirstName: "Unlisted", LastName: "Skater", YahooID: pgtype.Int8{Int64: int64(statusUnlistedYahoo), Valid: true}},
	}}
	q.status = statusFixture()
	tool := yahooTestServer(q, nil).GetTool(unrosteredSkatersToolName)

	result := callTool(t, tool.Handler, unrosteredTestArgs())
	require.False(t, result.IsError, resultText(t, result))
	rows := parseCSV(t, resultText(t, result))
	require.Len(t, rows, 3)
	header := rows[0]
	assert.Equal(t, []string{"player_id", "first_name"}, header[:2])
	assert.Equal(t, statusHeader, header[len(header)-len(statusHeader):])
	assert.Equal(t, statusCells(healthyStatus), rows[1][len(header)-len(statusHeader):])
	assert.Equal(t, statusCells(unknownStatus), rows[2][len(header)-len(statusHeader):])
	assert.Equal(t, []string{allowedLeagueKey}, q.status.poolKeys)
}

// TestUnrosteredGoaliesToolShowsInjuredGoalie is the case behind the
// columns: a goalie out for the season must not read as available.
func TestUnrosteredGoaliesToolShowsInjuredGoalie(t *testing.T) {
	q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries(), goalieRows: []sqlcdb.GetUnrosteredGoaliesRow{
		{PlayerID: statusInjuredNHLID, FirstName: "Injured", LastName: "Goalie", YahooID: pgtype.Int8{Int64: int64(statusInjuredYahooID), Valid: true}},
	}}
	q.status = statusFixture()
	tool := yahooTestServer(q, nil).GetTool(unrosteredGoaliesToolName)

	result := callTool(t, tool.Handler, unrosteredTestArgs())
	require.False(t, result.IsError, resultText(t, result))
	rows := parseCSV(t, resultText(t, result))
	require.Len(t, rows, 2)
	assert.Equal(t, statusHeader, rows[0][len(rows[0])-len(statusHeader):])
	assert.Equal(t, statusCells(injuredStatus), rows[1][len(rows[0])-len(statusHeader):])
}

func TestUnrosteredToolsRefuseUnimportedLeague(t *testing.T) {
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		t.Run(name, func(t *testing.T) {
			q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries()}
			tool := yahooTestServer(q, nil).GetTool(name)
			result := callTool(t, tool.Handler, withArg(unrosteredTestArgs(), leagueIDArg, float64(missingLeagueID)))
			assert.True(t, result.IsError)
			assert.Equal(t, fmt.Sprintf("unknown %s %d", leagueIDArg, missingLeagueID), resultText(t, result))
			assert.Empty(t, q.skaters)
			assert.Empty(t, q.goalies)
		})
	}
}

func TestUnrosteredToolsReportErrors(t *testing.T) {
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		t.Run(name+"/query", func(t *testing.T) {
			q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries(), queryErr: errors.New("query failed")}
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, "query failed", resultText(t, result))
			assert.Empty(t, q.status.poolKeys, "no status for rows that failed")
		})
		t.Run(name+"/status", func(t *testing.T) {
			q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries(),
				skaterRows: []sqlcdb.GetUnrosteredSkatersRow{{PlayerID: statusHealthyNHLID}},
				goalieRows: []sqlcdb.GetUnrosteredGoaliesRow{{PlayerID: statusHealthyNHLID}}}
			q.status.eventsErr = errors.New("news down")
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, "list active news events of 1 players: news down", resultText(t, result))
		})
		t.Run(name+"/league", func(t *testing.T) {
			q := &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries()}
			q.lookupErr = errors.New("db down")
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, fmt.Sprintf("load league %d: db down", allowedLeagueID), resultText(t, result))
		})
	}
}
