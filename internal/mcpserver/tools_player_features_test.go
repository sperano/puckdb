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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	featureTestSeason = 20262027
	featureTestSkater = int64(8_000_101)
	featureTestGoalie = int64(8_100_101)
	featureTestClub   = int64(8)
	featureTestRival  = int64(10)
)

func featureDay(d int) time.Time {
	return time.Date(2026, time.October, d, 0, 0, 0, 0, time.UTC)
}

// fakeFeatureReader returns result, or err, and records the requests.
type fakeFeatureReader struct {
	requests []playerfeature.ReadRequest
	result   playerfeature.ReadResult
	err      error
}

func (f *fakeFeatureReader) Read(_ context.Context, req playerfeature.ReadRequest) (playerfeature.ReadResult, error) {
	f.requests = append(f.requests, req)
	return f.result, f.err
}

// fakePlayerNames answers ListPlayerNamesByIDs with rows, err.
type fakePlayerNames struct {
	rows []sqlcdb.ListPlayerNamesByIDsRow
	err  error
}

func (f fakePlayerNames) ListPlayerNamesByIDs(context.Context, []int64) ([]sqlcdb.ListPlayerNamesByIDsRow, error) {
	return f.rows, f.err
}

func callFeatureTool(t *testing.T, reader PlayerFeatureReader, names playerNameQueries, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	srv := server.NewMCPServer("test", serverVersion)
	registerPlayerFeatureTools(srv, reader, names)
	tool := srv.GetTool(playerFeaturesToolName)
	require.NotNil(t, tool)
	return callTool(t, tool.Handler, args)
}

func featureArgs(ids ...any) map[string]any {
	return map[string]any{"season": float64(featureTestSeason), "player_ids": ids}
}

// freshFeatureResult is a fresh read of one skater window and two goalie
// windows, every count distinct so a swapped column shows, the second
// goalie having faced no shot.
func freshFeatureResult() playerfeature.ReadResult {
	span := playerfeature.Span{Window: playerfeature.WindowLast5, TeamID: featureTestClub, GamesPlayed: 3,
		FirstGameDate: featureDay(10), LastGameDate: featureDay(14)}
	goalieSpan := playerfeature.Span{Window: playerfeature.WindowLast5, TeamID: featureTestClub, GamesPlayed: 6,
		FirstGameDate: featureDay(3), LastGameDate: featureDay(14)}
	return playerfeature.ReadResult{
		Season: featureTestSeason, Freshness: playerfeature.FreshnessFresh, CurrentRevision: 4,
		InputsChangedAt: time.Date(2026, time.October, 15, 7, 0, 0, 0, time.UTC),
		Snapshot: playerfeature.Snapshot{
			CreatedAt:  time.Date(2026, time.October, 12, 8, 0, 0, 0, time.UTC),
			LastSeenAt: time.Date(2026, time.October, 15, 8, 0, 0, 0, time.UTC),
			Features: playerfeature.Features{
				Season: featureTestSeason, Cutoff: featureDay(15), CalculationVersion: playerfeature.CalculationVersion,
				InputRevision: 4,
				Coverage:      playerfeature.Coverage{FinalGames: 40, CompleteGames: 40, LatestGameDate: featureDay(14)},
				Skaters: []playerfeature.SkaterLine{{PlayerID: featureTestSkater, Span: span, TOISeconds: 3600,
					Goals: 2, Assists: 2, Points: 4, PlusMinus: -3, ShotsOnGoal: 9, PowerPlayGoals: 1,
					PowerPlayPoints: 2, Hits: 7, BlockedShots: 6, PenaltyMinutes: 8}},
				Goalies: []playerfeature.GoalieLine{
					{PlayerID: featureTestGoalie, Span: goalieSpan, GamesStarted: 5, TOISeconds: 18000,
						ShotsAgainst: 150, Saves: 141, GoalsAgainst: 9, Wins: 3, Losses: 1, OvertimeLosses: 2, Shutouts: 1},
					{PlayerID: featureTestGoalie + 1, Span: span, TOISeconds: 600},
				},
			},
		},
		MissingPlayers: []int64{matchedPlayerID},
	}
}

func TestPlayerFeaturesToolRendersAFreshRead(t *testing.T) {
	reader := &fakeFeatureReader{result: freshFeatureResult()}
	names := fakePlayerNames{rows: []sqlcdb.ListPlayerNamesByIDsRow{
		{ID: featureTestSkater, FirstName: "Nick", LastName: "Feature"},
		{ID: featureTestGoalie, FirstName: "Sam", LastName: "Goalie"},
	}}

	args := featureArgs(float64(featureTestSkater), "8100101", float64(matchedPlayerID))
	args[playerFeaturesWindowArg] = " Last5 "
	result := callFeatureTool(t, reader, names, args)

	text := resultText(t, result)
	require.False(t, result.IsError, text)
	assert.Equal(t, []playerfeature.ReadRequest{{
		Season: featureTestSeason, PlayerIDs: []int64{featureTestSkater, featureTestGoalie, matchedPlayerID},
		Windows: []playerfeature.Window{playerfeature.WindowLast5},
	}}, reader.requests)
	assert.Equal(t, "# season=20262027 freshness=fresh inputs_changed_at=2026-10-15T07:00:00Z cutoff=2026-10-15 "+
		"latest_game=2026-10-14 built_at=2026-10-12T08:00:00Z calculation_version=player-features-v1 final_games=40 "+
		"complete_games=40 partial_games=0 missing_games=0 unfinished_games=0 players_without_games=8480018\n"+
		"# skaters\n"+
		"player_id,first_name,last_name,window,team_id,games_played,first_game_date,last_game_date,toi_seconds,goals,"+
		"assists,points,plus_minus,shots_on_goal,power_play_goals,power_play_points,hits,blocked_shots,penalty_minutes,"+
		"points_per_game,goals_per_60,points_per_60,shots_per_60,toi_seconds_per_game\n"+
		"8000101,Nick,Feature,last5,8,3,2026-10-10,2026-10-14,3600,2,2,4,-3,9,1,2,7,6,8,1.333,2,4,9,1200\n"+
		"# goalies\n"+
		"player_id,first_name,last_name,window,team_id,games_played,first_game_date,last_game_date,games_started,"+
		"toi_seconds,shots_against,saves,goals_against,wins,losses,ot_losses,shutouts,save_pct,goals_against_average\n"+
		"8100101,Sam,Goalie,last5,8,6,2026-10-03,2026-10-14,5,18000,150,141,9,3,1,2,1,0.94,1.8\n"+
		"8100102,,,last5,8,3,2026-10-10,2026-10-14,0,600,0,0,0,0,0,0,0,,0\n", text,
		"built_at is the build time, not the last reuse; no shot against: an unknown save percentage, never 0")
}

func TestPlayerFeaturesToolFlagsStaleAndIncompleteReads(t *testing.T) {
	stale := freshFeatureResult()
	stale.Freshness = playerfeature.FreshnessStale
	stale.Snapshot.Coverage = playerfeature.Coverage{FinalGames: 40, CompleteGames: 37, PartialGames: 2, MissingGames: 1}

	text := resultText(t, callFeatureTool(t, &fakeFeatureReader{result: stale}, fakePlayerNames{},
		featureArgs(float64(featureTestSkater))))

	assert.Contains(t, text, " freshness=stale ")
	assert.Contains(t, text, "\n# Stale: data was imported after this snapshot was built; values may be outdated "+
		"until the next refresh. Incomplete: 3 of 40 final games lack some box-score rows; their players' totals "+
		"leave those games out.\n# skaters\n")
}

func TestPlayerFeaturesToolReportsAnUnavailableSeason(t *testing.T) {
	reader := &fakeFeatureReader{result: playerfeature.ReadResult{
		Season: featureTestSeason, Freshness: playerfeature.FreshnessUnavailable,
	}}

	result := callFeatureTool(t, reader, fakePlayerNames{}, featureArgs(float64(featureTestSkater)))

	require.False(t, result.IsError)
	assert.Equal(t, "# season=20262027 freshness=unavailable\n"+
		"# No precomputed features for this season; use the per-player season and game log tools.\n",
		resultText(t, result))
}

func TestPlayerFeaturesToolRefusesAPlayerListOutOfBoundsBeforeReading(t *testing.T) {
	tooMany := make([]any, playerfeature.MaxReadPlayers+1)
	for i := range tooMany {
		tooMany[i] = float64(i + 1)
	}
	for name, ids := range map[string][]any{"empty": {}, "too many": tooMany} {
		t.Run(name, func(t *testing.T) {
			reader := &fakeFeatureReader{}

			result := callFeatureTool(t, reader, fakePlayerNames{}, featureArgs(ids...))

			assert.True(t, result.IsError)
			assert.Equal(t, "player_ids: "+map[string]string{"empty": "0", "too many": "51"}[name]+
				" distinct IDs, want 1 to 50", resultText(t, result))
			assert.Empty(t, reader.requests)
		})
	}
}

func TestPlayerFeaturesToolCountsARepeatedPlayerOnce(t *testing.T) {
	ids := make([]any, playerfeature.MaxReadPlayers+1)
	for i := range ids {
		ids[i] = float64(featureTestSkater + int64(i%2))
	}
	reader := &fakeFeatureReader{result: freshFeatureResult()}

	result := callFeatureTool(t, reader, fakePlayerNames{}, featureArgs(ids...))

	require.False(t, result.IsError, resultText(t, result))
	assert.Equal(t, []playerfeature.ReadRequest{{
		Season: featureTestSeason, PlayerIDs: []int64{featureTestSkater, featureTestSkater + 1},
	}}, reader.requests, "no window named: Windows nil, which the read takes as every window")
}

func TestPlayerFeaturesToolReturnsAReadFailureAsAToolError(t *testing.T) {
	result := callFeatureTool(t, &fakeFeatureReader{err: errors.New("database down")}, fakePlayerNames{},
		featureArgs(float64(featureTestSkater)))

	assert.True(t, result.IsError)
	assert.Equal(t, "database down", resultText(t, result))
}

func TestPlayerFeaturesToolReturnsANameQueryFailureAsAToolError(t *testing.T) {
	result := callFeatureTool(t, &fakeFeatureReader{result: freshFeatureResult()},
		fakePlayerNames{err: errors.New("names down")}, featureArgs(float64(featureTestSkater)))

	assert.True(t, result.IsError)
	assert.Equal(t, "player names: names down", resultText(t, result))
}

// seedFeatureGames stores two final games of featureTestSeason with
// complete box scores: featureTestSkater scores once in each, and
// featureTestGoalie plays both for featureTestClub.
func seedFeatureGames(t *testing.T, exec func(sql string, args ...any)) {
	t.Helper()
	exec(`INSERT INTO players (id, first_name, last_name) VALUES ($1, 'Nick', 'Feature'), ($2, 'Sam', 'Goalie'),
    ($3, 'Rival', 'Skater'), ($4, 'Rival', 'Goalie')`, featureTestSkater, featureTestGoalie, featureTestSkater+1, featureTestGoalie+1)
	for game := int64(1); game <= 2; game++ {
		exec(`INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
VALUES ($1, $2, 'regular_season', $3, 'OFF', $4, $5)`, game, featureTestSeason, featureDay(int(game)), featureTestClub, featureTestRival)
		exec(`INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, toi_seconds, goals, points)
VALUES ($1, $2, $3, TRUE, 14, 'C', 1200, 1, 1), ($1, $4, $5, FALSE, 15, 'C', 900, 0, 0)`,
			game, featureTestSkater, featureTestClub, featureTestSkater+1, featureTestRival)
		exec(`INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, starter, toi_seconds, shots_against, saves, goals_against)
VALUES ($1, $2, $3, TRUE, 35, TRUE, 3600, 30, 29, 1), ($1, $4, $5, FALSE, 30, TRUE, 3600, 25, 23, 2)`,
			game, featureTestGoalie, featureTestClub, featureTestGoalie+1, featureTestRival)
	}
}

func TestPlayerFeaturesToolAgainstPostgres(t *testing.T) {
	pool := pgtest.Open(t, "player_feature_snapshots", "player_feature_input_revisions", "games", "players")
	ctx := context.Background()
	seedFeatureGames(t, func(sql string, args ...any) {
		_, err := pool.Exec(ctx, sql, args...)
		require.NoError(t, err)
	})
	store := playerfeature.NewPGStore(pool)
	_, err := store.Refresh(ctx, featureTestSeason, featureDay(20))
	require.NoError(t, err)
	srv := server.NewMCPServer("test", serverVersion)
	registerPlayerFeatureTools(srv, store, sqlcdb.New(pool))
	call := func(args map[string]any) *mcp.CallToolResult {
		return callTool(t, srv.GetTool(playerFeaturesToolName).Handler, args)
	}

	all := resultText(t, call(featureArgs(float64(featureTestSkater), float64(featureTestGoalie))))
	for _, w := range playerfeature.Windows() {
		assert.Contains(t, all, "\n8000101,Nick,Feature,"+string(w)+",", "no window named: every window")
		assert.Contains(t, all, "\n8100101,Sam,Goalie,"+string(w)+",", "no window named: every window")
	}

	args := featureArgs(float64(featureTestSkater), float64(featureTestGoalie))
	args[playerFeaturesWindowArg] = "season"
	text := resultText(t, call(args))
	assert.Contains(t, text, "# season=20262027 freshness=fresh cutoff=2026-10-02 latest_game=2026-10-02 ")
	assert.Contains(t, text, "\n8000101,Nick,Feature,season,8,2,2026-10-01,2026-10-02,2400,2,0,2,0,0,0,0,0,0,0,1,3,3,0,1200\n")
	assert.Contains(t, text, "\n8100101,Sam,Goalie,season,8,2,2026-10-01,2026-10-02,2,7200,60,58,2,0,0,0,0,0.967,1\n")

	require.NoError(t, store.MarkInputsChanged(ctx, featureTestSeason))
	assert.Contains(t, resultText(t, call(args)), " freshness=stale ")

	args[playerFeaturesWindowArg] = "last3"
	unknown := call(args)
	assert.True(t, unknown.IsError)
	assert.Equal(t, `invalid player feature read: unknown window "last3"`, resultText(t, unknown))
}
