package nhl

// PostgreSQL-backed regression coverage for ImportClubStats: a club stats
// player missing from players used to fail the import on the players foreign
// key. It skips unless PUCKDB_TEST_PG_URL names a dedicated test database.

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/stretchr/testify/require"
)

// The test season and club are far from any real one so the test never touches
// rows another package's tests rely on.
const (
	clubStatsPGStartYear = 1900
	clubStatsPGSeasonID  = 19001901
	clubStatsPGTeamID    = 990_001
	clubStatsPGAbbrev    = "TST"
	clubStatsPGKnown     = 9_960_101 // already in players
	clubStatsPGSkater    = 9_960_102 // missing skater
	clubStatsPGGoalie    = 9_960_103 // missing goalie
)

// seedClubStatsPG creates the test season, its club and the known player, and removes them
// and everything the import wrote when the test ends.
func seedClubStatsPG(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	cleanup := func() {
		ctx := context.Background()
		for _, sql := range []string{
			`DELETE FROM club_skater_stats WHERE season = $1`,
			`DELETE FROM club_goalie_stats WHERE season = $1`,
			`DELETE FROM season_teams WHERE season = $1`,
			`DELETE FROM seasons WHERE id = $1`,
		} {
			_, err := pool.Exec(ctx, sql, clubStatsPGSeasonID)
			require.NoError(t, err)
		}
		_, err := pool.Exec(ctx, `DELETE FROM players WHERE id = ANY($1)`,
			[]int64{clubStatsPGKnown, clubStatsPGSkater, clubStatsPGGoalie})
		require.NoError(t, err)
	}
	cleanup()
	t.Cleanup(cleanup)
	_, err := pool.Exec(context.Background(), `
INSERT INTO seasons (id, standings_start, standings_end) VALUES ($1, '1900-10-01', '1901-04-30')`,
		clubStatsPGSeasonID)
	require.NoError(t, err)
	_, err = pool.Exec(context.Background(), `
INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev)
VALUES ($1, $2, 'Test Club', $3, 'Test', 'TST')`, clubStatsPGSeasonID, clubStatsPGTeamID, clubStatsPGAbbrev)
	require.NoError(t, err)
	_, err = pool.Exec(context.Background(), `
INSERT INTO players (id, first_name, last_name, position, headshot_url)
VALUES ($1, 'Known', 'Player', 'C', 'https://known.png')`, clubStatsPGKnown)
	require.NoError(t, err)
}

func TestImportClubStatsPG_CreatesMissingPlayers(t *testing.T) {
	pool := pgtest.Open(t)
	seedClubStatsPG(t, pool)
	mem := store.NewMemStorage()
	writeClubStats(t, mem, clubStatsPGStartYear, clubStatsPGAbbrev, &nhlapi.ClubStats{
		Skaters: []nhlapi.ClubSkaterStats{
			{PlayerID: clubStatsPGKnown, FirstName: nhlapi.LocalizedString{Default: "Other"},
				LastName: nhlapi.LocalizedString{Default: "Name"}, Position: nhlapi.PositionLeftWing, GamesPlayed: 10},
			{PlayerID: clubStatsPGSkater, FirstName: nhlapi.LocalizedString{Default: "Sent"},
				LastName: nhlapi.LocalizedString{Default: "Down"}, Position: nhlapi.PositionDefense, GamesPlayed: 3},
		},
		Goalies: []nhlapi.ClubGoalieStats{
			{PlayerID: clubStatsPGGoalie, FirstName: nhlapi.LocalizedString{Default: "Waived"},
				LastName: nhlapi.LocalizedString{Default: "Goalie"}, GamesPlayed: 2},
		},
	})

	act := &SeasonsActivities{Storage: mem, GobCache: newImportTestGobCache()}
	err := act.importClubStatsAt(t, sqlcdb.New(pool), clubStatsPGStartYear)
	require.NoError(t, err)

	type playerRow struct {
		ID               int64
		First, Last, Pos string
		Headshot         string
	}
	rows, err := pool.Query(context.Background(), `
SELECT id, first_name, last_name, position::text, headshot_url FROM players
WHERE id = ANY($1) ORDER BY id`, []int64{clubStatsPGKnown, clubStatsPGSkater, clubStatsPGGoalie})
	require.NoError(t, err)
	var got []playerRow
	for rows.Next() {
		var r playerRow
		require.NoError(t, rows.Scan(&r.ID, &r.First, &r.Last, &r.Pos, &r.Headshot))
		got = append(got, r)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []playerRow{
		{clubStatsPGKnown, "Known", "Player", "C", "https://known.png"},
		{clubStatsPGSkater, "Sent", "Down", "D", ""},
		{clubStatsPGGoalie, "Waived", "Goalie", "G", ""},
	}, got, "missing players are stubbed, an existing one is left as it was")

	var skaterGP, goalieGP int
	require.NoError(t, pool.QueryRow(context.Background(), `
SELECT games_played FROM club_skater_stats WHERE season = $1 AND team_id = $2 AND player_id = $3`,
		clubStatsPGSeasonID, clubStatsPGTeamID, clubStatsPGSkater).Scan(&skaterGP))
	require.NoError(t, pool.QueryRow(context.Background(), `
SELECT games_played FROM club_goalie_stats WHERE season = $1 AND team_id = $2 AND player_id = $3`,
		clubStatsPGSeasonID, clubStatsPGTeamID, clubStatsPGGoalie).Scan(&goalieGP))
	require.Equal(t, 3, skaterGP)
	require.Equal(t, 2, goalieGP)
}
