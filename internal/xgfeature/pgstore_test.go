package xgfeature

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
)

const (
	storeSeason = 20982099
	storeGame   = 4_098_020_001
	storeHome   = 101
	storeAway   = 102
)

func storeExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func TestPGStoreLoadSeasonRejectsUnsupportedGameType(t *testing.T) {
	pool := pgtest.Open(t, "games")
	_, err := NewPGStore(pool).LoadSeason(context.Background(), storeSeason, "preseason")
	assert.True(t, errors.Is(err, ErrUnsupportedGameType), "err = %v", err)
}

func seedStoreGames(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, game := range []struct {
		id, season  int64
		kind, state string
	}{
		{storeGame, storeSeason, "regular_season", "OFF"},
		{storeGame + 1, storeSeason, "regular_season", "LIVE"},
		{storeGame + 2, storeSeason, "playoffs", "FINAL"},
		{storeGame + 3, storeSeason + 1, "regular_season", "FINAL"},
	} {
		storeExec(t, pool, `
INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
VALUES ($1, $2, $3, '2098-10-01', $4, $5, $6)`,
			game.id, game.season, game.kind, game.state, storeHome, storeAway)
		storeExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period,
    time_remaining, situation_code, home_team_defending_side, type_desc_key,
    sort_order, x_coord, y_coord, event_owner_team_id, shot_type, shooting_player_id)
VALUES ($1, 1, 1, 'REG', '01:00', '19:00', 1551, 'left', 'shot-on-goal',
    1, 0, 0, $2, 'wrist', 901)`, game.id, storeHome)
	}
}

func TestPGStoreLoadSeasonSelectsFinalGamesAndReflectsCorrections(t *testing.T) {
	pool := pgtest.Open(t, "games")
	seedStoreGames(t, pool)
	store := NewPGStore(pool)

	before, err := store.LoadSeason(context.Background(), storeSeason, "regular_season")
	require.NoError(t, err)
	require.Len(t, before.Rows, 1)
	assert.Equal(t, int64(storeGame), before.Rows[0].GameID)
	assert.Equal(t, int32(0), *before.Rows[0].RawX, "a recorded zero is not NULL")
	assert.False(t, before.Rows[0].IsGoal)
	assert.Equal(t, int64(901), *before.Rows[0].ShooterID)

	storeExec(t, pool, `
UPDATE play_events
SET type_desc_key = 'goal', shooting_player_id = NULL,
    scoring_player_id = 902, shot_type = 'snap'
WHERE game_id = $1 AND event_id = 1`, storeGame)

	after, err := store.LoadSeason(context.Background(), storeSeason, "regular_season")
	require.NoError(t, err)
	require.Len(t, after.Rows, 1)
	assert.True(t, after.Rows[0].IsGoal)
	assert.Equal(t, int64(902), *after.Rows[0].ShooterID)
	assert.Equal(t, "snap", after.Rows[0].ShotType)
	assert.NotEqual(t, before.SourceHash, after.SourceHash)
}
