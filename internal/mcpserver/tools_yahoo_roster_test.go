package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	teamRosterTestTeam int32 = 4
	teamRosterTestDate       = "2026-11-18"
	// pgRosterLaterDate is a later roster day of pgRosterOtherTeamID only,
	// added by TestLatestRosterDatesReadDatabase.
	pgRosterLaterDate = "2026-11-05"
)

// teamRosterQueries serves get_yahoo_roster's two queries.
type teamRosterQueries struct {
	*fakeYahooQueries
	// rows are the roster of teamRosterTestDate, latestRows (or
	// latestRowsErr) the roster of any other date.
	rows          []sqlcdb.YahooRosterPlayer
	rowsErr       error
	latestRows    []sqlcdb.YahooRosterPlayer
	latestRowsErr error
	rosterCalls   []sqlcdb.GetYahooRosterWithPlayersParams
	latest        pgtype.Date
	latestErr     error
	latestCalls   []sqlcdb.GetLatestYahooTeamRosterDateParams
}

func (q *teamRosterQueries) GetYahooRosterWithPlayers(_ context.Context, arg sqlcdb.GetYahooRosterWithPlayersParams) ([]sqlcdb.YahooRosterPlayer, error) {
	q.rosterCalls = append(q.rosterCalls, arg)
	if arg.Date.Time.Format(time.DateOnly) == teamRosterTestDate {
		return q.rows, q.rowsErr
	}
	return q.latestRows, q.latestRowsErr
}

func (q *teamRosterQueries) GetLatestYahooTeamRosterDate(_ context.Context, arg sqlcdb.GetLatestYahooTeamRosterDateParams) (pgtype.Date, error) {
	q.latestCalls = append(q.latestCalls, arg)
	return q.latest, q.latestErr
}

func callTeamRosterTool(t *testing.T, q yahooQueries) *mcp.CallToolResult {
	t.Helper()
	tool := yahooTestServer(q, nil).GetTool("get_yahoo_roster")
	require.NotNil(t, tool)
	return callTool(t, tool.Handler, map[string]any{
		leagueIDArg: float64(allowedLeagueID), "team_id": float64(teamRosterTestTeam), "date": teamRosterTestDate,
	})
}

func TestYahooRosterToolRowsNeedNoLatestDate(t *testing.T) {
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries(),
		rows: []sqlcdb.YahooRosterPlayer{{TeamID: teamRosterTestTeam, SelectedPosition: "C"}}}
	result := callTeamRosterTool(t, q)
	require.False(t, result.IsError, resultText(t, result))
	assert.NotContains(t, resultText(t, result), "no roster imported")
	assert.Empty(t, q.latestCalls)
}

func TestYahooRosterToolDateAfterLatestGivesLatestRoster(t *testing.T) {
	latest := pgtype.Date{Time: time.Date(2026, time.November, 17, 0, 0, 0, 0, time.UTC), Valid: true}
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries(), latest: latest,
		latestRows: []sqlcdb.YahooRosterPlayer{{LeagueID: allowedLeagueID, TeamID: teamRosterTestTeam, Date: latest,
			YahooPlayerID: 7, PlayerKey: "465.p.7", SelectedPosition: "C"}}}
	result := callTeamRosterTool(t, q)
	require.False(t, result.IsError, resultText(t, result))
	first, table, found := strings.Cut(resultText(t, result), "\n")
	require.True(t, found)
	assert.Equal(t, fmt.Sprintf("no roster imported for team %d of league %d on %s, after its latest imported roster; "+
		"this is the latest one, of 2026-11-17:", teamRosterTestTeam, allowedLeagueID, teamRosterTestDate), first)
	lines := strings.Split(strings.TrimSuffix(table, "\n"), "\n")
	require.Len(t, lines, 2)
	assert.True(t, strings.HasPrefix(lines[1], fmt.Sprintf("%d,%d,2026-11-17,7,465.p.7,C,", allowedLeagueID, teamRosterTestTeam)), lines[1])
	require.Len(t, q.rosterCalls, 2)
	assert.Equal(t, sqlcdb.GetYahooRosterWithPlayersParams{LeagueID: allowedLeagueID, TeamID: teamRosterTestTeam, Date: latest},
		q.rosterCalls[1])
}

func TestYahooRosterToolLatestRosterError(t *testing.T) {
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries(),
		latest:        pgtype.Date{Time: time.Date(2026, time.November, 17, 0, 0, 0, 0, time.UTC), Valid: true},
		latestRowsErr: errors.New("connection reset")}
	result := callTeamRosterTool(t, q)
	assert.True(t, result.IsError)
	assert.Equal(t, fmt.Sprintf("load roster of team %d in league %d on 2026-11-17: connection reset",
		teamRosterTestTeam, allowedLeagueID), resultText(t, result))
}

func TestYahooRosterToolDateBeforeLatestGivesLatestDate(t *testing.T) {
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries(),
		latest: pgtype.Date{Time: time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC), Valid: true}}
	result := callTeamRosterTool(t, q)
	require.False(t, result.IsError, resultText(t, result))
	assert.Equal(t, fmt.Sprintf("no roster imported for team %d of league %d on %s; latest imported date: 2026-11-20",
		teamRosterTestTeam, allowedLeagueID, teamRosterTestDate), resultText(t, result))
	assert.Equal(t, []sqlcdb.GetLatestYahooTeamRosterDateParams{{LeagueID: allowedLeagueID, TeamID: teamRosterTestTeam}}, q.latestCalls)
	assert.Len(t, q.rosterCalls, 1)
}

func TestYahooRosterToolTeamWithoutAnyRoster(t *testing.T) {
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries()}
	result := callTeamRosterTool(t, q)
	require.False(t, result.IsError, resultText(t, result))
	assert.Equal(t, fmt.Sprintf("no roster imported for team %d of league %d on %s; no roster of this team has been imported",
		teamRosterTestTeam, allowedLeagueID, teamRosterTestDate), resultText(t, result))
}

func TestYahooRosterToolLatestDateError(t *testing.T) {
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries(), latestErr: errors.New("connection reset")}
	result := callTeamRosterTool(t, q)
	assert.True(t, result.IsError)
	assert.Equal(t, fmt.Sprintf("load latest roster date of team %d in league %d: connection reset",
		teamRosterTestTeam, allowedLeagueID), resultText(t, result))
}

// TestLatestRosterDatesReadDatabase runs both tools on a date with no rows
// against the real queries: the team's latest date counts only its own
// rows, the league's every team's.
func TestLatestRosterDatesReadDatabase(t *testing.T) {
	pool := pgtest.Open(t)
	cleanup := func() {
		deleteTestLeague(t, pool)
		_, err := pool.Exec(context.Background(), `DELETE FROM yahoo_league_players WHERE league_key = $1`, pgTestLeagueKey)
		require.NoError(t, err)
		_, err = pool.Exec(context.Background(), `DELETE FROM players WHERE id = $1`, pgRosterNHLPlayerID)
		require.NoError(t, err)
	}
	cleanup()
	t.Cleanup(cleanup)
	seedLeagueRosters(t, pool)
	_, err := pool.Exec(context.Background(), `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, player_key, selected_position)
		VALUES ($1, $2, $3, $4, $5, 'LW')`, pgTestLeagueID, pgRosterOtherTeamID, pgRosterLaterDate,
		pgRosterNamelessYahooID, fmt.Sprintf("465.p.%d", pgRosterNamelessYahooID))
	require.NoError(t, err)

	server := yahooTestServer(sqlcdb.New(pool), []string{pgTestLeagueKey})
	team := callTool(t, server.GetTool("get_yahoo_roster").Handler, map[string]any{
		leagueIDArg: float64(pgTestLeagueID), "team_id": float64(pgTestTeamID), "date": teamRosterTestDate,
	})
	require.False(t, team.IsError, resultText(t, team))
	first, table, _ := strings.Cut(resultText(t, team), "\n")
	assert.Equal(t, fmt.Sprintf("no roster imported for team %d of league %d on %s, after its latest imported roster; "+
		"this is the latest one, of %s:", pgTestTeamID, pgTestLeagueID, teamRosterTestDate, rosterDate), first)
	// The team's two roster rows of rosterDate, not pgRosterOtherTeamID's later one.
	assert.Len(t, strings.Split(strings.TrimSuffix(table, "\n"), "\n"), 3, table)
	assert.NotContains(t, table, pgRosterLaterDate)

	league := leagueRostersOutput(t, callTool(t, server.GetTool(leagueRostersToolName).Handler,
		map[string]any{leagueIDArg: float64(pgTestLeagueID), "date": teamRosterTestDate}))
	assert.Contains(t, league.header, " roster_rows=0 returned=0 latest_roster_date="+pgRosterLaterDate)
}

func TestYahooRosterToolAddsStatusColumns(t *testing.T) {
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries(), rows: []sqlcdb.YahooRosterPlayer{
		{TeamID: teamRosterTestTeam, SelectedPosition: "G", YahooPlayerID: statusInjuredYahooID,
			NhlPlayerID: pgtype.Int8{Int64: statusInjuredNHLID, Valid: true}},
		{TeamID: teamRosterTestTeam, SelectedPosition: "BN", YahooPlayerID: statusUnlistedYahoo},
	}}
	q.status = statusFixture()
	result := callTeamRosterTool(t, q)
	require.False(t, result.IsError, resultText(t, result))
	rows := parseCSV(t, resultText(t, result))
	require.Len(t, rows, 3)
	n := len(rows[0]) - len(statusHeader)
	assert.Equal(t, statusHeader, rows[0][n:])
	assert.Equal(t, statusCells(injuredStatus), rows[1][n:])
	assert.Equal(t, statusCells(unknownStatus), rows[2][n:])
	assert.Equal(t, []string{allowedLeagueKey}, q.status.poolKeys)
}

func TestYahooRosterToolLatestRosterHasStatusColumns(t *testing.T) {
	latest := pgtype.Date{Time: time.Date(2026, time.November, 17, 0, 0, 0, 0, time.UTC), Valid: true}
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries(), latest: latest,
		latestRows: []sqlcdb.YahooRosterPlayer{{TeamID: teamRosterTestTeam, Date: latest, YahooPlayerID: statusHealthyYahooID}}}
	q.status = statusFixture()
	result := callTeamRosterTool(t, q)
	require.False(t, result.IsError, resultText(t, result))
	_, table, found := strings.Cut(resultText(t, result), "\n")
	require.True(t, found)
	rows := parseCSV(t, table)
	require.Len(t, rows, 2)
	n := len(rows[0]) - len(statusHeader)
	assert.Equal(t, statusHeader, rows[0][n:])
	assert.Equal(t, statusCells(healthyStatus), rows[1][n:])
}

func TestYahooRosterToolReportsStatusErrors(t *testing.T) {
	latest := pgtype.Date{Time: time.Date(2026, time.November, 17, 0, 0, 0, 0, time.UTC), Valid: true}
	for name, q := range map[string]*teamRosterQueries{
		"roster date": {fakeYahooQueries: newFakeYahooQueries(),
			rows: []sqlcdb.YahooRosterPlayer{{TeamID: teamRosterTestTeam, YahooPlayerID: statusHealthyYahooID}}},
		"latest roster": {fakeYahooQueries: newFakeYahooQueries(), latest: latest,
			latestRows: []sqlcdb.YahooRosterPlayer{{TeamID: teamRosterTestTeam, YahooPlayerID: statusHealthyYahooID}}},
	} {
		t.Run(name, func(t *testing.T) {
			q.status.poolErr = errors.New("pool down")
			result := callTeamRosterTool(t, q)
			assert.True(t, result.IsError)
			assert.Equal(t, "load player pool of league "+allowedLeagueKey+": pool down", resultText(t, result))
		})
	}
}

func TestYahooRosterToolRefusesUnimportedLeague(t *testing.T) {
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries()}
	tool := yahooTestServer(q, nil).GetTool("get_yahoo_roster")
	result := callTool(t, tool.Handler, map[string]any{
		leagueIDArg: float64(missingLeagueID), "team_id": float64(teamRosterTestTeam), "date": teamRosterTestDate,
	})
	assert.True(t, result.IsError)
	assert.Equal(t, fmt.Sprintf("unknown %s %d", leagueIDArg, missingLeagueID), resultText(t, result))
	assert.Empty(t, q.rosterCalls)
}

func TestYahooRosterToolReportsQueryErrors(t *testing.T) {
	q := &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries(), rowsErr: errors.New("query failed")}
	result := callTeamRosterTool(t, q)
	assert.True(t, result.IsError)
	assert.Equal(t, "query failed", resultText(t, result))
	assert.Empty(t, q.latestCalls)

	q = &teamRosterQueries{fakeYahooQueries: newFakeYahooQueries()}
	q.lookupErr = errors.New("db down")
	result = callTeamRosterTool(t, q)
	assert.True(t, result.IsError)
	assert.Equal(t, fmt.Sprintf("load league %d: db down", allowedLeagueID), resultText(t, result))
}
