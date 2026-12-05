package nhl

import (
	"context"
	"encoding/json"
	"testing"

	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
)

// TestImportPlayerGameLogsBatchCountsPlayersWithoutLog checks that a batch
// accounts for every player: imported, without a cached log, or unreadable.
func TestImportPlayerGameLogsBatchCountsPlayersWithoutLog(t *testing.T) {
	mem := store.NewMemStorage()
	season := nhlapi.NewSeason(2023)
	const imported, withoutLog, unreadable = int64(1), int64(2), int64(3)
	logRes := func(id int64) resource.PlayerGameLog {
		return resource.PlayerGameLog{PlayerID: nhlapi.NewPlayerID(id), Season: season, GameType: nhlapi.GameTypeRegularSeason}
	}
	data, err := json.Marshal(&nhlapi.PlayerGameLog{Season: season, GameType: nhlapi.GameTypeRegularSeason})
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), logRes(imported).Path(), data))
	require.NoError(t, mem.Write(context.Background(), logRes(unreadable).Path(), []byte("{not json")))

	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestActivityEnvironment()
	act := &ImportActivities{Storage: mem, GobCache: cache.NewGobCache(nil), Queries: &MockQueries{}}
	env.RegisterActivity(act.ImportPlayerGameLogsBatch)
	future, err := env.ExecuteActivity(act.ImportPlayerGameLogsBatch, ImportPlayerGameLogsBatchInput{
		Season: season, PlayerIDs: []int64{imported, withoutLog, unreadable},
	})
	require.NoError(t, err)

	var result ImportPlayerGameLogsBatchResult
	require.NoError(t, future.Get(&result))
	assert.Equal(t, 1, result.PlayersProcessed)
	assert.Equal(t, 1, result.PlayersWithoutLog)
	assert.Equal(t, 1, result.PlayersUnreadable)
}

// TestImportPlayerGameLogsBatchImportsPlayoffLogs: a playoff batch reads
// the players' playoff logs, never their regular-season ones, and imports
// their PPP, GWG and OT goals; a player without a cached playoff log is
// counted, not an error.
func TestImportPlayerGameLogsBatchImportsPlayoffLogs(t *testing.T) {
	mem := store.NewMemStorage()
	season := nhlapi.NewSeason(2023)
	const playoffPlayer, regularOnly = int64(1), int64(2)
	const playoffGame, regularGame = nhlapi.GameID(2023030111), nhlapi.GameID(2023020001)
	const ppp, gwg, otg = 2, 1, 1
	writeLog := func(id int64, gameType nhlapi.GameType, game nhlapi.GameID) {
		gwgV, otgV := gwg, otg
		data, err := json.Marshal(&nhlapi.PlayerGameLog{Season: season, GameType: gameType, GameLog: []nhlapi.GameLog{
			{GameID: game, HomeRoadFlag: nhlapi.HomeRoadHome, PowerPlayPoints: ppp, GameWinningGoals: &gwgV, OTGoals: &otgV},
		}})
		require.NoError(t, err)
		res := resource.PlayerGameLog{PlayerID: nhlapi.NewPlayerID(id), Season: season, GameType: gameType}
		require.NoError(t, mem.Write(context.Background(), res.Path(), data))
	}
	writeLog(playoffPlayer, nhlapi.GameTypePlayoffs, playoffGame)
	writeLog(playoffPlayer, nhlapi.GameTypeRegularSeason, regularGame)
	writeLog(regularOnly, nhlapi.GameTypeRegularSeason, regularGame)

	queries := &MockQueries{}
	queries.On("UpdateSkaterGameLogStats", mock.Anything, sqlcdb.UpdateSkaterGameLogStatsParams{
		GameID: int64(playoffGame), PlayerID: playoffPlayer, PowerPlayPoints: ppp, GameWinningGoals: gwg, OtGoals: otg,
	}).Return(nil).Once()

	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestActivityEnvironment()
	act := &ImportActivities{Storage: mem, GobCache: cache.NewGobCache(nil), Queries: queries}
	env.RegisterActivity(act.ImportPlayerGameLogsBatch)
	future, err := env.ExecuteActivity(act.ImportPlayerGameLogsBatch, ImportPlayerGameLogsBatchInput{
		Season: season, PlayerIDs: []int64{playoffPlayer, regularOnly}, Playoffs: true,
	})
	require.NoError(t, err)

	var result ImportPlayerGameLogsBatchResult
	require.NoError(t, future.Get(&result))
	assert.Equal(t, 1, result.PlayersProcessed)
	assert.Equal(t, 1, result.PlayersWithoutLog)
	assert.Equal(t, 0, result.PlayersUnreadable)
	assert.Equal(t, 1, result.GamesUpdated)
	queries.AssertExpectations(t)
}

// TestImportPlayerGameLogsBatchMarksSeasonWhenCancelledAfterWrites: a
// regular-season batch cancelled after it updated a game row still marks
// the season's feature inputs changed, or its snapshot would stay fresh
// over the changed row.
func TestImportPlayerGameLogsBatchMarksSeasonWhenCancelledAfterWrites(t *testing.T) {
	mem := store.NewMemStorage()
	season := nhlapi.NewSeason(2023)
	const playerID = int64(1)
	data, err := json.Marshal(&nhlapi.PlayerGameLog{Season: season, GameType: nhlapi.GameTypeRegularSeason,
		GameLog: []nhlapi.GameLog{{GameID: nhlapi.GameID(2023020001), HomeRoadFlag: nhlapi.HomeRoadHome, PowerPlayPoints: 1}}})
	require.NoError(t, err)
	res := resource.PlayerGameLog{PlayerID: nhlapi.NewPlayerID(playerID), Season: season, GameType: nhlapi.GameTypeRegularSeason}
	require.NoError(t, mem.Write(context.Background(), res.Path(), data))

	activityCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queries := &MockQueries{}
	queries.On("UpdateSkaterGameLogStats", mock.Anything, mock.AnythingOfType("sqlcdb.UpdateSkaterGameLogStatsParams")).
		Run(func(mock.Arguments) { cancel() }).Return(nil).Once()
	marks := &fakeFeatureInputs{}

	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestActivityEnvironment()
	env.SetWorkerOptions(worker.Options{BackgroundActivityContext: activityCtx})
	act := &ImportActivities{Storage: mem, GobCache: cache.NewGobCache(nil), Queries: queries, FeatureInputs: marks}
	env.RegisterActivity(act.ImportPlayerGameLogsBatch)
	future, err := env.ExecuteActivity(act.ImportPlayerGameLogsBatch, ImportPlayerGameLogsBatchInput{
		Season: season, PlayerIDs: []int64{playerID},
	})
	require.NoError(t, err)

	var result ImportPlayerGameLogsBatchResult
	require.NoError(t, future.Get(&result))
	require.Error(t, activityCtx.Err(), "the activity's context must be cancelled before the mark")
	assert.Equal(t, 1, result.GamesUpdated)
	assert.Equal(t, []int32{int32(season.ID())}, marks.seasons)
	queries.AssertExpectations(t)
}
