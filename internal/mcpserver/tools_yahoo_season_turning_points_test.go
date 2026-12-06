package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type turningPointQueries struct {
	*fakeYahooQueries
	categories      []sqlcdb.YahooLeagueStatCategory
	standings       []sqlcdb.YahooTeamSummary
	production      []sqlcdb.ListYahooLeagueRosterDailyProductionRow
	productionCalls []sqlcdb.ListYahooLeagueRosterDailyProductionParams
	moves           []sqlcdb.ListYahooSeasonTransactionPlayersRow
	categoriesErr   error
	standingsErr    error
	productionErr   error
	transactionsErr error
}

func newTurningPointQueries() *turningPointQueries {
	base := newFakeYahooQueries()
	base.leagues[0] = sqlcdb.YahooLeague{ID: allowedLeagueID, LeagueKey: allowedLeagueKey,
		Season: 2026, NumTeams: 2, ScoringType: "head",
		StartDate: pgDate("2026-10-01"), EndDate: pgDate("2026-10-03")}
	return &turningPointQueries{fakeYahooQueries: base}
}

func (q *turningPointQueries) GetYahooLeagueStatCategories(context.Context, int32) ([]sqlcdb.YahooLeagueStatCategory, error) {
	return q.categories, q.categoriesErr
}

func (q *turningPointQueries) GetYahooTeamSummariesByLeague(context.Context, int32) ([]sqlcdb.YahooTeamSummary, error) {
	return q.standings, q.standingsErr
}

func (q *turningPointQueries) ListYahooLeagueRosterDailyProduction(_ context.Context,
	params sqlcdb.ListYahooLeagueRosterDailyProductionParams,
) ([]sqlcdb.ListYahooLeagueRosterDailyProductionRow, error) {
	q.productionCalls = append(q.productionCalls, params)
	return q.production, q.productionErr
}

func (q *turningPointQueries) ListYahooSeasonTransactionPlayers(context.Context,
	int32,
) ([]sqlcdb.ListYahooSeasonTransactionPlayersRow, error) {
	return q.moves, q.transactionsErr
}

func TestYahooSeasonTurningPointsToolBuildsSourceLinkedHindsight(t *testing.T) {
	q := turningPointFixture()
	result := callTurningPointTool(t, q, nil)
	require.False(t, result.IsError, resultText(t, result))

	var got yahooSeasonTurningPoints
	require.NoError(t, json.Unmarshal([]byte(resultText(t, result)), &got))
	assert.Equal(t, int32(20262027), got.Season)
	assert.Equal(t, "2026-10-01", got.From)
	assert.Equal(t, "2026-10-03", got.Through)
	require.Len(t, q.productionCalls, 1)
	assert.Equal(t, pgDate("2026-10-01"), q.productionCalls[0].FromDate)
	assert.Equal(t, pgDate("2026-10-03"), q.productionCalls[0].ToDate)
	require.Len(t, got.StandingsSwings, 1)
	assert.Equal(t, documentary.StandingSwing{
		Date: "2026-10-02", PreviousDate: "2026-10-01", TeamID: 1,
		PreviousRank: 2, Rank: 1, Places: 1, Tied: true,
		SourceKeys:  []string{"league:1001/team:1/date:2026-10-01", "league:1001/team:1/date:2026-10-02"},
		Perspective: documentary.PerspectiveKnownAtTime,
	}, got.StandingsSwings[0])
	require.Len(t, got.MoveProduction, 1)
	assert.Equal(t, "move-1", got.MoveProduction[0].MoveKey)
	assert.Equal(t, 2.0, *got.MoveProduction[0].Categories[0].Value)
	require.Len(t, got.BenchProduction, 1)
	assert.Equal(t, 1, got.BenchProduction[0].Days)
	assert.Zero(t, *got.BenchProduction[0].Categories[0].Value)
	assert.InDelta(t, 0.9, *got.BenchProduction[0].Categories[1].Value, 1e-12)
	assert.Equal(t, []string{"game:3", "league:1001/team:1/date:2026-10-03/player:11"},
		got.BenchProduction[0].SourceKeys)
	for _, attribution := range append(got.MoveProduction, got.BenchProduction...) {
		assert.NotEqual(t, int32(12), attribution.PlayerID, "injured-reserve production is excluded")
		assert.NotEqual(t, int32(13), attribution.PlayerID, "not-active production is excluded")
		assert.NotContains(t, attribution.SourceKeys, "game:4")
		assert.NotContains(t, attribution.SourceKeys, "game:5")
	}
}

func TestYahooSeasonTurningPointsToolReportsSameDayMoveAmbiguity(t *testing.T) {
	q := turningPointFixture()
	q.production = append(q.production, sqlcdb.ListYahooLeagueRosterDailyProductionRow{
		Date: pgDate("2026-10-01"), TeamID: 1, YahooPlayerID: 11, SelectedPosition: "C", Goals: 9,
	})
	result := callTurningPointTool(t, q, nil)
	require.False(t, result.IsError, resultText(t, result))

	var got yahooSeasonTurningPoints
	require.NoError(t, json.Unmarshal([]byte(resultText(t, result)), &got))
	require.Len(t, got.RosterAmbiguities, 1)
	assert.Equal(t, "2026-10-01", got.RosterAmbiguities[0].Date)
	assert.Contains(t, got.RosterAmbiguities[0].SourceKeys, "move-1")
	assert.Equal(t, 2.0, *got.MoveProduction[0].Categories[0].Value,
		"ambiguous same-day goals are excluded")
}

func TestYahooSeasonTurningPointsToolAppliesRequestedRange(t *testing.T) {
	q := turningPointFixture()
	result := callTurningPointTool(t, q, map[string]any{
		timelineFromArg: "2026-10-02", timelineThroughArg: "2026-10-02",
	})
	require.False(t, result.IsError, resultText(t, result))

	var got yahooSeasonTurningPoints
	require.NoError(t, json.Unmarshal([]byte(resultText(t, result)), &got))
	assert.Equal(t, "2026-10-02", got.From)
	assert.Equal(t, "2026-10-02", got.Through)
	require.Len(t, q.productionCalls, 1)
	assert.Equal(t, pgDate("2026-10-02"), q.productionCalls[0].FromDate)
	assert.Equal(t, pgDate("2026-10-02"), q.productionCalls[0].ToDate)
	assert.Empty(t, got.StandingsSwings)
	assert.Empty(t, got.MoveProduction, "a move before the requested range is not attributed")
}

func TestYahooSeasonTurningPointsToolRejectsUnsupportedCategory(t *testing.T) {
	q := turningPointFixture()
	q.categories = append(q.categories, sqlcdb.YahooLeagueStatCategory{
		StatID: 999, Abbr: "Mystery", Enabled: true, SortOrder: pgtype.Int2{Int16: draft.StoredSortOrderHigher, Valid: true},
	})
	result := callTurningPointTool(t, q, nil)
	assert.True(t, result.IsError)
	assert.Equal(t, "league 1001 has unsupported turning-point categories: [Mystery]", resultText(t, result))
}

func TestYahooSeasonTurningPointsToolRejectsRulesItCannotApplyExactly(t *testing.T) {
	q := turningPointFixture()
	q.leagues[0].ScoringType = "point"
	result := callTurningPointTool(t, q, nil)
	assert.True(t, result.IsError)
	assert.Equal(t, `league 1001 scoring type "point" is unsupported for turning points`, resultText(t, result))

	q = turningPointFixture()
	q.categories = nil
	result = callTurningPointTool(t, q, nil)
	assert.True(t, result.IsError)
	assert.Equal(t, "league 1001 has no supported scoring categories", resultText(t, result))
}

func TestYahooSeasonTurningPointsToolReportsQueryFailures(t *testing.T) {
	queryErr := errors.New("database down")
	tests := []struct {
		set  func(*turningPointQueries)
		want string
	}{
		{func(q *turningPointQueries) { q.categoriesErr = queryErr }, "load turning-point categories of league 1001: database down"},
		{func(q *turningPointQueries) { q.standingsErr = queryErr }, "load turning-point standings of league 1001: database down"},
		{func(q *turningPointQueries) { q.productionErr = queryErr }, "load turning-point production of league 1001: database down"},
		{func(q *turningPointQueries) { q.transactionsErr = queryErr }, "load turning-point moves of league 1001: database down"},
	}
	for _, test := range tests {
		q := turningPointFixture()
		test.set(q)
		result := callTurningPointTool(t, q, nil)
		assert.True(t, result.IsError)
		assert.Equal(t, test.want, resultText(t, result))
	}
}

func turningPointFixture() *turningPointQueries {
	q := newTurningPointQueries()
	q.categories = []sqlcdb.YahooLeagueStatCategory{
		{StatID: 1, Abbr: "G", Enabled: true, PositionType: "P",
			SortOrder: pgtype.Int2{Int16: draft.StoredSortOrderHigher, Valid: true}},
		{StatID: 26, Abbr: "SV%", Enabled: true, PositionType: "G",
			SortOrder: pgtype.Int2{Int16: draft.StoredSortOrderHigher, Valid: true}},
	}
	q.standings = []sqlcdb.YahooTeamSummary{
		standingRow("2026-10-01", 1, 2), standingRow("2026-10-01", 2, 1),
		standingRow("2026-10-02", 1, 1), standingRow("2026-10-02", 2, 1),
	}
	q.production = []sqlcdb.ListYahooLeagueRosterDailyProductionRow{
		{Date: pgDate("2026-10-02"), TeamID: 1, YahooPlayerID: 11, SelectedPosition: "C", Goals: 2, GameIds: []int64{2}},
		{Date: pgDate("2026-10-03"), TeamID: 1, YahooPlayerID: 11, SelectedPosition: draft.SlotBench,
			Saves: 9, ShotsAgainst: 10, GameIds: []int64{3}},
		{Date: pgDate("2026-10-03"), TeamID: 1, YahooPlayerID: 12, SelectedPosition: draft.SlotInjuredReserve,
			Goals: 99, GameIds: []int64{4}},
		{Date: pgDate("2026-10-03"), TeamID: 1, YahooPlayerID: 13, SelectedPosition: draft.SlotNotActive,
			Goals: 98, GameIds: []int64{5}},
	}
	q.moves = []sqlcdb.ListYahooSeasonTransactionPlayersRow{{TransactionKey: "move-1", TransactionType: "add",
		Timestamp: pgtype.Int8{Int64: mustInstant("2026-10-01T17:00:00Z").Unix(), Valid: true}, YahooPlayerID: 11,
		DestinationTeamID: pgtype.Int4{Int32: 1, Valid: true}}}
	return q
}

func standingRow(value string, teamID, rank int32) sqlcdb.YahooTeamSummary {
	return sqlcdb.YahooTeamSummary{LeagueID: allowedLeagueID, TeamID: teamID, Date: pgDate(value),
		StandingsCapturedAt: pgInstant(value + "T12:00:00Z"), StandingsRank: pgtype.Int4{Int32: rank, Valid: true}}
}

func callTurningPointTool(t *testing.T, q yahooQueries, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	tool := yahooTestServer(q, nil).GetTool(yahooSeasonTurningPointsToolName)
	require.NotNil(t, tool)
	all := map[string]any{leagueIDArg: float64(allowedLeagueID)}
	for name, value := range args {
		all[name] = value
	}
	return callTool(t, tool.Handler, all)
}
