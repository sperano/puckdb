package nhl

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

const (
	clubStatsTestSkaterID = 8484880
	clubStatsTestGoalieID = 8480045
	clubStatsTestStartYr  = 2026
)

// writeClubStats caches stats as the club's regular-season club stats.
func writeClubStats(t *testing.T, mem *store.MemStorage, startYear int, abbrev string, stats *nhlapi.ClubStats) {
	t.Helper()
	stats.Season = nhlapi.NewSeason(startYear)
	stats.GameType = nhlapi.GameTypeRegularSeason
	res := resource.ClubStatsResource{Season: nhlapi.NewSeason(startYear), TeamAbbrev: abbrev, GameType: nhlapi.GameTypeRegularSeason}
	data, err := json.Marshal(stats)
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), res.Path(), data))
}

func TestEnsureClubStatsPlayersExist_StubsSkatersAndGoalies(t *testing.T) {
	q := &MockClubStatsUpserter{}
	stats := &nhlapi.ClubStats{
		Skaters: []nhlapi.ClubSkaterStats{
			{PlayerID: clubStatsTestSkaterID, FirstName: nhlapi.LocalizedString{Default: " Élias "},
				LastName: nhlapi.LocalizedString{Default: "Lindström"}, Position: nhlapi.PositionDefense,
				Headshot: " https://assets.nhle.com/a.png "},
			{PlayerID: 8470001, FirstName: nhlapi.LocalizedString{Default: "No"},
				LastName: nhlapi.LocalizedString{Default: "Position"}},
		},
		Goalies: []nhlapi.ClubGoalieStats{
			{PlayerID: clubStatsTestGoalieID, FirstName: nhlapi.LocalizedString{Default: "Karel"},
				LastName: nhlapi.LocalizedString{Default: "Vejmelka"},
				Headshot: " https://assets.nhle.com/g.png "},
		},
	}

	require.NoError(t, ensureClubStatsPlayersExist(context.Background(), q, stats, "UTA"))

	require.Equal(t, [][]sqlcdb.EnsurePlayerExistsBatchParams{{
		{
			ID: clubStatsTestSkaterID, FirstName: "Élias", LastName: "Lindström",
			FirstNameNormalized: "elias", LastNameNormalized: "lindstrom",
			Position:    sqlcdb.NullPlayerPosition{PlayerPosition: sqlcdb.PlayerPositionD, Valid: true},
			HeadshotURL: "https://assets.nhle.com/a.png",
		},
		{
			ID: 8470001, FirstName: "No", LastName: "Position",
			FirstNameNormalized: "no", LastNameNormalized: "position",
		},
		{
			ID: clubStatsTestGoalieID, FirstName: "Karel", LastName: "Vejmelka",
			FirstNameNormalized: "karel", LastNameNormalized: "vejmelka",
			Position:    sqlcdb.NullPlayerPosition{PlayerPosition: sqlcdb.PlayerPositionG, Valid: true},
			HeadshotURL: "https://assets.nhle.com/g.png",
		},
	}}, q.ensured)
}

func TestEnsureClubStatsPlayersExist_NoPlayersRunsNoQuery(t *testing.T) {
	// nilClubStatsUpserter panics on any batch call.
	err := ensureClubStatsPlayersExist(context.Background(), nilClubStatsUpserter{}, &nhlapi.ClubStats{}, "UTA")
	require.NoError(t, err)
}

func TestImportClubStats_StubsPlayersBeforeStats(t *testing.T) {
	mem := store.NewMemStorage()
	writeClubStats(t, mem, clubStatsTestStartYr, "UTA", &nhlapi.ClubStats{
		Skaters: []nhlapi.ClubSkaterStats{{PlayerID: clubStatsTestSkaterID, GamesPlayed: 3}},
		Goalies: []nhlapi.ClubGoalieStats{{PlayerID: clubStatsTestGoalieID, GamesPlayed: 2}},
	})
	q := &MockClubStatsUpserter{}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, int32(20262027)).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 68, Abbrev: "UTA"}}, nil)
	q.On("UpsertClubSkaterStatsBatch", mock.Anything, mock.Anything).Return(nil).Once()
	q.On("UpsertClubGoalieStatsBatch", mock.Anything, mock.Anything).Return(nil).Once()

	err := (&SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache()}).
		importClubStatsInActivity(t, q)

	require.NoError(t, err)
	require.Len(t, q.ensured, 1)
	ids := []int64{q.ensured[0][0].ID, q.ensured[0][1].ID}
	require.Equal(t, []int64{clubStatsTestSkaterID, clubStatsTestGoalieID}, ids)
	q.AssertExpectations(t)
}

func TestImportClubStats_EnsureFailureStopsBeforeStats(t *testing.T) {
	mem := store.NewMemStorage()
	writeClubStats(t, mem, clubStatsTestStartYr, "UTA", &nhlapi.ClubStats{
		Skaters: []nhlapi.ClubSkaterStats{{PlayerID: clubStatsTestSkaterID}},
	})
	errEnsure := errors.New("connection reset")
	q := &MockClubStatsUpserter{ensureErr: errEnsure}
	q.On("GetSeasonTeamAbbrevs", mock.Anything, int32(20262027)).
		Return([]sqlcdb.GetSeasonTeamAbbrevsRow{{TeamID: 68, Abbrev: "UTA"}}, nil)

	err := (&SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache()}).
		importClubStatsInActivity(t, q)

	require.ErrorContains(t, err,
		"ensure players for UTA game type 2: ensure player 8484880 (UTA): connection reset")
	q.AssertNotCalled(t, "UpsertClubSkaterStatsBatch", mock.Anything, mock.Anything)
	q.AssertNotCalled(t, "UpsertClubGoalieStatsBatch", mock.Anything, mock.Anything)
}

// importClubStatsInActivity runs the import of clubStatsTestStartYr with q.
func (a *SeasonsActivities) importClubStatsInActivity(t *testing.T, q ClubStatsUpserter) error {
	t.Helper()
	return a.importClubStatsAt(t, q, clubStatsTestStartYr)
}

// importClubStatsAt runs the import of the season starting in startYear with q
// in a test activity environment (the import logs through activity.GetLogger).
func (a *SeasonsActivities) importClubStatsAt(t *testing.T, q ClubStatsUpserter, startYear int) error {
	t.Helper()
	a.ClubStatsQueries = q
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	env.RegisterActivity(a.ImportClubStats)
	_, err := env.ExecuteActivity(a.ImportClubStats, FetchClubStatsInput{Season: startYear})
	return err
}
