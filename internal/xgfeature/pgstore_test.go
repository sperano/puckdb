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
		id, season        int64
		kind, state, date string
		event             bool
	}{
		{storeGame, storeSeason, "regular_season", "OFF", "2098-10-01", true},
		{storeGame + 1, storeSeason, "regular_season", "LIVE", "2098-10-01", true},
		{storeGame + 2, storeSeason, "playoffs", "FINAL", "2098-10-01", true},
		{storeGame + 3, storeSeason + 1, "regular_season", "FINAL", "2098-10-01", true},
		{storeGame + 4, storeSeason, "regular_season", "FINAL", "2098-10-02", true},
		{storeGame + 5, storeSeason, "regular_season", "FINAL", "2098-10-03", false},
	} {
		storeExec(t, pool, `
INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			game.id, game.season, game.kind, game.date, game.state, storeHome, storeAway)
		if !game.event {
			continue
		}
		x, y := any(0), any(0)
		if game.id == storeGame+4 {
			x, y = nil, nil
		}
		storeExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period,
    time_remaining, situation_code, home_team_defending_side, type_desc_key,
    sort_order, x_coord, y_coord, event_owner_team_id, shot_type, shooting_player_id)
VALUES ($1, 1, 1, 'REG', '01:00', '19:00', 1551, 'left', 'shot-on-goal',
	    1, $2, $3, $4, 'wrist', 901)`, game.id, x, y, storeHome)
	}
}

func TestPGStoreLoadSeasonSelectsFinalGamesAndReflectsCorrections(t *testing.T) {
	pool := pgtest.Open(t, "games")
	seedStoreGames(t, pool)
	store := NewPGStore(pool)

	before, err := store.LoadSeason(context.Background(), storeSeason, "regular_season")
	require.NoError(t, err)
	require.Len(t, before.Rows, 2)
	assert.Equal(t, int64(storeGame), before.Rows[0].GameID)
	assert.Equal(t, int32(storeSeason), before.Rows[0].Season)
	assert.Equal(t, "2098-10-01", before.Rows[0].GameDate)
	assert.Equal(t, ptr(int64(storeHome)), before.Rows[0].TeamID)
	assert.Equal(t, "left", before.Rows[0].HomeTeamDefendingSide)
	assert.Equal(t, ptr(int32(1551)), before.Rows[0].RawSituation)
	assert.Equal(t, int32(0), *before.Rows[0].RawX, "a recorded zero is not NULL")
	assert.Equal(t, int32(0), *before.Rows[0].RawY, "a recorded zero is not NULL")
	assert.False(t, before.Rows[0].IsGoal)
	assert.Equal(t, int64(901), *before.Rows[0].ShooterID)
	assert.Equal(t, int64(storeGame+4), before.Rows[1].GameID)
	assert.Nil(t, before.Rows[1].RawX)
	assert.Nil(t, before.Rows[1].RawY)
	assert.Equal(t, []Exclusion{ExcludeMissingCoordinate}, before.Rows[1].Exclusions)
	assert.Equal(t, "2098-10-03", before.SourceMaxGameDate)
	assert.Equal(t, []Coverage{{Season: storeSeason, TeamID: storeHome, Period: 1,
		Attempts: 2, WithCoordinates: 1, WithDirection: 2, Eligible: 1}}, before.Coverage)

	storeExec(t, pool, `DELETE FROM games WHERE id = $1`, storeGame+5)
	withoutHeader, err := store.LoadSeason(context.Background(), storeSeason, "regular_season")
	require.NoError(t, err)
	assert.Equal(t, "2098-10-02", withoutHeader.SourceMaxGameDate)
	assert.NotEqual(t, before.SourceHash, withoutHeader.SourceHash)

	storeExec(t, pool, `
UPDATE play_events
SET type_desc_key = 'goal', shooting_player_id = NULL,
    scoring_player_id = 902, shot_type = 'snap'
WHERE game_id = $1 AND event_id = 1`, storeGame)

	after, err := store.LoadSeason(context.Background(), storeSeason, "regular_season")
	require.NoError(t, err)
	require.Len(t, after.Rows, 2)
	assert.True(t, after.Rows[0].IsGoal)
	assert.Equal(t, int64(902), *after.Rows[0].ShooterID)
	assert.Equal(t, "snap", after.Rows[0].ShotType)
	assert.NotEqual(t, before.SourceHash, after.SourceHash)
}
