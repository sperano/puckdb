package playerfeature

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
)

func openStore(t *testing.T) (*PGStore, *pgxpool.Pool) {
	t.Helper()
	pool := pgtest.Open(t, "player_feature_snapshots", "games", "players")
	return NewPGStore(pool), pool
}

var dbGameStates = map[GameState]string{GameFinal: "OFF", GameUnfinished: "LIVE", GameCalledOff: "PPD"}

// seedInput stores in's games, players and box-score rows.
func seedInput(t *testing.T, pool *pgxpool.Pool, in Input) {
	t.Helper()
	for _, g := range in.Games {
		exec(t, pool, `
INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
VALUES ($1, $2, 'regular_season', $3, $4, $5, $6)`,
			g.ID, in.Season, g.Date, dbGameStates[g.State], g.HomeTeamID, g.AwayTeamID)
	}
	for _, id := range []int64{testSkater, otherSkater, testGoalie, backup} {
		exec(t, pool, `INSERT INTO players (id, first_name, last_name) VALUES ($1, 'Feature', 'Fixture')
ON CONFLICT (id) DO NOTHING`, id)
	}
	for i, r := range in.Skaters {
		exec(t, pool, `
INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position,
    toi_seconds, goals, assists, points, shots_on_goal)
VALUES ($1, $2, $3, $4, $5, 'C', $6, $7, $8, $9, $10)`,
			r.GameID, r.PlayerID, r.TeamID, r.TeamID == homeClub, i%100, r.TOISeconds,
			r.Goals, r.Assists, r.Points, r.ShotsOnGoal)
	}
	for i, r := range in.Goalies {
		exec(t, pool, `
INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, starter,
    decision, toi_seconds, shots_against, saves, goals_against)
VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, '')::goalie_decision, $8, $9, $10, $11)`,
			r.GameID, r.PlayerID, r.TeamID, r.TeamID == homeClub, i%100, r.Starter,
			string(r.Decision), r.TOISeconds, r.ShotsAgainst, r.Saves, r.GoalsAgainst)
	}
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func countRows(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n))
	return n
}

func TestBuildStoresWhatComputeReturnsAndLatestReadsItBack(t *testing.T) {
	store, pool := openStore(t)
	in := seasonInput(22)
	seedInput(t, pool, in)
	want, err := Compute(in)
	require.NoError(t, err)

	built, err := store.Build(context.Background(), testSeason, day(22))
	require.NoError(t, err)
	assert.True(t, built.Inserted)
	assert.Equal(t, want, built.Features)

	latest, err := store.Latest(context.Background(), testSeason)
	require.NoError(t, err)
	assert.Equal(t, built.ID, latest.ID)
	assert.Equal(t, want, latest.Features)
	var skaters, goalies int
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT skaters, goalies FROM player_feature_snapshots WHERE id = $1`, built.ID).Scan(&skaters, &goalies))
	assert.Equal(t, 2, skaters)
	assert.Equal(t, 2, goalies)
}

func TestBuildRepeatedWithUnchangedInputsReusesTheSnapshot(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))

	first, err := store.Build(context.Background(), testSeason, day(6))
	require.NoError(t, err)
	second, err := store.Build(context.Background(), testSeason, day(6))
	require.NoError(t, err)

	assert.False(t, second.Inserted)
	assert.Equal(t, first.ID, second.ID)
	assert.Equal(t, first.CreatedAt, second.CreatedAt)
	assert.False(t, second.LastSeenAt.Before(first.LastSeenAt))
	assert.Equal(t, first.Features, second.Features)
	assert.Equal(t, 1, countRows(t, pool, "player_feature_snapshots"))
	assert.Equal(t, 2*len(Windows()), countRows(t, pool, "player_feature_skater_windows"))
}

func TestBuildAfterACorrectedRowStoresANewLatestSnapshot(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(6))
	ctx := context.Background()
	before, err := store.Build(ctx, testSeason, day(6))
	require.NoError(t, err)

	// A re-import corrects a goal into an assist in game 6.
	exec(t, pool, `UPDATE game_skater_stats SET goals = goals - 1, assists = assists + 1
WHERE game_id = 6 AND player_id = $1`, testSkater)
	corrected, err := store.Build(ctx, testSeason, day(6))
	require.NoError(t, err)

	assert.True(t, corrected.Inserted)
	assert.NotEqual(t, before.ID, corrected.ID)
	assert.NotEqual(t, before.InputHash, corrected.InputHash)
	latest, err := store.Latest(ctx, testSeason)
	require.NoError(t, err)
	assert.Equal(t, corrected.ID, latest.ID)
	last5 := skaterLineOf(t, latest.Features, testSkater, WindowLast5)
	assert.Equal(t, 2+3+4+5+6-1, last5.Goals)
	assert.Equal(t, 1, last5.Assists)

	// Reverting the correction makes the first snapshot the latest again.
	exec(t, pool, `UPDATE game_skater_stats SET goals = goals + 1, assists = assists - 1
WHERE game_id = 6 AND player_id = $1`, testSkater)
	reverted, err := store.Build(ctx, testSeason, day(6))
	require.NoError(t, err)
	assert.False(t, reverted.Inserted)
	assert.Equal(t, before.ID, reverted.ID)
	latest, err = store.Latest(ctx, testSeason)
	require.NoError(t, err)
	assert.Equal(t, before.ID, latest.ID)
}

func TestBuildRecordsAPartialImportInTheCoverage(t *testing.T) {
	store, pool := openStore(t)
	in := seasonInput(4)
	in.Skaters = dropRows(in.Skaters, func(r SkaterGame) bool { return r.GameID == 3 && r.TeamID == awayClub })
	in.Goalies = dropRows(in.Goalies, func(r GoalieGame) bool { return r.GameID == 3 && r.TeamID == awayClub })
	in.Skaters = dropRows(in.Skaters, func(r SkaterGame) bool { return r.GameID == 4 })
	in.Goalies = dropRows(in.Goalies, func(r GoalieGame) bool { return r.GameID == 4 })
	seedInput(t, pool, in)
	exec(t, pool, `INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
VALUES (5, $1, 'regular_season', $2, 'FUT', 1, 2), (6, $1, 'regular_season', $3, 'OFF', 1, 2),
       (7, $1, 'playoffs', $2, 'OFF', 1, 2), (8, $4, 'regular_season', $2, 'OFF', 1, 2)`,
		testSeason, day(4), day(5), testSeason+10001)

	built, err := store.Build(context.Background(), testSeason, day(4))
	require.NoError(t, err)

	assert.Equal(t, Coverage{
		FinalGames: 4, CompleteGames: 2, PartialGames: 1, MissingGames: 1,
		UnfinishedGames: 1, LatestGameDate: day(4),
	}, built.Coverage, "game 6 is after the cutoff; games 7 and 8 are another type and season")
	latest, err := store.Latest(context.Background(), testSeason)
	require.NoError(t, err)
	assert.Equal(t, built.Coverage, latest.Coverage)
	assert.Equal(t, 3, skaterLineOf(t, latest.Features, testSkater, WindowSeason).GamesPlayed)
	assert.Equal(t, 2, skaterLineOf(t, latest.Features, otherSkater, WindowSeason).GamesPlayed)
}

func TestBuildOfASeasonWithoutGamesStoresAnEmptySnapshot(t *testing.T) {
	store, _ := openStore(t)

	built, err := store.Build(context.Background(), testSeason, day(1))
	require.NoError(t, err)

	latest, err := store.Latest(context.Background(), testSeason)
	require.NoError(t, err)
	assert.Equal(t, built.ID, latest.ID)
	assert.Equal(t, Coverage{}, latest.Coverage)
	assert.Empty(t, latest.Skaters)
	assert.Empty(t, latest.Goalies)
}

func TestBuildKeepsTheNewestSnapshotsOfTheSeason(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(RetainedSnapshotsPerSeason+2))
	ctx := context.Background()
	var ids []string
	for d := 1; d <= RetainedSnapshotsPerSeason+2; d++ {
		built, err := store.Build(ctx, testSeason, day(d))
		require.NoError(t, err)
		ids = append(ids, built.ID)
	}
	other, err := store.Build(ctx, testSeason+10001, day(1))
	require.NoError(t, err)

	var kept []string
	rows, err := pool.Query(ctx, `SELECT id::text FROM player_feature_snapshots WHERE season = $1 ORDER BY cutoff`, testSeason)
	require.NoError(t, err)
	for rows.Next() {
		var id string
		require.NoError(t, rows.Scan(&id))
		kept = append(kept, id)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, ids[2:], kept)
	assert.Equal(t, RetainedSnapshotsPerSeason*2*len(Windows()), countRows(t, pool, "player_feature_skater_windows"),
		"the pruned snapshots' rows went with them")
	_, err = store.Latest(ctx, testSeason+10001)
	require.NoError(t, err, "another season's snapshot %s is not pruned", other.ID)
}

func TestLatestWithoutSnapshot(t *testing.T) {
	store, _ := openStore(t)
	_, err := store.Latest(context.Background(), testSeason)
	require.ErrorIs(t, err, ErrNoSnapshot)
	assert.EqualError(t, err, "season 20242025: no player feature snapshot")
}

func TestBuildRequiresASeasonAndACutoff(t *testing.T) {
	store := NewPGStore(nil) // never reaches the database
	_, err := store.Build(context.Background(), 0, day(1))
	assert.EqualError(t, err, "build player features: season 0 and a cutoff are required")
	_, err = store.Build(context.Background(), testSeason, time.Time{})
	assert.EqualError(t, err, "build player features: season 20242025 and a cutoff are required")
}

func TestLatestPrefersTheLatestCutoffOverTheLastBuilt(t *testing.T) {
	store, pool := openStore(t)
	seedInput(t, pool, seasonInput(3))
	ctx := context.Background()
	current, err := store.Build(ctx, testSeason, day(3))
	require.NoError(t, err)
	_, err = store.Build(ctx, testSeason, day(2)) // a backdated build, later
	require.NoError(t, err)

	latest, err := store.Latest(ctx, testSeason)
	require.NoError(t, err)
	assert.Equal(t, current.ID, latest.ID)
	assert.Equal(t, day(3), latest.Cutoff)
}
