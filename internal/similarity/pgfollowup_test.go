package similarity

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/require"
)

func TestFollowupsClassifiesAndBatchesRequests(t *testing.T) {
	pool := pgtest.Open(t, "seasons", "players", "player_season_totals")
	ctx := context.Background()
	_, err := pool.Exec(ctx, `INSERT INTO players (id, first_name, last_name) VALUES
		(11, 'First', 'Neighbor'), (22, 'Second', 'Neighbor'), (33, 'Third', 'Neighbor')`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO seasons (id, standings_start, standings_end) VALUES
		(20212022, '2021-10-01', '2022-04-30'),
		(20232024, '2023-10-01', '2024-04-30')`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO player_season_totals
		(player_id, season, game_type, league_abbrev, team_name, sequence, games_played) VALUES
		(11, 20212022, 'regular_season', 'NHL', 'First', 0, 20),
		(11, 20212022, 'regular_season', 'NHL', 'Second', 1, 30),
		(22, 20212022, 'regular_season', 'NHL', 'Only', 0, 10),
		(11, 20212022, 'playoffs', 'NHL', 'Ignored', 0, 99),
		(11, 20212022, 'regular_season', 'AHL', 'Ignored', 0, 99)`)
	require.NoError(t, err)

	rows, err := NewPGSource(pool).Followups(ctx,
		[]Neighbor{{PlayerID: 11, Season: 20202021}, {PlayerID: 22, Season: 20202021}, {PlayerID: 33, Season: 20202021}},
		[]int{1, 3, 5}, time.Date(2022, 6, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, []Followup{
		{PlayerID: 11, Season: 20202021, Horizon: 1, Status: FollowupObserved, Games: 50, Seasons: 1},
		{PlayerID: 11, Season: 20202021, Horizon: 3, Status: FollowupCensored},
		{PlayerID: 11, Season: 20202021, Horizon: 5, Status: FollowupUnavailable},
		{PlayerID: 22, Season: 20202021, Horizon: 1, Status: FollowupObserved, Games: 10, Seasons: 1},
		{PlayerID: 22, Season: 20202021, Horizon: 3, Status: FollowupCensored},
		{PlayerID: 22, Season: 20202021, Horizon: 5, Status: FollowupUnavailable},
		{PlayerID: 33, Season: 20202021, Horizon: 1, Status: FollowupObserved},
		{PlayerID: 33, Season: 20202021, Horizon: 3, Status: FollowupCensored},
		{PlayerID: 33, Season: 20202021, Horizon: 5, Status: FollowupUnavailable},
	}, rows)
}

func TestClassifyFollowupsCensoringBoundaries(t *testing.T) {
	metadata := map[int]sqlcdb.Season{
		20212022: {ID: 20212022, StandingsEnd: pgtype.Date{}},
		20222023: {
			ID:           20222023,
			StandingsEnd: pgtype.Date{Time: time.Date(2023, 4, 30, 0, 0, 0, 0, time.UTC), Valid: true},
		},
	}
	rows, observed := classifyFollowups(
		[]Neighbor{{PlayerID: 11, Season: 20202021}},
		[]int{1, 2},
		metadata,
		time.Date(2023, 4, 30, 23, 59, 59, 0, time.UTC),
	)

	require.Equal(t, []Followup{
		{PlayerID: 11, Season: 20202021, Horizon: 1, Status: FollowupCensored},
		{PlayerID: 11, Season: 20202021, Horizon: 2, Status: FollowupObserved},
	}, rows)
	require.Equal(t, []observedFollowup{{resultIndex: 1, lastSeason: 20222023}}, observed)

	rows, observed = classifyFollowups(
		[]Neighbor{{PlayerID: 11, Season: 20202021}},
		[]int{2},
		metadata,
		time.Date(2023, 4, 29, 23, 59, 59, 0, time.UTC),
	)
	require.Equal(t, []Followup{
		{PlayerID: 11, Season: 20202021, Horizon: 2, Status: FollowupCensored},
	}, rows)
	require.Empty(t, observed)
}

func TestAddSeasons(t *testing.T) {
	tests := []struct {
		horizon int
		want    int
	}{
		{horizon: 1, want: 20212022},
		{horizon: 3, want: 20232024},
		{horizon: 5, want: 20252026},
	}
	for _, test := range tests {
		require.Equal(t, test.want, addSeasons(20202021, test.horizon))
	}
}
