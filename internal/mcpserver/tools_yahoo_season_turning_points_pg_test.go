package mcpserver

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	pgTurningLeague int32 = 990782
	pgTurningTeamA  int32 = 1
	pgTurningTeamB  int32 = 2
	pgTurningPlayer int32 = 990782001
	pgTurningKey          = "465.l.990782.tr.1"
)

func TestListYahooSeasonTransactionPlayersResolvesTeams(t *testing.T) {
	pool := pgtest.Open(t)
	cleanupTurningPointFixture(t, pool)
	t.Cleanup(func() { cleanupTurningPointFixture(t, pool) })
	ctx := context.Background()
	_, err := pool.Exec(ctx, `INSERT INTO yahoo_leagues (id, league_key, name, season)
		VALUES ($1, '465.l.990782', 'Turning points test', 3007)`, pgTurningLeague)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO yahoo_teams (league_id, id, team_key, name) VALUES
		($1, $2, '465.l.990782.t.1', 'A'), ($1, $3, '465.l.990782.t.2', 'B')`,
		pgTurningLeague, pgTurningTeamA, pgTurningTeamB)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO yahoo_transactions (league_id, transaction_key, type, timestamp)
		VALUES ($1, $2, 'trade', 1160000000)`, pgTurningLeague, pgTurningKey)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO yahoo_transaction_players
		(league_id, transaction_key, player_id, type, source_team_key, destination_team_key)
		VALUES ($1, $2, $3, 'trade', '465.l.990782.t.1', '465.l.990782.t.2')`,
		pgTurningLeague, pgTurningKey, pgTurningPlayer)
	require.NoError(t, err)

	rows, err := sqlcdb.New(pool).ListYahooSeasonTransactionPlayers(ctx, pgTurningLeague)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, pgtype.Int4{Int32: pgTurningTeamA, Valid: true}, rows[0].SourceTeamID)
	assert.Equal(t, pgtype.Int4{Int32: pgTurningTeamB, Valid: true}, rows[0].DestinationTeamID)
	assert.Equal(t, pgTurningPlayer, rows[0].YahooPlayerID)
}

func cleanupTurningPointFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	_, err := pool.Exec(ctx, `DELETE FROM yahoo_transactions WHERE league_id = $1`, pgTurningLeague)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `DELETE FROM yahoo_leagues WHERE id = $1`, pgTurningLeague)
	require.NoError(t, err)
}
