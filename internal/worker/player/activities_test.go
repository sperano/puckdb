package player

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/testsuite"
)

func newTestActivities(storage store.Storage) *Activities {
	return &Activities{
		Storage:   storage,
		NHLClient: &MockNHLClient{},
	}
}

// unwiredQueryFields names the interface fields of the struct activities
// points to that do not hold queries, skipping the non-query dependencies
// listed in others. A query field added to Activities but not to
// NewActivities shows up here.
func unwiredQueryFields(activities, queries any, others ...string) []string {
	v := reflect.ValueOf(activities).Elem()
	var unwired []string
	for i := range v.NumField() {
		field := v.Type().Field(i)
		if field.Type.Kind() != reflect.Interface || slices.Contains(others, field.Name) {
			continue
		}
		if v.Field(i).Interface() != queries {
			unwired = append(unwired, field.Name)
		}
	}
	return unwired
}

func TestNewActivitiesWiresEveryQueryField(t *testing.T) {
	queries := struct{ ActivityQueries }{}
	mem := store.NewMemStorage()
	client := &MockNHLClient{}
	manifests := NewPgProcessPlayersStore(nil)

	got := NewActivities(queries, Activities{Storage: mem, NHLClient: client, Manifests: manifests})

	assert.Empty(t, unwiredQueryFields(got, queries, "Storage", "NHLClient", "Manifests"))
	assert.Same(t, mem, got.Storage)
	assert.Same(t, client, got.NHLClient)
	assert.Same(t, manifests, got.Manifests)
}

func TestDownloadPlayerGameLogsBatch_EmptyInput(t *testing.T) {
	act := newTestActivities(store.NewMemStorage())

	input := DownloadPlayerGameLogsInput{
		PlayerIDs:   []int64{},
		StartSeason: 2024,
	}

	result, err := act.DownloadPlayerGameLogsBatch(context.Background(), input)

	assert.NoError(t, err)
	assert.Equal(t, 0, result.Downloaded)
	assert.Equal(t, 0, result.CacheHits)
	assert.Empty(t, result.Errors)
}

// PlayerGameLogTestSuite uses TestActivityEnvironment to provide a proper
// Temporal activity context, which is required by RecordHeartbeat calls.
type PlayerGameLogTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
}

func (s *PlayerGameLogTestSuite) SetupTest() {
	s.env = s.NewTestActivityEnvironment()
}

func TestPlayerGameLogTestSuite(t *testing.T) {
	suite.Run(t, new(PlayerGameLogTestSuite))
}

func (s *PlayerGameLogTestSuite) TestCacheHit() {
	mem := store.NewMemStorage()
	act := newTestActivities(mem)

	playerID := nhl.PlayerID(8478402)
	season := nhl.NewSeason(2024)
	mem.Write(context.Background(), resource.PlayerGameLog{PlayerID: playerID, Season: season, GameType: nhl.GameTypeRegularSeason}.Path(), []byte(`{"gameLog":[]}`))

	input := DownloadPlayerGameLogsInput{
		PlayerIDs:   []int64{8478402},
		StartSeason: 2024,
	}

	s.env.RegisterActivity(act.DownloadPlayerGameLogsBatch)
	future, err := s.env.ExecuteActivity(act.DownloadPlayerGameLogsBatch, input)

	require.NoError(s.T(), err)
	var result DownloadPlayerGameLogsResult
	require.NoError(s.T(), future.Get(&result))
	assert.Equal(s.T(), 0, result.Downloaded)
	assert.Equal(s.T(), 1, result.CacheHits)
	assert.Empty(s.T(), result.Errors)
}

// TestPlayoffLogOnlyForPlayoffPlayers: every player's regular-season log is
// read, the playoff log only for the players in PlayoffPlayerIDs.
func (s *PlayerGameLogTestSuite) TestPlayoffLogOnlyForPlayoffPlayers() {
	mem := store.NewMemStorage()
	client := &MockNHLClient{}
	act := &Activities{Storage: mem, NHLClient: client}

	const playoffPlayer, regularOnly = nhl.PlayerID(8478402), nhl.PlayerID(8479318)
	season := nhl.NewSeason(2024)
	for _, res := range []resource.PlayerGameLog{
		{PlayerID: playoffPlayer, Season: season, GameType: nhl.GameTypeRegularSeason},
		{PlayerID: playoffPlayer, Season: season, GameType: nhl.GameTypePlayoffs},
		{PlayerID: regularOnly, Season: season, GameType: nhl.GameTypeRegularSeason},
	} {
		require.NoError(s.T(), mem.Write(context.Background(), res.Path(), []byte(`{"gameLog":[]}`)))
	}

	input := DownloadPlayerGameLogsInput{
		PlayerIDs:        []int64{int64(playoffPlayer), int64(regularOnly)},
		PlayoffPlayerIDs: []int64{int64(playoffPlayer)},
		StartSeason:      2024,
	}

	s.env.RegisterActivity(act.DownloadPlayerGameLogsBatch)
	future, err := s.env.ExecuteActivity(act.DownloadPlayerGameLogsBatch, input)

	require.NoError(s.T(), err)
	var result DownloadPlayerGameLogsResult
	require.NoError(s.T(), future.Get(&result))
	assert.Equal(s.T(), DownloadPlayerGameLogsResult{Players: 2, CacheHits: 3}, result)
	// No playoff log of regularOnly was asked for: the mock has no expectation.
	client.AssertNotCalled(s.T(), "PlayerGameLog", mock.Anything, regularOnly, season, nhl.GameTypePlayoffs)
}

// TestPlayoffLogNotFoundIsSkipped: a playoff log the NHL API does not have
// is counted as missing, not as an error, while a regular-season log that
// is not found stays an error.
func (s *PlayerGameLogTestSuite) TestPlayoffLogNotFoundIsSkipped() {
	client := &MockNHLClient{}
	act := &Activities{Storage: store.NewMemStorage(), NHLClient: client}

	const playerID = nhl.PlayerID(8478402)
	const startYear = 2020
	season := nhl.NewSeason(startYear)
	client.On("PlayerGameLog", mock.Anything, playerID, season, nhl.GameTypeRegularSeason).Return(nil, nhl.ErrNotFound).Once()
	client.On("PlayerGameLog", mock.Anything, playerID, season, nhl.GameTypePlayoffs).Return(nil, nhl.ErrNotFound).Once()

	input := DownloadPlayerGameLogsInput{
		PlayerIDs:        []int64{int64(playerID)},
		PlayoffPlayerIDs: []int64{int64(playerID)},
		StartSeason:      startYear,
	}

	s.env.RegisterActivity(act.DownloadPlayerGameLogsBatch)
	future, err := s.env.ExecuteActivity(act.DownloadPlayerGameLogsBatch, input)

	require.NoError(s.T(), err)
	var result DownloadPlayerGameLogsResult
	require.NoError(s.T(), future.Get(&result))
	assert.Equal(s.T(), 1, result.PlayoffLogsMissing)
	assert.Equal(s.T(), 0, result.Downloaded)
	require.Len(s.T(), result.Errors, 1)
	assert.Contains(s.T(), result.Errors[0], "player 8478402 season 2020-2021 Regular Season")
	client.AssertExpectations(s.T())
}

func (s *PlayerGameLogTestSuite) TestDefaultsToRegularSeason() {
	mem := store.NewMemStorage()
	act := newTestActivities(mem)

	playerID := nhl.PlayerID(8478402)
	season := nhl.NewSeason(2024)
	mem.Write(context.Background(), resource.PlayerGameLog{PlayerID: playerID, Season: season, GameType: nhl.GameTypeRegularSeason}.Path(), []byte(`{"gameLog":[]}`))

	input := DownloadPlayerGameLogsInput{
		PlayerIDs:   []int64{8478402},
		StartSeason: 2024,
	}

	s.env.RegisterActivity(act.DownloadPlayerGameLogsBatch)
	future, err := s.env.ExecuteActivity(act.DownloadPlayerGameLogsBatch, input)

	require.NoError(s.T(), err)
	var result DownloadPlayerGameLogsResult
	require.NoError(s.T(), future.Get(&result))
	assert.Equal(s.T(), 0, result.Downloaded)
	assert.Equal(s.T(), 1, result.CacheHits)
}

func (s *PlayerGameLogTestSuite) TestContextCancellation() {
	act := newTestActivities(store.NewMemStorage())

	input := DownloadPlayerGameLogsInput{
		PlayerIDs:   []int64{8478402, 8479318},
		StartSeason: 2024,
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := act.DownloadPlayerGameLogsBatch(ctx, input)

	assert.Error(s.T(), err)
	assert.Equal(s.T(), context.Canceled, err)
	assert.NotNil(s.T(), result)
}
