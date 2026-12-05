package usagealert

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagechange"
)

const (
	awayRiser     = int64(8_000_004) // awayClub's skater, TOI 13 -> 19 like riser
	absentPlayer  = int64(8_000_099) // no game
	olderSeason   = 20202021
	correctionTOI = 60 // seconds added to riser's last game
)

// alertTables are emptied before each test; the snapshots' players and
// alerts go with usage_alert_snapshots (CASCADE).
var alertTables = []string{"games", "players", "player_feature_input_revisions", "usage_alert_snapshots"}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

// seed stores testInput's games and skater rows, plus awayRiser's on
// awayClub with riser's minutes, every game with play by play-free box
// scores (so shot attempts read missing) and a game-winning goal (logs
// imported).
func seed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	in := testInput()
	for _, id := range []int64{riser, steady, newcomer, awayRiser} {
		exec(t, pool, `INSERT INTO players (id, first_name, last_name) VALUES ($1, 'Alert', 'Fixture')`, id)
	}
	for _, g := range in.Games {
		exec(t, pool, `
INSERT INTO games (id, season, game_type, game_date, game_state, period_type, home_team_id, away_team_id)
VALUES ($1, $2, 'regular_season', $3, 'OFF', 'REG', $4, $5)`, g.ID, testSeason, g.Date, homeClub, awayClub)
	}
	for _, r := range in.Skaters {
		insertSkater(t, pool, r.GameID, r.PlayerID, homeClub, r.TOISeconds, r.ShotsOnGoal, r.PlayerID == steady)
		if r.PlayerID == riser {
			insertSkater(t, pool, r.GameID, awayRiser, awayClub, r.TOISeconds, r.ShotsOnGoal, false)
		}
	}
}

func insertSkater(t *testing.T, pool *pgxpool.Pool, game, player, club int64, toi, shots int, gwg bool) {
	t.Helper()
	exec(t, pool, `
INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position,
    toi_seconds, shots_on_goal, game_winning_goals)
VALUES ($1, $2, $3, $4, 9, 'C', $5, $6, $7)`, game, player, club, club == homeClub, toi, shots, boolInt(gwg))
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func openSeeded(t *testing.T) (*pgxpool.Pool, *PGStore) {
	t.Helper()
	pool := pgtest.Open(t, alertTables...)
	seed(t, pool)
	return pool, NewPGStore(pool)
}

// refreshDay is a day after the last seeded game, in the seeded season.
var refreshDay = day(testGames + 1)

func refresh(t *testing.T, store *PGStore) RefreshResult {
	t.Helper()
	r, err := store.Refresh(context.Background(), testSeason, refreshDay)
	require.NoError(t, err)
	return r
}

func read(t *testing.T, store *PGStore, req ReadRequest) ReadResult {
	t.Helper()
	if req.Season == 0 {
		req.Season = testSeason
	}
	if req.Today.IsZero() {
		req.Today = refreshDay
	}
	r, err := store.Read(context.Background(), req)
	require.NoError(t, err)
	return r
}

func countSnapshots(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM usage_alert_snapshots`).Scan(&n))
	return n
}

func markInputsChanged(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	require.NoError(t, playerfeature.NewPGStore(pool).MarkInputsChanged(context.Background(), testSeason))
}

func TestRefresh_StoresAlertsThatReadBackUnchanged(t *testing.T) {
	_, store := openSeeded(t)

	built := refresh(t, store)
	require.Equal(t, playerfeature.RefreshBuilt, built.Outcome)
	assert.Equal(t, day(testGames), built.Snapshot.Cutoff, "cutoff = the season's last game, before today")

	got := read(t, store, ReadRequest{PlayerIDs: []int64{steady, riser, absentPlayer, riser}})
	assert.Equal(t, playerfeature.FreshnessFresh, got.Freshness)
	assert.Equal(t, built.Snapshot.ID, got.Snapshot.ID)
	assert.Equal(t, built.Snapshot.Coverage, got.Snapshot.Coverage)
	assert.Equal(t, built.Snapshot.ContentHash, got.Snapshot.ContentHash)
	var riserAlerts []Alert
	for _, a := range built.Snapshot.Alerts {
		if a.PlayerID == riser {
			riserAlerts = append(riserAlerts, a)
		}
	}
	require.Len(t, riserAlerts, 2)
	assert.Equal(t, riserAlerts, got.Snapshot.Alerts, "alerts, windows and evidence round-trip")
	require.Len(t, got.Snapshot.Players, 2)
	assert.Equal(t, usagechange.StatusStable, got.Snapshot.Players[1].Metrics[usagechange.MetricTOIPerGame])
	assert.Equal(t, usagechange.StatusMissing, got.Snapshot.Players[1].Metrics[usagechange.MetricShotAttemptsPer60],
		"no play by play was stored: missing, not stable")
	assert.Equal(t, []int64{absentPlayer}, got.MissingPlayers)
}

func TestRefresh_RepeatedRefreshReusesTheSnapshot(t *testing.T) {
	pool, store := openSeeded(t)
	first := refresh(t, store)

	again := refresh(t, store)

	assert.Equal(t, playerfeature.RefreshReused, again.Outcome)
	assert.Equal(t, first.Snapshot.ID, again.Snapshot.ID)
	assert.True(t, again.Snapshot.LastSeenAt.After(first.Snapshot.LastSeenAt), "a reuse moves last_seen_at")
	assert.Equal(t, 1, countSnapshots(t, pool))
	var alerts int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM usage_alerts`).Scan(&alerts))
	assert.Len(t, first.Snapshot.Alerts, alerts, "the reuse copied no rows")
}

func TestRefresh_ImportWithoutChangeIsStaleUntilTheReuse(t *testing.T) {
	pool, store := openSeeded(t)
	first := refresh(t, store)
	markInputsChanged(t, pool)

	assert.Equal(t, playerfeature.FreshnessStale, read(t, store, ReadRequest{TeamID: homeClub}).Freshness)

	again := refresh(t, store)
	assert.Equal(t, playerfeature.RefreshReused, again.Outcome)
	assert.Equal(t, first.Snapshot.ID, again.Snapshot.ID)
	assert.Equal(t, int64(1), again.Snapshot.InputRevision, "the reuse keeps the revision it read")
	assert.Equal(t, playerfeature.FreshnessFresh, read(t, store, ReadRequest{TeamID: homeClub}).Freshness)
}

func TestRefresh_CorrectedDataGivesANewSnapshot(t *testing.T) {
	pool, store := openSeeded(t)
	first := refresh(t, store)
	before := read(t, store, ReadRequest{PlayerIDs: []int64{riser}})

	exec(t, pool, `UPDATE game_skater_stats SET toi_seconds = toi_seconds + $1 WHERE game_id = $2 AND player_id = $3`,
		correctionTOI, testGames, riser)
	markInputsChanged(t, pool)
	stale := read(t, store, ReadRequest{PlayerIDs: []int64{riser}})
	assert.Equal(t, playerfeature.FreshnessStale, stale.Freshness)
	assert.Equal(t, first.Snapshot.ID, stale.Snapshot.ID, "the stale snapshot is served until the refresh")

	corrected := refresh(t, store)
	require.Equal(t, playerfeature.RefreshBuilt, corrected.Outcome)
	assert.NotEqual(t, first.Snapshot.ID, corrected.Snapshot.ID)
	after := read(t, store, ReadRequest{PlayerIDs: []int64{riser}})
	assert.Equal(t, playerfeature.FreshnessFresh, after.Freshness)
	assert.Equal(t, corrected.Snapshot.ID, after.Snapshot.ID)
	toiBefore, toiAfter := before.Snapshot.Alerts[0], after.Snapshot.Alerts[0]
	require.Equal(t, usagechange.MetricTOIPerGame, toiAfter.Metric)
	assert.InDelta(t, toiBefore.Recent.Numerator, toiAfter.Recent.Numerator-correctionTOI, 1e-9)
	assert.Equal(t, 2, countSnapshots(t, pool), "same cutoff, new content: both kept")
}

func TestRead_ExpiredAlertsAreCountedUnlessIncluded(t *testing.T) {
	_, store := openSeeded(t)
	refresh(t, store)
	lastActive := day(testGames).AddDate(0, 0, AlertLifetimeDays)
	afterExpiry := lastActive.AddDate(0, 0, 1)

	active := read(t, store, ReadRequest{PlayerIDs: []int64{riser}, Today: lastActive})
	assert.Len(t, active.Snapshot.Alerts, 2)
	assert.Zero(t, active.ExpiredAlerts)

	expired := read(t, store, ReadRequest{PlayerIDs: []int64{riser}, Today: afterExpiry})
	assert.Empty(t, expired.Snapshot.Alerts)
	assert.Equal(t, 2, expired.ExpiredAlerts)
	assert.Equal(t, playerfeature.FreshnessFresh, expired.Freshness, "expiry is apart from freshness")

	included := read(t, store, ReadRequest{PlayerIDs: []int64{riser}, Today: afterExpiry, IncludeExpired: true})
	require.Len(t, included.Snapshot.Alerts, 2)
	assert.True(t, included.Snapshot.Alerts[0].Expired(included.Today))
	assert.Zero(t, included.ExpiredAlerts)
}

func TestRead_ByTeamAndCategory(t *testing.T) {
	_, store := openSeeded(t)
	refresh(t, store)

	away := read(t, store, ReadRequest{TeamID: awayClub})
	require.Len(t, away.Snapshot.Players, 1)
	assert.Equal(t, awayRiser, away.Snapshot.Players[0].PlayerID)
	require.Len(t, away.Snapshot.Alerts, 2)
	for _, a := range away.Snapshot.Alerts {
		assert.Equal(t, awayRiser, a.PlayerID)
	}
	assert.Empty(t, away.MissingPlayers, "a team read names no requested players")

	home := read(t, store, ReadRequest{TeamID: homeClub, Category: usagechange.CategoryProduction})
	assert.Len(t, home.Snapshot.Players, 3)
	require.Len(t, home.Snapshot.Alerts, 1)
	assert.Equal(t, usagechange.MetricShotsPer60, home.Snapshot.Alerts[0].Metric)
	assert.Contains(t, []int{3, 4}, home.Snapshot.Alerts[0].Rank,
		"ranks are the snapshot's: both clubs' usage alerts come first")
}

func TestRead_SeasonWithoutSnapshotIsUnavailable(t *testing.T) {
	pool := pgtest.Open(t, alertTables...)
	markInputsChanged(t, pool)

	got := read(t, NewPGStore(pool), ReadRequest{PlayerIDs: []int64{riser}})

	assert.Equal(t, playerfeature.FreshnessUnavailable, got.Freshness)
	assert.Equal(t, int64(1), got.CurrentRevision)
	assert.Empty(t, got.Snapshot.ID)
	assert.Nil(t, got.MissingPlayers, "no snapshot: nothing to say about players")
}

func TestRead_RefusesAnInvalidRequest(t *testing.T) {
	pool := pgtest.Open(t, alertTables...)
	_, err := NewPGStore(pool).Read(context.Background(), ReadRequest{Season: testSeason, TeamID: homeClub})
	require.ErrorIs(t, err, ErrInvalidRead)
	require.ErrorContains(t, err, "today's date is required")
}

func TestRefresh_SkipsUnselectedAndEmptySeasons(t *testing.T) {
	pool := pgtest.Open(t, alertTables...)
	store := NewPGStore(pool)

	old, err := store.Refresh(context.Background(), olderSeason, refreshDay)
	require.NoError(t, err)
	assert.Equal(t, playerfeature.RefreshNotSelected, old.Outcome)

	empty, err := store.Refresh(context.Background(), testSeason, refreshDay)
	require.NoError(t, err)
	assert.Equal(t, playerfeature.RefreshNoGames, empty.Outcome)
	assert.Zero(t, countSnapshots(t, pool))
}

func TestRefresh_OlderSeasonWithASnapshotIsRefreshed(t *testing.T) {
	_, store := openSeeded(t)
	refresh(t, store)
	nextYears := refreshDay.AddDate(3, 0, 0)

	r, err := store.Refresh(context.Background(), testSeason, nextYears)

	require.NoError(t, err)
	assert.Equal(t, playerfeature.RefreshReused, r.Outcome, "built by hand once, kept refreshed")
}

func TestStore_KeepsTheRetainedSnapshotsPerSeason(t *testing.T) {
	pool, store := openSeeded(t)
	const builds = RetainedSnapshotsPerSeason + 2
	var last BuildResult
	for i := range builds {
		var err error
		last, err = store.Build(context.Background(), testSeason, day(testGames-builds+1+i))
		require.NoError(t, err)
		require.True(t, last.Inserted)
	}

	assert.Equal(t, RetainedSnapshotsPerSeason, countSnapshots(t, pool))
	var oldest time.Time
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT min(cutoff) FROM usage_alert_snapshots`).Scan(&oldest))
	assert.Equal(t, day(testGames-RetainedSnapshotsPerSeason+1), oldest.UTC())
	assert.Equal(t, last.ID, read(t, store, ReadRequest{TeamID: homeClub}).Snapshot.ID)
}

// storeReport stores the Set built from comparisons at cutoff day(20),
// read with inputRevision.
func storeReport(t *testing.T, store *PGStore, comparisons []usagechange.Comparison, inputRevision int64) BuildResult {
	t.Helper()
	set, err := FromReport(usagechange.Report{
		Season: testSeason, Cutoff: day(20), CalculationVersion: "f", DetectionVersion: "d", Comparisons: comparisons,
	}, nil, inputRevision)
	require.NoError(t, err)
	r, err := store.Store(context.Background(), set)
	require.NoError(t, err)
	require.True(t, r.Inserted)
	return r
}

func TestStore_RegimeBreaksReadBackUnchanged(t *testing.T) {
	pool := pgtest.Open(t, alertTables...)
	store := NewPGStore(pool)
	stored := storeReport(t, store, breakComparisons(), 0)
	require.Len(t, stored.Alerts, 2)

	got := read(t, store, ReadRequest{PlayerIDs: []int64{riser, steady}})

	require.Len(t, got.Snapshot.Alerts, 2)
	assert.Equal(t, stored.Alerts, got.Snapshot.Alerts)
	for _, a := range got.Snapshot.Alerts {
		require.NotNil(t, a.Break, "player %d", a.PlayerID)
	}
}

func TestRead_ServesTheGreatestInputRevisionOverALaterStore(t *testing.T) {
	pool := pgtest.Open(t, alertTables...)
	store := NewPGStore(pool)
	newer := storeReport(t, store, breakComparisons()[:1], 6)
	older := storeReport(t, store, breakComparisons(), 5) // a build that read older data, stored last
	require.NotEqual(t, newer.ContentHash, older.ContentHash)

	got := read(t, store, ReadRequest{TeamID: homeClub})

	assert.Equal(t, newer.ID, got.Snapshot.ID)
	assert.Equal(t, int64(6), got.Snapshot.InputRevision)
}

func TestStore_RetentionKeepsTheGreatestInputRevisionAtOneCutoff(t *testing.T) {
	pool := pgtest.Open(t, alertTables...)
	store := NewPGStore(pool)
	const newerRevision, olderRevision = 6, 5
	newer := storeReport(t, store, breakComparisons()[:1], newerRevision)
	// RetainedSnapshotsPerSeason builds of older data at the same cutoff,
	// each with its own content, all seen after newer.
	var olderIDs []string
	for i := range RetainedSnapshotsPerSeason {
		c := comparison(riser, usagechange.MetricTOIPerGame, usagechange.CategoryUsage, float64(i+2), day(20))
		olderIDs = append(olderIDs, storeReport(t, store, []usagechange.Comparison{c}, olderRevision).ID)
	}

	assert.Equal(t, RetainedSnapshotsPerSeason, countSnapshots(t, pool))
	var kept []string
	rows, err := pool.Query(context.Background(), `SELECT id::text FROM usage_alert_snapshots ORDER BY id`)
	require.NoError(t, err)
	for rows.Next() {
		var id string
		require.NoError(t, rows.Scan(&id))
		kept = append(kept, id)
	}
	require.NoError(t, rows.Err())
	assert.Contains(t, kept, newer.ID, "the greatest input revision outranks later-seen builds")
	assert.NotContains(t, kept, olderIDs[0], "the first-seen build of older data is pruned")
}
