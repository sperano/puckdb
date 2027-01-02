package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	// rosterDate is what GetLatestYahooLeagueRosterDateOnOrBefore returns
	// (the reference date unless a test sets it), or rosterDateErr.
	rosterDate     pgtype.Date
	rosterDateErr  error
	rosterDateArgs []sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams
	// coverage is what GetYahooLeagueRosterDayCoverage returns (every team
	// rostered unless a test sets it), or coverageErr.
	coverage     sqlcdb.GetYahooLeagueRosterDayCoverageRow
	coverageErr  error
	coverageArgs []sqlcdb.GetYahooLeagueRosterDayCoverageParams
}

// unrosteredTestTeams is how many teams the fake league has.
const unrosteredTestTeams int32 = 12

func newUnrosteredQueries() *unrosteredYahooQueries {
	return &unrosteredYahooQueries{fakeYahooQueries: newFakeYahooQueries(), rosterDate: mustDate(unrosteredTestDate),
		coverage: sqlcdb.GetYahooLeagueRosterDayCoverageRow{Teams: unrosteredTestTeams, RosteredTeams: unrosteredTestTeams}}
}

func (q *unrosteredYahooQueries) GetYahooLeagueRosterDayCoverage(_ context.Context, arg sqlcdb.GetYahooLeagueRosterDayCoverageParams) (sqlcdb.GetYahooLeagueRosterDayCoverageRow, error) {
	q.coverageArgs = append(q.coverageArgs, arg)
	return q.coverage, q.coverageErr
}

func (q *unrosteredYahooQueries) GetLatestYahooLeagueRosterDateOnOrBefore(_ context.Context, arg sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams) (pgtype.Date, error) {
	q.rosterDateArgs = append(q.rosterDateArgs, arg)
	return q.rosterDate, q.rosterDateErr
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
	q := newUnrosteredQueries()
	tool := yahooTestServer(q, nil).GetTool(unrosteredSkatersToolName)

	result := callTool(t, tool.Handler, unrosteredTestArgs())
	require.False(t, result.IsError, resultText(t, result))
	assert.Equal(t, []sqlcdb.GetUnrosteredSkatersParams{{
		AsOf: mustDate(unrosteredTestDate), RosterDate: mustDate(unrosteredTestDate), RecentDays: defaultRecentFormDays, Season: testSeasonID,
		LeagueID: allowedLeagueID, ResultLimit: defaultResultLimit,
	}}, q.skaters)
}

func TestUnrosteredGoaliesToolPassesMinToiAndRecentDays(t *testing.T) {
	const recentDays = 14
	q := newUnrosteredQueries()
	tool := yahooTestServer(q, nil).GetTool(unrosteredGoaliesToolName)

	result := callTool(t, tool.Handler, withArg(unrosteredTestArgs(), unrosteredRecentDaysArg, float64(recentDays)))
	require.False(t, result.IsError, resultText(t, result))
	assert.Equal(t, []sqlcdb.GetUnrosteredGoaliesParams{{
		AsOf: mustDate(unrosteredTestDate), RosterDate: mustDate(unrosteredTestDate), RecentDays: recentDays, Season: testSeasonID,
		MinToiSeconds: minGoalieAppearanceSeconds, LeagueID: allowedLeagueID, ResultLimit: defaultResultLimit,
	}}, q.goalies)
}

func TestUnrosteredToolPassesExplicitZeroLimit(t *testing.T) {
	q := newUnrosteredQueries()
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
				q := newUnrosteredQueries()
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
	q := newUnrosteredQueries()
	q.skaterRows = []sqlcdb.GetUnrosteredSkatersRow{
		{PlayerID: statusHealthyNHLID, FirstName: "Healthy", LastName: "Skater", YahooID: pgtype.Int8{Int64: int64(statusHealthyYahooID), Valid: true}},
		{PlayerID: statusUnlistedNHLID, FirstName: "Unlisted", LastName: "Skater", YahooID: pgtype.Int8{Int64: int64(statusUnlistedYahoo), Valid: true}},
	}
	q.status = statusFixture()
	tool := yahooTestServer(q, nil).GetTool(unrosteredSkatersToolName)

	result := callTool(t, tool.Handler, unrosteredTestArgs())
	require.False(t, result.IsError, resultText(t, result))
	lines, rows := unrosteredCSV(t, resultText(t, result))
	assert.Equal(t, []string{sameDayRosterLine}, lines)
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
	q := newUnrosteredQueries()
	q.goalieRows = []sqlcdb.GetUnrosteredGoaliesRow{
		{PlayerID: statusInjuredNHLID, FirstName: "Injured", LastName: "Goalie", YahooID: pgtype.Int8{Int64: int64(statusInjuredYahooID), Valid: true}},
	}
	q.status = statusFixture()
	tool := yahooTestServer(q, nil).GetTool(unrosteredGoaliesToolName)

	result := callTool(t, tool.Handler, unrosteredTestArgs())
	require.False(t, result.IsError, resultText(t, result))
	lines, rows := unrosteredCSV(t, resultText(t, result))
	assert.Equal(t, []string{sameDayRosterLine}, lines)
	require.Len(t, rows, 2)
	assert.Equal(t, statusHeader, rows[0][len(rows[0])-len(statusHeader):])
	assert.Equal(t, statusCells(injuredStatus), rows[1][len(rows[0])-len(statusHeader):])
}

func TestUnrosteredToolsRefuseUnimportedLeague(t *testing.T) {
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		t.Run(name, func(t *testing.T) {
			q := newUnrosteredQueries()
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
			q := newUnrosteredQueries()
			q.queryErr = errors.New("query failed")
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, "query failed", resultText(t, result))
			assert.Empty(t, q.status.poolKeys, "no status for rows that failed")
		})
		t.Run(name+"/status", func(t *testing.T) {
			q := newUnrosteredQueries()
			q.skaterRows = []sqlcdb.GetUnrosteredSkatersRow{{PlayerID: statusHealthyNHLID}}
			q.goalieRows = []sqlcdb.GetUnrosteredGoaliesRow{{PlayerID: statusHealthyNHLID}}
			q.status.eventsErr = errors.New("news down")
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, "list active news events of 1 players: news down", resultText(t, result))
		})
		t.Run(name+"/league", func(t *testing.T) {
			q := newUnrosteredQueries()
			q.lookupErr = errors.New("db down")
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, fmt.Sprintf("load league %d: db down", allowedLeagueID), resultText(t, result))
		})
	}
}

// sameDayRosterLine is the header of a call whose date has a roster.
const sameDayRosterLine = "# roster_date=" + unrosteredTestDate + " date=" + unrosteredTestDate

// unrosteredCSV splits an unrostered tool's text into its leading '# '
// header lines and its CSV rows.
func unrosteredCSV(t *testing.T, text string) ([]string, [][]string) {
	t.Helper()
	var lines []string
	for strings.HasPrefix(text, "# ") {
		line, rest, found := strings.Cut(text, "\n")
		require.True(t, found, "a header line ends with a newline")
		lines = append(lines, line)
		text = rest
	}
	return lines, parseCSV(t, text)
}

// TestUnrosteredToolsLeaveOutLatestRosterBeforeDate is the regression: a
// date with no imported roster (today, before the import) must leave out
// the players of the latest roster before it, not nobody.
func TestUnrosteredToolsLeaveOutLatestRosterBeforeDate(t *testing.T) {
	const rosterDay = "2025-10-07"
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		t.Run(name, func(t *testing.T) {
			q := newUnrosteredQueries()
			q.rosterDate = mustDate(rosterDay)
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			require.False(t, result.IsError, resultText(t, result))

			assert.Equal(t, []sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams{
				{LeagueID: allowedLeagueID, OnOrBefore: mustDate(unrosteredTestDate)},
			}, q.rosterDateArgs)
			if name == unrosteredSkatersToolName {
				require.Len(t, q.skaters, 1)
				assert.Equal(t, mustDate(rosterDay), q.skaters[0].RosterDate)
				assert.Equal(t, mustDate(unrosteredTestDate), q.skaters[0].AsOf, "the stats still run through date")
			} else {
				require.Len(t, q.goalies, 1)
				assert.Equal(t, mustDate(rosterDay), q.goalies[0].RosterDate)
				assert.Equal(t, mustDate(unrosteredTestDate), q.goalies[0].AsOf, "the stats still run through date")
			}
			assert.Equal(t, "# roster_date=2025-10-07 date=2025-10-08\n"+
				"# warning: no roster imported for 2025-10-08; players on a team of the league on 2025-10-07 are left out, "+
				"so adds and drops made since then are not reflected\n"+noResultsText, resultText(t, result))
		})
	}
}

func TestUnrosteredToolsWarnOfStaleRoster(t *testing.T) {
	q := newUnrosteredQueries()
	q.rosterDate = mustDate("2025-10-06")
	result := callTool(t, yahooTestServer(q, nil).GetTool(unrosteredGoaliesToolName).Handler, unrosteredTestArgs())
	require.False(t, result.IsError, resultText(t, result))
	assert.Equal(t, "# roster_date=2025-10-06 date=2025-10-08\n"+
		"# warning: no roster imported for 2025-10-08; players on a team of the league on 2025-10-06 are left out, "+
		"so adds and drops made since then are not reflected\n"+
		"# warning: stale rosters: the latest imported roster is 2 days before 2025-10-08; players listed may have "+
		"been picked up since, so check them on Yahoo before recommending them\n"+noResultsText, resultText(t, result))
}

func TestUnrosteredToolsRefuseLeagueWithoutRoster(t *testing.T) {
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		t.Run(name, func(t *testing.T) {
			q := newUnrosteredQueries()
			q.rosterDate = pgtype.Date{}
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, fmt.Sprintf("league %d has no roster imported on or before %s, so rostered players "+
				"cannot be told from free agents; no list is given", allowedLeagueID, unrosteredTestDate), resultText(t, result))
			assert.Empty(t, q.skaters)
			assert.Empty(t, q.goalies)
		})
	}
}

func TestUnrosteredToolsReportRosterDateError(t *testing.T) {
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		t.Run(name, func(t *testing.T) {
			q := newUnrosteredQueries()
			q.rosterDateErr = errors.New("db down")
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, fmt.Sprintf("load roster date of league %d on or before %s: db down", allowedLeagueID, unrosteredTestDate),
				resultText(t, result))
			assert.Empty(t, q.skaters)
			assert.Empty(t, q.goalies)
		})
	}
}

// TestUnrosteredToolsWarnOfPartialRosterDay: the roster day is the latest day
// with any team's rows, so a day imported for only some teams must say so.
func TestUnrosteredToolsWarnOfPartialRosterDay(t *testing.T) {
	const (
		rosterDay     = "2025-10-07"
		rosteredTeams = 5
	)
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		t.Run(name, func(t *testing.T) {
			q := newUnrosteredQueries()
			q.rosterDate = mustDate(rosterDay)
			q.coverage.RosteredTeams = rosteredTeams
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			require.False(t, result.IsError, resultText(t, result))
			assert.Equal(t, []sqlcdb.GetYahooLeagueRosterDayCoverageParams{
				{LeagueID: allowedLeagueID, RosterDate: mustDate(rosterDay)},
			}, q.coverageArgs, "coverage of the roster day, not of date")
			assert.Equal(t, "# roster_date=2025-10-07 date=2025-10-08\n"+
				"# warning: partial rosters: only 5 of the league's 12 teams have a roster imported for 2025-10-07; "+
				"players of the other teams may be listed, so check them on Yahoo before recommending them\n"+
				"# warning: no roster imported for 2025-10-08; players on a team of the league on 2025-10-07 are left out, "+
				"so adds and drops made since then are not reflected\n"+noResultsText, resultText(t, result))
		})
	}
}

func TestUnrosteredToolsReportRosterCoverageError(t *testing.T) {
	for _, name := range []string{unrosteredSkatersToolName, unrosteredGoaliesToolName} {
		t.Run(name, func(t *testing.T) {
			q := newUnrosteredQueries()
			q.coverageErr = errors.New("db down")
			result := callTool(t, yahooTestServer(q, nil).GetTool(name).Handler, unrosteredTestArgs())
			assert.True(t, result.IsError)
			assert.Equal(t, fmt.Sprintf("count teams with a roster of league %d on %s: db down", allowedLeagueID, unrosteredTestDate),
				resultText(t, result))
			assert.Empty(t, q.skaters)
			assert.Empty(t, q.goalies)
		})
	}
}
