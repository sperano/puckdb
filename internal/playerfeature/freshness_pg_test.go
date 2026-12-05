package playerfeature

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// refreshDay is a date in testSeason, after the fixture games.
var refreshDay = time.Date(2024, time.November, 15, 18, 30, 0, 0, time.UTC)

// otherSeason is another season the isolation tests mark.
const otherSeason = testSeason + 10001

func readSkater(t *testing.T, store *PGStore, season int) ReadResult {
	t.Helper()
	got, err := store.Read(context.Background(), ReadRequest{Season: season, PlayerIDs: []int64{testSkater}})
	require.NoError(t, err)
	return got
}

func TestReadWithoutSnapshotIsUnavailable(t *testing.T) {
	store, _ := openStore(t)
	require.NoError(t, store.MarkInputsChanged(context.Background(), testSeason))

	got := readSkater(t, store, testSeason)

	assert.Equal(t, FreshnessUnavailable, got.Freshness)
	assert.Equal(t, int64(1), got.CurrentRevision)
	assert.False(t, got.InputsChangedAt.IsZero())
	assert.Equal(t, Snapshot{}, got.Snapshot)
	assert.Nil(t, got.MissingPlayers)
}

func TestReadIsFreshAfterARefreshAndStaleAfterAnImport(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	require.NoError(t, store.MarkInputsChanged(ctx, testSeason))
	refreshed, err := store.Refresh(ctx, testSeason, refreshDay)
	require.NoError(t, err)
	require.Equal(t, RefreshBuilt, refreshed.Outcome)

	fresh := readSkater(t, store, testSeason)
	assert.Equal(t, FreshnessFresh, fresh.Freshness)
	assert.Equal(t, int64(1), fresh.Snapshot.InputRevision)
	assert.Equal(t, refreshed.Snapshot.ID, fresh.Snapshot.ID)

	require.NoError(t, store.MarkInputsChanged(ctx, testSeason))
	stale := readSkater(t, store, testSeason)
	assert.Equal(t, FreshnessStale, stale.Freshness)
	assert.Equal(t, int64(2), stale.CurrentRevision)
	assert.Equal(t, fresh.Snapshot, stale.Snapshot, "a stale read still serves the last snapshot")
}

func TestCorrectedRowReachesReadsThroughTheRefresh(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	_, err := store.Refresh(ctx, testSeason, refreshDay)
	require.NoError(t, err)

	// A re-import corrects a goal into an assist in game 6, then marks it.
	exec(t, pool, `UPDATE game_skater_stats SET goals = goals - 1, assists = assists + 1
WHERE game_id = 6 AND player_id = $1`, testSkater)
	require.NoError(t, store.MarkInputsChanged(ctx, testSeason))
	stale := readSkater(t, store, testSeason)
	assert.Equal(t, FreshnessStale, stale.Freshness)
	assert.Equal(t, 1+2+3+4+5+6, skaterLineOf(t, stale.Snapshot.Features, testSkater, WindowSeason).Goals,
		"until the refresh, the read serves the values before the correction")

	refreshed, err := store.Refresh(ctx, testSeason, refreshDay)
	require.NoError(t, err)
	assert.Equal(t, RefreshBuilt, refreshed.Outcome)
	got := readSkater(t, store, testSeason)
	assert.Equal(t, FreshnessFresh, got.Freshness)
	line := skaterLineOf(t, got.Snapshot.Features, testSkater, WindowSeason)
	assert.Equal(t, 1+2+3+4+5+6-1, line.Goals)
	assert.Equal(t, 1, line.Assists)
}

func TestRepeatedRefreshReusesTheSnapshotAndMakesItFreshAgain(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	first, err := store.Refresh(ctx, testSeason, refreshDay)
	require.NoError(t, err)

	// A retried or repeated import changes nothing but bumps the revision.
	require.NoError(t, store.MarkInputsChanged(ctx, testSeason))
	require.Equal(t, FreshnessStale, readSkater(t, store, testSeason).Freshness)
	again, err := store.Refresh(ctx, testSeason, refreshDay)
	require.NoError(t, err)
	retried, err := store.Refresh(ctx, testSeason, refreshDay)
	require.NoError(t, err)

	assert.Equal(t, RefreshReused, again.Outcome)
	assert.Equal(t, RefreshReused, retried.Outcome)
	assert.Equal(t, first.Snapshot.ID, retried.Snapshot.ID)
	assert.Equal(t, int64(1), retried.Snapshot.InputRevision)
	assert.Equal(t, 1, countRows(t, pool, "player_feature_snapshots"))
	assert.Equal(t, FreshnessFresh, readSkater(t, store, testSeason).Freshness)
}

func TestReusedSnapshotKeepsTheGreatestRevisionABuildRead(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	in, err := store.Load(ctx, testSeason, day(6))
	require.NoError(t, err)
	features, err := Compute(in)
	require.NoError(t, err)

	newer := features
	newer.InputRevision = 3
	_, err = store.Store(ctx, newer)
	require.NoError(t, err)
	// A slower build of the same rows that read an older revision stores
	// after it.
	older := features
	older.InputRevision = 2
	stored, err := store.Store(ctx, older)
	require.NoError(t, err)

	assert.False(t, stored.Inserted)
	assert.Equal(t, int64(3), stored.InputRevision)
	latest, err := store.Latest(ctx, testSeason)
	require.NoError(t, err)
	assert.Equal(t, int64(3), latest.InputRevision)
}

func TestBuildThatReadRowsBeforeTheBumpIsStale(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	// The build loads its rows and revision, then an import commits and
	// marks the season before the build stores.
	in, err := store.Load(ctx, testSeason, day(6))
	require.NoError(t, err)
	exec(t, pool, `UPDATE game_skater_stats SET goals = goals + 1 WHERE game_id = 6 AND player_id = $1`, testSkater)
	require.NoError(t, store.MarkInputsChanged(ctx, testSeason))
	features, err := Compute(in)
	require.NoError(t, err)
	_, err = store.Store(ctx, features)
	require.NoError(t, err)

	assert.Equal(t, FreshnessStale, readSkater(t, store, testSeason).Freshness)
}

func TestMarkingOneSeasonLeavesAnotherFresh(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	_, err := store.Refresh(ctx, testSeason, refreshDay)
	require.NoError(t, err)

	require.NoError(t, store.MarkInputsChanged(ctx, otherSeason))
	require.NoError(t, store.MarkInputsChanged(ctx, otherSeason))

	got := readSkater(t, store, testSeason)
	assert.Equal(t, FreshnessFresh, got.Freshness)
	assert.Equal(t, int64(0), got.CurrentRevision)
	assert.Equal(t, FreshnessUnavailable, readSkater(t, store, otherSeason).Freshness)
}

func TestReadReturnsOnlyTheRequestedPlayersAndWindows(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	_, err := store.Refresh(ctx, testSeason, refreshDay)
	require.NoError(t, err)
	const unknownPlayer = int64(8_999_999)

	got, err := store.Read(ctx, ReadRequest{
		Season:    testSeason,
		PlayerIDs: []int64{unknownPlayer, testGoalie, testSkater, testSkater},
		Windows:   []Window{WindowLast5, WindowSeason},
	})
	require.NoError(t, err)

	require.Len(t, got.Snapshot.Skaters, 2)
	assert.Equal(t, SkaterLine{PlayerID: testSkater, Span: Span{
		Window: WindowSeason, TeamID: homeClub, GamesPlayed: 6, FirstGameDate: day(1), LastGameDate: day(6),
	}, TOISeconds: 6 * 1200, Goals: 21, Points: 21, ShotsOnGoal: 18}, got.Snapshot.Skaters[0])
	assert.Equal(t, WindowLast5, got.Snapshot.Skaters[1].Window)
	assert.Equal(t, 20, got.Snapshot.Skaters[1].Goals)
	require.Len(t, got.Snapshot.Goalies, 2)
	assert.Equal(t, testGoalie, got.Snapshot.Goalies[0].PlayerID)
	assert.Equal(t, []Window{WindowSeason, WindowLast5},
		[]Window{got.Snapshot.Goalies[0].Window, got.Snapshot.Goalies[1].Window})
	assert.Equal(t, []int64{unknownPlayer}, got.MissingPlayers)
	assert.Equal(t, Coverage{FinalGames: 6, CompleteGames: 6, LatestGameDate: day(6)}, got.Snapshot.Coverage)
}

func TestRefreshSkipsAnOldSeasonWithoutSnapshot(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	twoSeasonsLater := refreshDay.AddDate(RefreshedRecentSeasons, 0, 0)

	got, err := store.Refresh(ctx, testSeason, twoSeasonsLater)
	require.NoError(t, err)

	assert.Equal(t, RefreshResult{Outcome: RefreshNotSelected}, got)
	assert.Equal(t, 0, countRows(t, pool, "player_feature_snapshots"))
}

func TestRefreshKeepsAnOldSeasonWithASnapshotFresh(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	built, err := store.Build(ctx, testSeason, day(6))
	require.NoError(t, err)
	require.NoError(t, store.MarkInputsChanged(ctx, testSeason))

	got, err := store.Refresh(ctx, testSeason, refreshDay.AddDate(RefreshedRecentSeasons, 0, 0))
	require.NoError(t, err)

	assert.Equal(t, RefreshReused, got.Outcome, "a finished season's cutoff is its last game")
	assert.Equal(t, built.ID, got.Snapshot.ID)
	assert.Equal(t, day(6), got.Snapshot.Cutoff)
	assert.Equal(t, FreshnessFresh, readSkater(t, store, testSeason).Freshness)
}

func TestRefreshCutsOffTodayDuringTheSeason(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	exec(t, pool, `INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
VALUES (7, $1, 'regular_season', $2, 'FUT', 1, 2)`, testSeason, day(9))
	today := day(8).Add(20 * time.Hour)

	got, err := store.Refresh(context.Background(), testSeason, today)
	require.NoError(t, err)

	assert.Equal(t, RefreshBuilt, got.Outcome)
	assert.Equal(t, day(8), got.Snapshot.Cutoff)
	assert.Equal(t, 0, got.Snapshot.Coverage.UnfinishedGames, "the game after today is not read")
}

func TestRefreshOfASeasonWithoutGames(t *testing.T) {
	store, pool := openStore(t)

	got, err := store.Refresh(context.Background(), testSeason, refreshDay)
	require.NoError(t, err)

	assert.Equal(t, RefreshResult{Outcome: RefreshNoGames}, got)
	assert.Equal(t, 0, countRows(t, pool, "player_feature_snapshots"))
}
