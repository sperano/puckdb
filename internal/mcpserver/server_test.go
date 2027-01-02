package mcpserver

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/chemistry"
	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/fixtures/draftfixtures"
	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/similarity"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagealert"
	"github.com/sperano/puckdb/internal/usagechange"
	"github.com/sperano/puckdb/internal/xgpublish"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// expectedNHLTools lists every tool the nhl toolset registers.
// Update this list whenever a new NHL tool is added.
var expectedNHLTools = []string{
	// Resolution (5)
	"search_player",
	"find_team",
	"list_teams",
	"list_seasons",
	"list_franchises",
	// Players (11)
	"get_player",
	"get_players_by_team",
	"get_players_by_position",
	"get_players_by_birthplace",
	"get_active_players",
	"get_player_career_totals",
	"get_player_awards",
	"get_awards",
	"get_player_roster_history",
	"get_player_three_stars",
	"get_season_roster",
	// Games (8)
	"get_game",
	"get_games_by_date",
	"get_games_by_season",
	"get_games_by_team",
	"get_games_by_team_and_season",
	"get_game_three_stars",
	"get_game_broadcasts",
	"get_game_summary",
	// Stats (12)
	"get_game_skater_stats",
	"get_game_goalie_stats",
	"get_game_skater_stats_by_team",
	"get_game_goalie_stats_by_team",
	"get_skater_season_totals",
	"get_goalie_season_totals",
	"get_skater_game_log",
	"get_goalie_game_log",
	"get_club_skater_stats",
	"get_club_goalie_stats",
	skaterThresholdToolName,
	goalieThresholdToolName,
	// Season stats (2)
	"get_skater_season_stats",
	"get_goalie_season_stats",
	// Recent form (1)
	"get_recent_form",
	// Comparisons (3)
	compareSkatersToolName,
	playerNHLSeasonsToolName,
	teamRecentResultsToolName,
	// Standings (4)
	"get_standings_by_date",
	"get_standings_by_season",
	"get_standings_by_season_and_date",
	"get_standings_by_team",
	// Edge (3)
	"get_edge_skater_stats",
	"get_edge_goalie_stats",
	"get_edge_team_stats",
	"get_edge_leaders",
	// Playoffs (5)
	"list_games",
	"get_playoff_games",
	"get_playoff_series",
	"get_stanley_cup_finals",
	"get_stanley_cup_winners",
	// Play events (2)
	"get_game_play_events",
	"get_first_matching_event_per_team",
	// Linemates (1)
	"get_player_linemates",
	// Team summary (1)
	"get_team_season_summary",
	// Team schedule (1)
	"get_team_schedule",
	// Precomputed player features (1)
	playerFeaturesToolName,
	// Player change radar (2)
	playerUsageAlertsToolName,
	teamUsageAlertsToolName,
	// Explained player-season similarity (1)
	playerSimilarityToolName,
	// Descriptive teammate chemistry network (1)
	playerChemistryToolName,
	xgShotMapToolName,
	xgQualityToolName,
	// Historical curiosity engine (9)
	comebacksToolName,
	teamStreaksToolName,
	playerStreaksToolName,
	teamFirstShotsToolName,
	playerFirstShotsToolName,
	statLinesToolName,
	milestonesToolName,
	playerMilestonesToolName,
	upcomingMilestonesToolName,
}

// expectedYahooTools lists every tool the yahoo toolset registers.
// Update this list whenever a new Yahoo tool is added.
var expectedYahooTools = []string{
	"get_yahoo_leagues",
	"get_yahoo_matchup_scenarios",
	"get_yahoo_teams_by_league",
	"get_yahoo_roster",
	"get_yahoo_league_rosters",
	teamValuesToolName,
	weekPlanToolName,
	tradeToolName,
	"get_yahoo_player_ownership",
	"get_yahoo_roto_standings",
	yahooTeamStandingsToolName,
	"get_yahoo_season_team_totals",
	"get_unrostered_skaters",
	"get_unrostered_goalies",
	"get_yahoo_matchups",
	"get_yahoo_draft_results",
	"get_yahoo_league_settings",
	"get_yahoo_league_players",
	transactionsToolName,
	yahooSeasonTimelineToolName,
	yahooSeasonTurningPointsToolName,
	"get_draft_leagues",
	draftRankingsToolName,
	draftPlayerDetailToolName,
	draftOverridesToolName,
	draftPoolToolName,
	draftRulesReportToolName,
}

// expectedNewsTools lists every tool the news toolset registers.
// Update this list whenever a new news tool is added.
var expectedNewsTools = []string{
	"get_player_news",
	"get_news_coverage",
	recentNewsToolName,
}

// registeredToolNames builds a server for opts and returns its tool names.
// NewServer accepts *sqlcdb.Queries; nil is fine here because only the
// registrations are inspected, no tool is invoked.
func registeredToolNames(t *testing.T, opts Options) []string {
	t.Helper()
	srv, err := NewServer((*sqlcdb.Queries)(nil), opts)
	require.NoError(t, err)
	names := make([]string, 0, len(srv.ListTools()))
	for name := range srv.ListTools() {
		names = append(names, name)
	}
	return names
}

func TestNewServer_RegistersSelectedToolsets(t *testing.T) {
	tests := []struct {
		name     string
		toolsets []Toolset
		want     []string
	}{
		{"nhl", []Toolset{ToolsetNHL}, expectedNHLTools},
		{"yahoo", []Toolset{ToolsetYahoo}, expectedYahooTools},
		{"news", []Toolset{ToolsetNews}, expectedNewsTools},
		{"nhl and yahoo", []Toolset{ToolsetNHL, ToolsetYahoo}, append(slices.Clone(expectedNHLTools), expectedYahooTools...)},
		{"all", []Toolset{ToolsetNHL, ToolsetYahoo, ToolsetNews},
			slices.Concat(expectedNHLTools, expectedYahooTools, expectedNewsTools)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			names := registeredToolNames(t, Options{
				Toolsets: tt.toolsets, Draft: emptyDraftService(), WeeklyPlans: &fakeWeekPlanner{}, Trades: &fakeTradeComparer{}, MatchupScenarios: &fakeScenarioRunner{}, PlayerFeatures: capturingFeatureReader{},
				UsageAlerts: capturingAlertReader{}, Similarity: capturingSimilarityExplorer{}, Chemistry: capturingChemistryExplorer{}, XG: capturingXGReader{},
				Curiosity: &fakeCuriosityReader{},
			})
			assert.ElementsMatch(t, tt.want, names, "update expectedNHLTools/expectedYahooTools/expectedNewsTools when adding tools")
		})
	}
}

// TestToolsetsDoNotOverlap pins the clean cut between the toolsets: a
// combined server must not silently replace one toolset's tool with the
// other's.
func TestToolsetsDoNotOverlap(t *testing.T) {
	for _, name := range expectedYahooTools {
		assert.NotContains(t, expectedNHLTools, name)
	}
	for _, name := range expectedNewsTools {
		assert.NotContains(t, expectedNHLTools, name)
		assert.NotContains(t, expectedYahooTools, name)
	}
}

func TestNewServer_RejectsInvalidOptions(t *testing.T) {
	_, err := NewServer((*sqlcdb.Queries)(nil), Options{})
	require.ErrorContains(t, err, "no toolset selected")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{"espn"}})
	require.ErrorContains(t, err, `unknown toolset "espn"`)

	features, alerts, explorer, chemistryExplorer := capturingFeatureReader{}, capturingAlertReader{}, capturingSimilarityExplorer{}, capturingChemistryExplorer{}
	_, err = NewServer((*sqlcdb.Queries)(nil), Options{
		Toolsets: []Toolset{ToolsetNHL, ToolsetYahoo}, PlayerFeatures: features, UsageAlerts: alerts, Similarity: explorer, Chemistry: chemistryExplorer, XG: capturingXGReader{}, Curiosity: &fakeCuriosityReader{},
	})
	require.ErrorContains(t, err, "the yahoo toolset needs a draft ranking service")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetYahoo}, Draft: emptyDraftService()})
	require.EqualError(t, err, "the yahoo toolset needs a weekly planner")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetYahoo}, Draft: emptyDraftService(), WeeklyPlans: &fakeWeekPlanner{}})
	require.EqualError(t, err, "the yahoo toolset needs a trade comparer")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetYahoo}, Draft: emptyDraftService(), WeeklyPlans: &fakeWeekPlanner{},
		Trades: &fakeTradeComparer{}})
	require.EqualError(t, err, "the yahoo toolset needs a matchup scenario runner")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetNHL}, UsageAlerts: alerts})
	require.EqualError(t, err, "the nhl toolset needs a player feature reader")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetNHL}, PlayerFeatures: features})
	require.EqualError(t, err, "the nhl toolset needs a usage alert reader")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetNHL}, PlayerFeatures: features, UsageAlerts: alerts})
	require.EqualError(t, err, "the nhl toolset needs a similarity explorer")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetNHL}, PlayerFeatures: features, UsageAlerts: alerts, Similarity: explorer})
	require.EqualError(t, err, "the nhl toolset needs a chemistry explorer")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetNHL}, PlayerFeatures: features, UsageAlerts: alerts, Similarity: explorer, Chemistry: chemistryExplorer})
	require.EqualError(t, err, "the nhl toolset needs an xg reader")
	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetNHL}, PlayerFeatures: features, UsageAlerts: alerts, Similarity: explorer, Chemistry: chemistryExplorer, XG: capturingXGReader{}})
	require.EqualError(t, err, "the nhl toolset needs a curiosity reader")
	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetNHL}, PlayerFeatures: features, UsageAlerts: alerts, Similarity: explorer, Chemistry: chemistryExplorer, XG: capturingXGReader{}, Curiosity: &fakeCuriosityReader{}})
	require.NoError(t, err, "the nhl toolset alone needs no draft ranking service")

	_, err = NewServer((*sqlcdb.Queries)(nil), Options{Toolsets: []Toolset{ToolsetNews}})
	require.NoError(t, err, "the news toolset needs no draft ranking service")
}

// emptyDraftService is a draft ranking service over a store holding only
// the fixture league's rules.
func emptyDraftService() *draftrank.Service {
	return draftrank.NewService(draftfixtures.NewStore(), nil, draftrank.ServiceOptions{})
}

// capturingDB is a sqlcdb.DBTX that records every statement and answers
// with no rows, so a handler test can see whether and with which
// arguments a call reached SQL without a database.
type capturingDB struct {
	calls []capturedQuery
}

type capturedQuery struct {
	sql  string
	args []any
}

func (d *capturingDB) record(sql string, args []any) {
	d.calls = append(d.calls, capturedQuery{sql: sql, args: args})
}

func (d *capturingDB) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	d.record(sql, args)
	return pgconn.CommandTag{}, nil
}

func (d *capturingDB) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	d.record(sql, args)
	return noRows{}, nil
}

func (d *capturingDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	d.record(sql, args)
	return noRow{}
}

func (d *capturingDB) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	panic("CopyFrom is not used by read-only tools")
}

func (d *capturingDB) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults {
	panic("SendBatch is not used by read-only tools")
}

// args returns the arguments of every captured statement, in order.
func (d *capturingDB) args() []any {
	var all []any
	for _, call := range d.calls {
		all = append(all, call.args...)
	}
	return all
}

type noRow struct{}

func (noRow) Scan(...any) error { return pgx.ErrNoRows }

type noRows struct{}

func (noRows) Close()                                       {}
func (noRows) Err() error                                   { return nil }
func (noRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (noRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (noRows) Next() bool                                   { return false }
func (noRows) Scan(...any) error                            { return pgx.ErrNoRows }
func (noRows) Values() ([]any, error)                       { return nil, nil }
func (noRows) RawValues() [][]byte                          { return nil }
func (noRows) Conn() *pgx.Conn                              { return nil }
func (noRows) TypeMap() *pgtype.Map                         { return nil }

// capturingFeatureReader records each player feature read in db, as the
// store's boundary receives it, and answers that the season has no
// snapshot.
type capturingFeatureReader struct {
	db *capturingDB
}

func (r capturingFeatureReader) Read(_ context.Context, req playerfeature.ReadRequest) (playerfeature.ReadResult, error) {
	r.db.record("player feature read", []any{int32(req.Season), req.PlayerIDs})
	return playerfeature.ReadResult{Season: req.Season, Freshness: playerfeature.FreshnessUnavailable}, nil
}

// capturingAlertReader records each usage alert read in db, as the
// store's boundary receives it, and answers that the season has no
// snapshot.
type capturingAlertReader struct {
	db *capturingDB
}

type capturingSimilarityExplorer struct{ db *capturingDB }

func (e capturingSimilarityExplorer) Explore(_ context.Context, req similarity.Request, asOf time.Time) (similarity.Result, error) {
	if e.db != nil {
		seasons := make([]int64, len(req.CandidateSeasons))
		for i, season := range req.CandidateSeasons {
			seasons[i] = int64(season)
		}
		e.db.record("similarity explore", []any{req.AnchorPlayerID, int32(req.AnchorSeason), seasons, int32(req.Limit), asOf})
	}
	return similarity.Result{AsOf: asOf}, nil
}

type capturingChemistryExplorer struct{ db *capturingDB }

type capturingXGReader struct{ db *capturingDB }

func (r capturingXGReader) ReadShots(_ context.Context, req xgpublish.ShotRequest) (xgpublish.ShotResult, error) {
	if r.db != nil {
		r.db.record("xg shots read", []any{req.Season, req.GameType, req.GameID, req.PlayerID, int32(req.Limit)})
	}
	return xgpublish.ShotResult{Metadata: xgpublish.Metadata{Season: req.Season, GameType: req.GameType}}, nil
}
func (r capturingXGReader) ReadQuality(_ context.Context, req xgpublish.QualityRequest) (xgpublish.QualityResult, error) {
	if r.db != nil {
		r.db.record("xg quality read", []any{req.Season, req.GameType, req.GameID, req.PlayerID, int32(req.Limit)})
	}
	return xgpublish.QualityResult{Metadata: xgpublish.Metadata{Season: req.Season, GameType: req.GameType}}, nil
}

func (e capturingChemistryExplorer) Explore(_ context.Context, req chemistry.Request) (chemistry.Result, error) {
	if e.db != nil {
		e.db.record("chemistry explore", []any{req.PlayerID, int32(req.Season), req.AsOf, int32(req.Limit)})
	}
	return chemistry.Result{PlayerID: req.PlayerID, Season: req.Season, AsOf: req.AsOf}, nil
}

func (r capturingAlertReader) Read(_ context.Context, req usagealert.ReadRequest) (usagealert.ReadResult, error) {
	r.db.record("usage alert read", []any{int32(req.Season), req.PlayerIDs, req.TeamID})
	return usagealert.ReadResult{Season: req.Season, Freshness: playerfeature.FreshnessUnavailable, Today: req.Today}, nil
}

// nhlTestServer registers the nhl toolset over db.
func nhlTestServer(db *capturingDB) *server.MCPServer {
	srv := server.NewMCPServer("test", serverVersion)
	registerNHLTools(srv, sqlcdb.New(db), capturingFeatureReader{db: db}, capturingAlertReader{db: db}, capturingSimilarityExplorer{db: db}, capturingChemistryExplorer{db: db}, capturingXGReader{db: db},
		&fakeCuriosityReader{db: db})
	return srv
}

// callNHLTool calls one nhl tool over a fresh capturingDB.
func callNHLTool(t *testing.T, name string, args map[string]any) (*mcp.CallToolResult, *capturingDB) {
	t.Helper()
	db := &capturingDB{}
	tool := nhlTestServer(db).GetTool(name)
	require.NotNil(t, tool, name)
	return callTool(t, tool.Handler, args), db
}

// validNHLArgs holds a valid value for every argument an nhl tool takes.
var validNHLArgs = map[string]any{
	"season":                  float64(testSeasonID),
	"game_id":                 float64(2025020001),
	"team_id":                 float64(8),
	playerIDArg:               float64(matchedPlayerID),
	yahooIDArg:                float64(matchedYahooID),
	playerNameArg:             "Suzuki",
	"limit":                   float64(5),
	"round":                   float64(1),
	"period":                  float64(2),
	"date":                    "2025-10-08",
	"start_date":              "2025-10-01",
	"end_date":                "2025-10-31",
	"abbrev":                  "MTL",
	"position":                "C",
	"birth_country":           "CAN",
	"birth_city":              "Montr%al",
	"birth_state_province":    "Quebec",
	"game_type":               "regular_season",
	seasonSortByArg:           "points",
	edgeGroupArg:              edgeGroupSkater,
	edgeMetricArg:             "top_speed",
	edgeMinGamesArg:           float64(1),
	"type_desc_keys":          []any{"goal"},
	recentFormAsOfArg:         "2025-10-31",
	recentFormDaysArg:         float64(14),
	"game_ids":                []any{float64(2025020001)},
	trophyArg:                 "Hart Memorial Trophy",
	thresholdStatArg:          "points",
	"min_value":               float64(80),
	"min_seasons":             float64(3),
	"from_season":             float64(20012002),
	"to_season":               float64(20242025),
	"player_ids":              []any{float64(matchedPlayerID)},
	playerFeaturesWindowArg:   "last5",
	usageAlertCategoryArg:     string(usagechange.CategoryUsage),
	usageAlertExpiredArg:      true,
	similaritySeasonsArg:      []any{float64(20232024)},
	comebackDeficitParam.name: float64(3),
	comebackEnteringPeriodArg: float64(3),
	curiosityOutcomeArg:       "win",
	curiosityKindArg:          "points",
	includeOpenArg:            true,
	goalsOnlyArg:              true,
	conditionsArg:             []any{"goals>=3"},
	opponentIDParam.name:      float64(10),
	decisionArg:               "W",
	beforeGameIDName:          float64(2025020002),
	milestoneValueParam.name:  float64(500),
	milestoneOrderArg:         "fastest",
	milestoneMarginParam.name: float64(10),
	curiosityOffsetParam.name: float64(0),
}

// nhlArgOverrides replace validNHLArgs values for tools that accept
// different ones.
var nhlArgOverrides = map[string]map[string]any{
	"get_goalie_season_stats": {seasonSortByArg: defaultGoalieSeasonSort, seasonPositionArg: string(sqlcdb.PlayerPositionG)},
	recentFormToolName:        {recentFormGroupArg: recentFormSkaters},
	goalieThresholdToolName:   {thresholdStatArg: goalieThresholdStats[0]},
}

// omittedNHLArgs are arguments left out of a tool's valid call: the
// player tools refuse yahoo_id together with player_id or name, and the
// game log tools filter season in Go, not in SQL, once a date range is
// given.
var omittedNHLArgs = map[string]string{
	"get_player":          yahooIDArg,
	"search_player":       yahooIDArg,
	"get_skater_game_log": "season",
	"get_goalie_game_log": "season",
	"get_awards":          trophyArg,
}

// transformedNHLArgs are (tool, number argument) pairs whose bound value is
// deliberately not the raw argument: get_awards' season converts a season
// ID to the start year player_awards.season stores (awardSeasonStartYearDivisor),
// which TestAwardsBindsSeasonOrTrophy checks directly. Exempted from the
// unchanged-value check in TestNHLToolsAcceptValidCalls below.
var transformedNHLArgs = map[string]string{
	// The curiosity tools ask the store for offset+limit results and drop
	// the first offset (TestCuriosityPagesWindowTheStoreRanking).
	comebacksToolName:          curiosityOffsetParam.name,
	teamStreaksToolName:        curiosityOffsetParam.name,
	playerStreaksToolName:      curiosityOffsetParam.name,
	teamFirstShotsToolName:     curiosityOffsetParam.name,
	playerFirstShotsToolName:   curiosityOffsetParam.name,
	statLinesToolName:          curiosityOffsetParam.name,
	milestonesToolName:         curiosityOffsetParam.name,
	upcomingMilestonesToolName: curiosityOffsetParam.name,
	"get_awards":               seasonParam.name,
}

// validNHLCall builds a valid call of tool from its schema.
func validNHLCall(t *testing.T, tool mcp.Tool) map[string]any {
	t.Helper()
	args := map[string]any{}
	for name := range tool.InputSchema.Properties {
		if omittedNHLArgs[tool.Name] == name {
			continue
		}
		value, ok := nhlArgOverrides[tool.Name][name]
		if !ok {
			value, ok = validNHLArgs[name]
		}
		require.True(t, ok, "add a valid value for %s.%s to validNHLArgs", tool.Name, name)
		args[name] = value
	}
	return args
}

// numberArgs lists the number-typed arguments of tool, including array
// items.
func numberArgs(tool mcp.Tool) []string {
	var names []string
	for name, property := range tool.InputSchema.Properties {
		schema, _ := property.(map[string]any)
		items, _ := schema["items"].(map[string]any)
		if schema["type"] == "number" || items["type"] == "number" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func withArg(args map[string]any, name string, value any) map[string]any {
	changed := maps.Clone(args)
	if _, isArray := args[name].([]any); isArray {
		value = []any{value}
	}
	changed[name] = value
	return changed
}

// malformedIntegers are values no integer argument of any tool accepts.
var malformedIntegers = map[string]any{
	"negative":       float64(-1),
	"fractional":     2025020001.5,
	"beyond float":   float64(maxExactJSONInteger + 1),
	"non-numeric":    "abc",
	"decimal string": "1.0",
}

// TestNHLToolsAcceptValidCalls checks the valid calls the malformed-value
// sweep starts from: each one reaches SQL.
func TestNHLToolsAcceptValidCalls(t *testing.T) {
	for _, tool := range nhlTestServer(&capturingDB{}).ListTools() {
		t.Run(tool.Tool.Name, func(t *testing.T) {
			args := validNHLCall(t, tool.Tool)
			result, db := callNHLTool(t, tool.Tool.Name, args)
			require.NotEmpty(t, db.calls, resultText(t, result))
			assert.NotContains(t, resultText(t, result), "invalid ")
			for _, arg := range numberArgs(tool.Tool) {
				if transformedNHLArgs[tool.Tool.Name] == arg {
					continue
				}
				want := args[arg]
				if items, isArray := want.([]any); isArray {
					want = items[0]
				}
				if want == nil {
					continue
				}
				assert.True(t, sqlArgsHoldInteger(db.args(), int64(want.(float64))),
					"%s %v did not reach SQL unchanged: %v", arg, want, db.args())
			}
		})
	}
}

// sqlArgsHoldInteger reports whether a statement received want as an
// integer parameter of any width, nullable or in an array.
func sqlArgsHoldInteger(args []any, want int64) bool {
	for _, arg := range args {
		switch v := arg.(type) {
		case int32:
			if int64(v) == want {
				return true
			}
		case int64:
			if v == want {
				return true
			}
		case pgtype.Int4:
			if v.Valid && int64(v.Int32) == want {
				return true
			}
		case pgtype.Int8:
			if v.Valid && v.Int64 == want {
				return true
			}
		case []int64:
			if slices.Contains(v, want) {
				return true
			}
		}
	}
	return false
}

// TestNHLToolsRejectMalformedIntegersBeforeSQL sweeps every number
// argument of every nhl tool: a malformed value is a tool error and no
// statement runs.
func TestNHLToolsRejectMalformedIntegersBeforeSQL(t *testing.T) {
	for _, tool := range nhlTestServer(&capturingDB{}).ListTools() {
		valid := validNHLCall(t, tool.Tool)
		for _, arg := range numberArgs(tool.Tool) {
			for kind, value := range malformedIntegers {
				t.Run(tool.Tool.Name+"/"+arg+"/"+kind, func(t *testing.T) {
					result, db := callNHLTool(t, tool.Tool.Name, withArg(valid, arg, value))
					assert.True(t, result.IsError)
					assert.Contains(t, resultText(t, result), "invalid "+arg)
					assert.Empty(t, db.calls, "a malformed %s reached SQL", arg)
				})
			}
		}
	}
}

// TestNHLToolsRequireRequiredIntegers removes each required number
// argument in turn.
func TestNHLToolsRequireRequiredIntegers(t *testing.T) {
	for _, tool := range nhlTestServer(&capturingDB{}).ListTools() {
		valid := validNHLCall(t, tool.Tool)
		for _, arg := range numberArgs(tool.Tool) {
			if !slices.Contains(tool.Tool.InputSchema.Required, arg) {
				continue
			}
			t.Run(tool.Tool.Name+"/"+arg, func(t *testing.T) {
				args := maps.Clone(valid)
				delete(args, arg)
				result, db := callNHLTool(t, tool.Tool.Name, args)
				assert.True(t, result.IsError)
				assert.Equal(t, arg+" is required", resultText(t, result))
				assert.Empty(t, db.calls)
			})
		}
	}
}

// validNewsArgs holds a valid value for every argument a news tool takes;
// the since arguments differ per tool.
var validNewsArgs = map[string]map[string]any{
	newsCoverageToolName: {seasonYearParam.name: float64(testSeasonID)},
	playerNewsToolName: {
		playerIDArg: float64(matchedPlayerID), yahooPlayerIDArg: float64(matchedYahooID),
		newsSinceArg: "2026-10-01", playerNewsLimitParam.name: float64(5), newsIncludeInactiveArg: true,
	},
	recentNewsToolName: {recentNewsSinceArg: "2026-10-16T00:00:00Z", recentNewsTypesArg: []any{}, recentNewsLimitParam.name: float64(5)},
}

// TestNewsToolsRejectMalformedIntegersBeforeSQL is the news toolset's
// TestNHLToolsRejectMalformedIntegersBeforeSQL, starting from calls that
// reach SQL.
func TestNewsToolsRejectMalformedIntegersBeforeSQL(t *testing.T) {
	db := &capturingDB{}
	srv := server.NewMCPServer("test", serverVersion)
	registerNewsTools(srv, sqlcdb.New(db), nil)
	for name, tool := range srv.ListTools() {
		valid, ok := validNewsArgs[name]
		require.True(t, ok, "add valid arguments for %s to validNewsArgs", name)
		require.ElementsMatch(t, slices.Collect(maps.Keys(tool.Tool.InputSchema.Properties)), slices.Collect(maps.Keys(valid)), name)
		db.calls = nil
		result := callTool(t, tool.Handler, valid)
		require.NotEmpty(t, db.calls, "%s: %s", name, resultText(t, result))
		for _, arg := range numberArgs(tool.Tool) {
			for kind, value := range malformedIntegers {
				t.Run(name+"/"+arg+"/"+kind, func(t *testing.T) {
					db.calls = nil
					result := callTool(t, tool.Handler, withArg(valid, arg, value))
					assert.True(t, result.IsError)
					assert.Contains(t, resultText(t, result), "invalid "+arg)
					assert.Empty(t, db.calls, "a malformed %s reached SQL", arg)
				})
			}
		}
	}
}
