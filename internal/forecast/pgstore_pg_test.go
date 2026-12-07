package forecast

// PostgreSQL-backed tests of PGStore. They skip unless PUCKDB_TEST_PG_URL
// names a test database (see CLAUDE.md "Database-backed tests").

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/projection"
)

const (
	pgSeason      = 20242025
	pgOtherSeason = 20232024

	pgHome int64 = 1
	pgAway int64 = 2

	pgSkaterA   int64 = 5_001
	pgSkaterB   int64 = 5_002
	pgGoalieOne int64 = 5_101
	pgGoalieTwo int64 = 5_102
	pgGoalieNew int64 = 5_103

	pgGameFinal    int64 = 7_001
	pgGameOff      int64 = 7_002
	pgGameOther    int64 = 7_003
	pgGamePre      int64 = 7_004
	pgGameFuture   int64 = 7_005
	pgGameLive     int64 = 7_006
	pgGamePlayoffs int64 = 7_007
)

type pgGame struct {
	id     int64
	season int
	kind   string
	state  string
	date   time.Time
}

var pgGames = []pgGame{
	{pgGameFinal, pgSeason, "regular_season", "FINAL", pgDay(10, 9)},
	{pgGameOff, pgSeason, "regular_season", "OFF", pgDay(10, 12)},
	{pgGameOther, pgOtherSeason, "regular_season", "FINAL", pgDay(10, 10)},
	{pgGamePre, pgSeason, "preseason", "FINAL", pgDay(10, 11)},
	{pgGameFuture, pgSeason, "regular_season", "FUT", pgDay(10, 13)},
	{pgGameLive, pgSeason, "regular_season", "LIVE", pgDay(10, 14)},
	{pgGamePlayoffs, pgSeason, "playoffs", "FINAL", pgDay(10, 15)},
}

func pgDay(month time.Month, day int) time.Time {
	return time.Date(2024, month, day, 0, 0, 0, 0, time.UTC)
}

func pgExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func pgOpen(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return pgtest.Open(t, "games", "players", "seasons")
}

// pgSeed inserts the games, the players and one box-score line of each
// skater and goalie in every game, plus the faceoffs of the final game:
// skater A wins three and loses two against B, so a join multiplying
// box-score rows by faceoff rows would show.
func pgSeed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, id := range []int64{pgSkaterA, pgSkaterB, pgGoalieOne, pgGoalieTwo, pgGoalieNew} {
		pgExec(t, pool, `INSERT INTO players (id, first_name, last_name) VALUES ($1, 'P', 'Fixture')`, id)
	}
	for _, g := range pgGames {
		pgExec(t, pool, `INSERT INTO games (id, season, game_type, game_date, home_team_id, away_team_id, game_state)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, g.id, g.season, g.kind, g.date, pgHome, pgAway, g.state)
		pgExec(t, pool, `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, toi_seconds, goals)
			VALUES ($1, $2, $3, TRUE, 9, 'C', 600, 1), ($1, $4, $5, FALSE, 10, 'D', 500, 0)`,
			g.id, pgSkaterA, pgHome, pgSkaterB, pgAway)
		pgExec(t, pool, `INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, starter, toi_seconds, saves, shots_against)
			VALUES ($1, $2, $3, TRUE, 30, TRUE, 3600, 9, 10)`, g.id, pgGoalieOne, pgHome)
	}
	// Faceoffs of the final game, and noise that must not count: a hit event
	// and a faceoff in a game of another season.
	faceoff := func(gameID, eventID, winner, loser int64, kind string) {
		pgExec(t, pool, `INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining,
			type_desc_key, sort_order, winning_player_id, losing_player_id)
			VALUES ($1, $2, 1, 'REG', '00:00', '20:00', $3::play_event_type, $4, $5, $6)`, gameID, eventID, kind, int32(eventID), winner, loser)
	}
	for event := range int64(3) {
		faceoff(pgGameFinal, event+1, pgSkaterA, pgSkaterB, "faceoff")
	}
	faceoff(pgGameFinal, 4, pgSkaterB, pgSkaterA, "faceoff")
	faceoff(pgGameFinal, 5, pgSkaterB, pgSkaterA, "faceoff")
	faceoff(pgGameFinal, 6, pgSkaterA, pgSkaterB, "hit")
	faceoff(pgGameOther, 1, pgSkaterA, pgSkaterB, "faceoff")
}

func TestLoadSeasonKeepsOnlyCompletedRegularSeasonGames(t *testing.T) {
	pool := pgOpen(t)
	pgSeed(t, pool)

	data, err := NewPGStore(pool).LoadSeason(context.Background(), pgSeason)
	require.NoError(t, err)
	require.Equal(t, pgSeason, data.Season)
	require.Equal(t, []Game{
		{ID: pgGameFinal, Date: pgDay(10, 9), HomeTeamID: pgHome, AwayTeamID: pgAway},
		{ID: pgGameOff, Date: pgDay(10, 12), HomeTeamID: pgHome, AwayTeamID: pgAway},
	}, data.Games)
	require.Len(t, data.Skaters, 4, "two skaters in each of the two games")
	require.Len(t, data.Goalies, 2)
	for _, g := range data.Skaters {
		require.Contains(t, []int64{pgGameFinal, pgGameOff}, g.GameID)
	}
}

func TestLoadSeasonMapsSkaterColumnsAndCountsFaceoffsOnce(t *testing.T) {
	pool := pgOpen(t)
	pgSeed(t, pool)
	pgExec(t, pool, `UPDATE game_skater_stats SET goals = 2, assists = 3, plus_minus = -1, penalty_minutes = 4,
		power_play_points = 1, shots_on_goal = 6, hits = 7, blocked_shots = 8, toi_seconds = 1234
		WHERE game_id = $1 AND player_id = $2`, pgGameFinal, pgSkaterA)

	data, err := NewPGStore(pool).LoadSeason(context.Background(), pgSeason)
	require.NoError(t, err)
	// Ordered by date, game and player: the final game's two rows first.
	require.Equal(t, []SkaterGame{
		{
			PlayerID: pgSkaterA, GameID: pgGameFinal, TeamID: pgHome, Date: pgDay(10, 9), Position: "C",
			TOISeconds: 1234, Goals: 2, Assists: 3, PlusMinus: -1, PenaltyMinutes: 4, PowerPlayPoints: 1,
			ShotsOnGoal: 6, Hits: 7, BlockedShots: 8, FaceoffsWon: 3, FaceoffsLost: 2,
		},
		{
			PlayerID: pgSkaterB, GameID: pgGameFinal, TeamID: pgAway, Date: pgDay(10, 9), Position: "D",
			TOISeconds: 500, FaceoffsWon: 2, FaceoffsLost: 3,
		},
		{PlayerID: pgSkaterA, GameID: pgGameOff, TeamID: pgHome, Date: pgDay(10, 12), Position: "C", TOISeconds: 600, Goals: 1},
		{PlayerID: pgSkaterB, GameID: pgGameOff, TeamID: pgAway, Date: pgDay(10, 12), Position: "D", TOISeconds: 500},
	}, data.Skaters)
}

func TestLoadSeasonMapsGoalieStarterAndDecision(t *testing.T) {
	pool := pgOpen(t)
	pgSeed(t, pool)
	// Game one: the starter with a win. Game two: he is replaced by a
	// relief goalie with no starter flag and a loss, and a dressed backup
	// with neither flag nor decision.
	pgExec(t, pool, `UPDATE game_goalie_stats SET decision = 'W', goals_against = 1, saves = 27, shots_against = 28
		WHERE game_id = $1`, pgGameFinal)
	pgExec(t, pool, `UPDATE game_goalie_stats SET starter = FALSE, toi_seconds = 1200, decision = 'L', saves = 5, shots_against = 7, goals_against = 2
		WHERE game_id = $1`, pgGameOff)
	pgExec(t, pool, `INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, starter, decision)
		VALUES ($1, $2, $3, FALSE, 31, NULL, NULL)`, pgGameOff, pgGoalieNew, pgAway)

	data, err := NewPGStore(pool).LoadSeason(context.Background(), pgSeason)
	require.NoError(t, err)
	require.Equal(t, []GoalieGame{
		{
			PlayerID: pgGoalieOne, GameID: pgGameFinal, TeamID: pgHome, Date: pgDay(10, 9),
			Started: true, Won: true, TOISeconds: 3600, ShotsAgainst: 28, Saves: 27, GoalsAgainst: 1,
		},
		{
			PlayerID: pgGoalieOne, GameID: pgGameOff, TeamID: pgHome, Date: pgDay(10, 12),
			TOISeconds: 1200, ShotsAgainst: 7, Saves: 5, GoalsAgainst: 2,
		},
		{PlayerID: pgGoalieNew, GameID: pgGameOff, TeamID: pgAway, Date: pgDay(10, 12)},
	}, data.Goalies)
}

func TestLoadSeasonOfAnEmptySeasonIsEmpty(t *testing.T) {
	pool := pgOpen(t)
	pgSeed(t, pool)
	data, err := NewPGStore(pool).LoadSeason(context.Background(), 20192020)
	require.NoError(t, err)
	require.Equal(t, SeasonData{Season: 20192020}, data)
}

func TestLoadPriorRefusesUnknownSeason(t *testing.T) {
	pool := pgOpen(t)
	_, err := NewPGStore(pool).LoadPrior(context.Background(), projection.DefaultConfig(), pgSeason)
	require.ErrorIs(t, err, pgx.ErrNoRows)
	require.ErrorContains(t, err, "load season 20242025")
}

func TestLoadPriorProjectsFromTheSeasonsFirstDay(t *testing.T) {
	pool := pgOpen(t)
	start := pgDay(10, 4)
	pgExec(t, pool, `INSERT INTO seasons (id, standings_start, standings_end) VALUES ($1, $2, '2025-04-17')`, pgSeason, start)

	prior, err := NewPGStore(pool).LoadPrior(context.Background(), projection.DefaultConfig(), pgSeason)
	require.NoError(t, err)
	require.Equal(t, pgSeason, prior.TargetSeason)
	require.Equal(t, start, prior.AsOf)
	require.Equal(t, projection.DefaultConfig().MaxGames, prior.Config.MaxGames)
	require.Equal(t, projection.CurrentModelVersion, prior.Config.ModelVersion)
	require.Empty(t, prior.Players, "no history before the season, no projection")
}

func TestLoadPriorReadsOnlyHistoryBeforeTheSeasonsFirstDay(t *testing.T) {
	pool := pgOpen(t)
	start := pgDay(10, 4)
	pgExec(t, pool, `INSERT INTO seasons (id, standings_start, standings_end) VALUES ($1, $2, '2025-04-17')`, pgSeason, start)
	for _, id := range []int64{pgSkaterA, pgSkaterB} {
		pgExec(t, pool, `INSERT INTO players (id, first_name, last_name) VALUES ($1, 'P', 'Fixture')`, id)
	}
	// Both rows belong to the season before (the projection never reads the
	// target season's), but only skater A's is dated by the first day:
	// a prior loaded as of any later date would project skater B too.
	played := func(gameID int64, season int, date time.Time, skater int64) {
		pgExec(t, pool, `INSERT INTO games (id, season, game_type, game_date, home_team_id, away_team_id, game_state)
			VALUES ($1, $2, 'regular_season', $3, $4, $5, 'FINAL')`, gameID, season, date, pgHome, pgAway)
		pgExec(t, pool, `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, toi_seconds, goals)
			VALUES ($1, $2, $3, TRUE, 9, 'C', 900, 1)`, gameID, skater, pgHome)
	}
	played(pgGameOther, pgOtherSeason, time.Date(2024, time.March, 1, 0, 0, 0, 0, time.UTC), pgSkaterA)
	played(pgGameFinal, pgOtherSeason, start.AddDate(0, 0, 1), pgSkaterB)

	prior, err := NewPGStore(pool).LoadPrior(context.Background(), projection.DefaultConfig(), pgSeason)
	require.NoError(t, err)
	var ids []int64
	for _, p := range prior.Players {
		if p.PlayerID != nil {
			ids = append(ids, *p.PlayerID)
		}
	}
	require.Equal(t, []int64{pgSkaterA}, ids)
}
