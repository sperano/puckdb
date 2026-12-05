package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagealert"
	"github.com/sperano/puckdb/internal/usagechange"
	"github.com/sperano/puckdb/internal/usagefeature"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// alertTestNow is the tools' clock: 2026-10-31 in UTC.
var alertTestNow = time.Date(2026, time.October, 30, 22, 0, 0, 0, time.FixedZone("EDT", -4*60*60))

// fakeAlertReader returns result, or err, and records the requests.
type fakeAlertReader struct {
	requests []usagealert.ReadRequest
	result   usagealert.ReadResult
	err      error
}

func (f *fakeAlertReader) Read(_ context.Context, req usagealert.ReadRequest) (usagealert.ReadResult, error) {
	f.requests = append(f.requests, req)
	return f.result, f.err
}

func callAlertTool(t *testing.T, name string, reader UsageAlertReader, names playerNameQueries, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	srv := server.NewMCPServer("test", serverVersion)
	registerUsageAlertTools(srv, reader, names, func() time.Time { return alertTestNow })
	tool := srv.GetTool(name)
	require.NotNil(t, tool)
	return callTool(t, tool.Handler, args)
}

// testAlert is featureTestSkater's power-play share rise after a 4-game
// absence, with two evidence games.
func testAlert() usagealert.Alert {
	return usagealert.Alert{Rank: 1, ExpiresOn: featureDay(28), Comparison: usagechange.Comparison{
		PlayerID: featureTestSkater, Role: usagechange.RoleSkater, TeamID: featureTestClub,
		Metric: usagechange.MetricPowerPlayShare, Category: usagechange.CategoryUsage, Status: usagechange.StatusChange,
		Direction: usagechange.DirectionUp,
		Baseline:  usagechange.Window{Games: 12, CoveredGames: 12, FirstGameDate: featureDay(1), LastGameDate: featureDay(10), Value: 0.25},
		Recent:    usagechange.Window{Games: 6, CoveredGames: 6, FirstGameDate: featureDay(16), LastGameDate: featureDay(18), Value: 0.6},
		Delta:     0.35, StdErr: 0.05, Z: 7, CILow: 0.252, CIHigh: 0.448, SupportingGames: 2, GamesWithValue: 2,
		Break: &usagechange.Break{Kind: usagechange.BreakAbsence, FirstGameDate: featureDay(16), MissedGames: 4,
			FromTeamID: featureTestClub, ToTeamID: featureTestClub},
		Evidence: []usagechange.EvidenceGame{
			{GameID: 2026020101, Date: featureDay(16), TeamID: featureTestClub, Numerator: 180, Denominator: 300, Value: 0.6, Supports: true},
			{GameID: 2026020110, Date: featureDay(18), TeamID: featureTestClub, Numerator: 0, Denominator: 0, Value: 0, Supports: false},
		},
	}}
}

func freshAlertResult() usagealert.ReadResult {
	return usagealert.ReadResult{
		Season: featureTestSeason, Freshness: playerfeature.FreshnessFresh, CurrentRevision: 3,
		Today: featureDay(31),
		Snapshot: usagealert.Snapshot{
			CreatedAt: time.Date(2026, time.October, 20, 9, 0, 0, 0, time.UTC),
			Set: usagealert.Set{
				Season: featureTestSeason, Cutoff: featureDay(19), CalculationVersion: usagealert.CalculationVersion,
				FeatureVersion: usagefeature.CalculationVersion, DetectionVersion: usagechange.DetectionVersion,
				Coverage: usagealert.Coverage{FinalGames: 40, ShiftChartGames: 40, PlayByPlayGames: 40,
					LogsImportedGames: 38, LogsUnverifiableGames: 2, LatestGameDate: featureDay(19)},
				Players: []usagealert.PlayerStatus{{PlayerID: featureTestSkater, Role: usagechange.RoleSkater, TeamID: featureTestClub,
					Metrics: map[usagechange.MetricName]usagechange.Status{
						usagechange.MetricPowerPlayShare: usagechange.StatusChange, usagechange.MetricTOIPerGame: usagechange.StatusStable,
						usagechange.MetricEvenTOIPerGame: usagechange.StatusStable, usagechange.MetricPowerPlayPointsPerGame: usagechange.StatusMissing,
					}}},
				Alerts: []usagealert.Alert{testAlert()},
			},
		},
		MissingPlayers: []int64{matchedPlayerID},
	}
}

var alertNames = fakePlayerNames{rows: []sqlcdb.ListPlayerNamesByIDsRow{{ID: featureTestSkater, FirstName: "Nick", LastName: "Feature"}}}

func TestPlayerUsageAlertsToolRendersAFreshRead(t *testing.T) {
	reader := &fakeAlertReader{result: freshAlertResult()}

	result := callAlertTool(t, playerUsageAlertsToolName, reader, alertNames, map[string]any{
		"season": float64(featureTestSeason), "player_ids": []any{float64(matchedPlayerID), float64(featureTestSkater), float64(featureTestSkater)},
		usageAlertCategoryArg: " Usage ",
	})

	text := resultText(t, result)
	require.False(t, result.IsError, text)
	assert.Equal(t, []usagealert.ReadRequest{{
		Season: featureTestSeason, PlayerIDs: []int64{featureTestSkater, matchedPlayerID},
		Category: usagechange.CategoryUsage, Today: alertTestNow.UTC(),
	}}, reader.requests)
	assert.Equal(t, "# season=20262027 freshness=fresh today=2026-10-31 cutoff=2026-10-19 latest_game=2026-10-19 "+
		"built_at=2026-10-20T09:00:00Z calculation_version=usage-alerts-v1 feature_version=usage-features-v2 "+
		"detection_version=usage-change-v1 final_games=40 shift_chart_games=40 play_by_play_games=40 game_log_games=38 "+
		"game_log_missing_games=0 game_log_unverifiable_games=2 alerts=1 expired_alerts=0 players_without_games=8480018\n"+
		"# alerts\n"+
		"rank,player_id,first_name,last_name,role,team_id,metric,category,direction,baseline,recent,delta,ci95_low,ci95_high,z,"+
		"supporting_games,games_with_value,recent_games,baseline_games,recent_from,recent_to,break,expires_on,expired,reason\n"+
		"1,8000101,Nick,Feature,skater,8,power_play_share,usage,up,0.25,0.6,0.35,0.252,0.448,7,2,2,6,12,2026-10-16,2026-10-18,"+
		"absence,2026-10-28,true,\"share of the club's power-play time up from 0.25 to 0.60 (+0.35, 95% CI +0.25 to +0.45, z 7.0); "+
		"2 of 2 recent games above the baseline; recent 6 games 2026-10-16 to 2026-10-18 vs baseline 12 games 2026-10-01 to 2026-10-10; "+
		"recent window starts on 2026-10-16 after 4 missed club games\"\n"+
		"# players\n"+
		"player_id,first_name,last_name,role,team_id,change,stable,insufficient_sample,missing,not_applicable\n"+
		"8000101,Nick,Feature,skater,8,power_play_share,even_toi_per_game;toi_per_game,,power_play_points_per_game,\n"+
		"# evidence\n"+
		"rank,player_id,metric,game_id,date,team_id,value,supports\n"+
		"1,8000101,power_play_share,2026020101,2026-10-16,8,0.6,true\n"+
		"1,8000101,power_play_share,2026020110,2026-10-18,8,,false\n", text,
		"expired is against today; a game without club power-play time has no value, never 0")
}

func TestTeamUsageAlertsToolOmitsEvidence(t *testing.T) {
	reader := &fakeAlertReader{result: freshAlertResult()}

	result := callAlertTool(t, teamUsageAlertsToolName, reader, alertNames, map[string]any{
		"season": float64(featureTestSeason), "team_id": float64(featureTestClub), usageAlertExpiredArg: true,
	})

	text := resultText(t, result)
	require.False(t, result.IsError, text)
	assert.Equal(t, []usagealert.ReadRequest{{
		Season: featureTestSeason, TeamID: featureTestClub, IncludeExpired: true, Today: alertTestNow.UTC(),
	}}, reader.requests)
	assert.Contains(t, text, "# alerts\n")
	assert.Contains(t, text, "# players\n")
	assert.NotContains(t, text, "# evidence")
}

func TestUsageAlertsToolsFlagStaleMissingInputsAndLeftOutAlerts(t *testing.T) {
	r := freshAlertResult()
	r.Freshness = playerfeature.FreshnessStale
	r.Snapshot.Coverage = usagealert.Coverage{FinalGames: 40, ShiftChartGames: 30, PlayByPlayGames: 39, LogsImportedGames: 20, LogsMissingGames: 20}
	r.ExpiredAlerts, r.TruncatedAlerts = 3, 2

	text := resultText(t, callAlertTool(t, teamUsageAlertsToolName, &fakeAlertReader{result: r}, alertNames,
		map[string]any{"season": float64(featureTestSeason), "team_id": float64(featureTestClub)}))

	assert.Contains(t, text, " freshness=stale ")
	assert.Contains(t, text, " expired_alerts=3 truncated_alerts=2 ")
	assert.Contains(t, text, "\n# Stale: data was imported after these alerts were computed; they may be outdated until the next refresh. "+
		"10 of 40 final games lack a shift chart: even-strength, power-play and short-handed metrics may read missing. "+
		"1 of 40 final games lack play by play: shot attempts may read missing. "+
		"20 of 40 final games lack player game logs: power-play points may read missing. "+
		"3 expired alerts left out (include_expired lists them). "+
		"Only the first 100 alerts by rank are listed; 2 more left out.\n")
}

func TestUsageAlertsToolsSayWhenNoSnapshotExists(t *testing.T) {
	r := usagealert.ReadResult{Season: featureTestSeason, Freshness: playerfeature.FreshnessUnavailable, Today: featureDay(31)}

	result := callAlertTool(t, playerUsageAlertsToolName, &fakeAlertReader{result: r}, fakePlayerNames{err: errors.New("not called")},
		map[string]any{"season": float64(featureTestSeason), "player_ids": []any{float64(featureTestSkater)}})

	text := resultText(t, result)
	require.False(t, result.IsError, text)
	assert.Equal(t, "# season=20262027 freshness=unavailable today=2026-10-31\n"+
		"# No precomputed usage alerts for this season; compare windows with get_recent_form or the game logs instead.\n", text)
}

func TestUsageAlertsToolsRefuseBadArgumentsBeforeTheRead(t *testing.T) {
	tooMany := make([]any, usagealert.MaxReadPlayers+1)
	for i := range tooMany {
		tooMany[i] = float64(i + 1)
	}
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		want string
	}{
		"too many players": {playerUsageAlertsToolName, map[string]any{"season": float64(featureTestSeason), "player_ids": tooMany},
			"player_ids: 51 distinct IDs, want 1 to 50"},
		"unknown category": {teamUsageAlertsToolName, map[string]any{"season": float64(featureTestSeason), "team_id": float64(8),
			usageAlertCategoryArg: "luck"}, `category: "luck", want usage or production`},
		"bad include_expired": {teamUsageAlertsToolName, map[string]any{"season": float64(featureTestSeason), "team_id": float64(8),
			usageAlertExpiredArg: "yes"}, "include_expired"},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &fakeAlertReader{}
			result := callAlertTool(t, tc.tool, reader, alertNames, tc.args)
			assert.True(t, result.IsError)
			assert.Contains(t, resultText(t, result), tc.want)
			assert.Empty(t, reader.requests)
		})
	}
}

func TestUsageAlertsToolsReportReadAndNameErrors(t *testing.T) {
	args := map[string]any{"season": float64(featureTestSeason), "team_id": float64(featureTestClub)}

	failed := callAlertTool(t, teamUsageAlertsToolName, &fakeAlertReader{err: errors.New("database down")}, alertNames, args)
	assert.True(t, failed.IsError)
	assert.Equal(t, "database down", resultText(t, failed))

	noNames := callAlertTool(t, teamUsageAlertsToolName, &fakeAlertReader{result: freshAlertResult()},
		fakePlayerNames{err: errors.New("names down")}, args)
	assert.True(t, noNames.IsError)
	assert.Equal(t, "player names: names down", resultText(t, noNames))
}

// TestUsageAlertsToolsReadTheStore stores an alert set and reads it back
// through the real store and player names.
func TestUsageAlertsToolsReadTheStore(t *testing.T) {
	pool := pgtest.Open(t, "players", "usage_alert_snapshots", "player_feature_input_revisions")
	_, err := pool.Exec(context.Background(), `INSERT INTO players (id, first_name, last_name) VALUES ($1, 'Nick', 'Feature')`, featureTestSkater)
	require.NoError(t, err)
	set, err := usagealert.FromReport(usagechange.Report{
		Season: featureTestSeason, Cutoff: featureDay(19), CalculationVersion: usagefeature.CalculationVersion,
		DetectionVersion: usagechange.DetectionVersion, Comparisons: []usagechange.Comparison{testAlert().Comparison},
	}, nil, 0)
	require.NoError(t, err)
	store := usagealert.NewPGStore(pool)
	_, err = store.Store(context.Background(), set)
	require.NoError(t, err)

	text := resultText(t, callAlertTool(t, teamUsageAlertsToolName, store, sqlcdb.New(pool),
		map[string]any{"season": float64(featureTestSeason), "team_id": float64(featureTestClub)}))

	assert.Contains(t, text, " freshness=fresh ")
	assert.Contains(t, text, " alerts=1 expired_alerts=0\n")
	assert.Contains(t, text, "\n1,8000101,Nick,Feature,skater,8,power_play_share,usage,up,0.25,0.6,0.35,0.252,0.448,7,2,2,6,12,"+
		"2026-10-16,2026-10-18,absence,2026-11-01,false,",
		"active through the alert's last recent game plus the lifetime")
	assert.Contains(t, text, "8000101,Nick,Feature,skater,8,power_play_share,,,,\n")
}
