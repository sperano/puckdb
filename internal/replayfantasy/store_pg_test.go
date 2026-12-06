package replayfantasy

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/yahoolink"
)

const (
	pgGoalie       = 8478406
	pgUnlinkedTeam = nightTeam + 1
	// pgEmptyDayGame is a game of a date the team has no roster snapshot of.
	pgEmptyDayGame = 2024020099
	pgUnmatchedID  = yahooFirst + 9
)

func pgExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

// seedNight stores two games on nightDate and one the next day, a league of
// season 2024 with the user's linked team and another team, the linked
// team's roster on nightDate only (a dressed skater and goalie, a scratch,
// a player in the other game, an idle player and a Yahoo player with no NHL
// match named by the league pool; the dressed skater's pool name differs
// from his NHL name, which wins), and returns the user's ID.
func seedNight(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	game := `INSERT INTO games (id, season, game_type, game_date, home_team_id, away_team_id)
VALUES ($1, 20242025, 'regular_season', $2, $3, $4)`
	pgExec(t, pool, game, nightGame, nightDate, homeClub, awayClub)
	pgExec(t, pool, game, otherGame, nightDate, otherClub, otherClub+1)
	pgExec(t, pool, game, pgEmptyDayGame, "2024-10-13", homeClub, otherClub)
	for i, id := range []int64{dressed, scratched, elsewhere, idle, pgGoalie} {
		pgExec(t, pool, `INSERT INTO players (id, first_name, last_name, yahoo_id) VALUES ($1, 'First', $2, $3)`,
			id, []string{"Dressed", "Scratched", "Elsewhere", "Idle", "Goalie"}[i], yahooFirst+int32(i))
	}
	pgExec(t, pool, `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position)
VALUES ($1, $2, $3, true, 9, 'C'), ($4, $5, $6, true, 4, 'D')`, nightGame, dressed, homeClub, otherGame, elsewhere, otherClub)
	pgExec(t, pool, `INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number)
VALUES ($1, $2, $3, false, 31)`, nightGame, pgGoalie, awayClub)
	pgExec(t, pool, `INSERT INTO game_scratches (game_id, team_id, player_id) VALUES ($1, $2, $3)`, nightGame, awayClub, scratched)
	// The idle player's rows in other games (a scratch in the other game of
	// the date, a box-score row the next day) exist too, so a query that
	// ignored the game or the date would show.
	pgExec(t, pool, `INSERT INTO game_scratches (game_id, team_id, player_id) VALUES ($1, $2, $3)`, otherGame, otherClub, idle)
	pgExec(t, pool, `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position)
VALUES ($1, $2, $3, true, 5, 'D')`, pgEmptyDayGame, idle, homeClub)
	seedLeague(t, pool)
	var user pgtype.UUID
	require.NoError(t, pool.QueryRow(context.Background(),
		`INSERT INTO app_users (instance, auth_provider, auth_subject, username) VALUES ('puckdb-test', 'authentik', 'replay-fantasy', 'fan') RETURNING id`).Scan(&user))
	pgExec(t, pool, `INSERT INTO app_user_yahoo_teams (user_id, league_id, team_id, source) VALUES ($1, $2, $3, 'manual')`, user, nightLeag, nightTeam)
	value, err := user.Value()
	require.NoError(t, err)
	return value.(string)
}

func seedLeague(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	pgExec(t, pool, `INSERT INTO yahoo_leagues (id, league_key, name, season) VALUES ($1, '453.l.29249', 'Pool', 2024)`, nightLeag)
	pgExec(t, pool, `INSERT INTO yahoo_teams (league_id, id, team_key, name) VALUES ($1, $2, '453.l.29249.t.7', 'Mine'), ($1, $3, '453.l.29249.t.8', 'Theirs')`,
		nightLeag, nightTeam, pgUnlinkedTeam)
	pgExec(t, pool, `INSERT INTO yahoo_league_players (league_key, season, league_id, game_key, player_id, player_key, full_name, eligible_positions, fetched_at)
VALUES ('453.l.29249', 2024, $1, 453, $2, '453.p.1', 'Pool Name', '{C}', now()),
       ('453.l.29249', 2024, $1, 453, $3, '453.p.2', 'Pool Dressed', '{C}', now())`, nightLeag, pgUnmatchedID, yahooFirst)
	roster := `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, selected_position) VALUES ($1, $2, $3, $4, $5)`
	positions := []string{"C", "LW", "D", "BN", "G"}
	for i, pos := range positions {
		pgExec(t, pool, roster, nightLeag, nightTeam, nightDate, yahooFirst+int32(i), pos)
	}
	pgExec(t, pool, roster, nightLeag, nightTeam, nightDate, pgUnmatchedID, "IR")
	// The other team's roster and the linked team's next day exist too, so
	// a query that ignored the team or the date would show.
	pgExec(t, pool, roster, nightLeag, pgUnlinkedTeam, nightDate, yahooFirst+20, "C")
	pgExec(t, pool, roster, nightLeag, nightTeam, "2024-10-11", yahooFirst+21, "C")
}

func newPGService(pool *pgxpool.Pool) *Service {
	return NewService(yahoolink.NewPGStore(pool), NewPGStore(pool), nil)
}

func TestPGNightPlacesTheLinkedTeamsRoster(t *testing.T) {
	pool := pgtest.Open(t, "games", "players", "yahoo_leagues", "yahoo_teams", "yahoo_league_players", "app_users")
	user := seedNight(t, pool)
	ctx := context.Background()

	night, err := newPGService(pool).Night(ctx, user, nightGame, nightLeag, nightTeam)

	require.NoError(t, err)
	assert.Equal(t, Night{
		Team: testTeam, GameID: nightGame, Date: nightDate, Roster: RosterAvailable,
		Players: []Player{
			{YahooPlayerID: yahooFirst, NHLPlayerID: ptr(int64(dressed)), Name: "First Dressed", SelectedPosition: "C",
				Status: StatusInGame, TeamID: ptr(int64(homeClub))},
			{YahooPlayerID: yahooFirst + 1, NHLPlayerID: ptr(int64(scratched)), Name: "First Scratched", SelectedPosition: "LW",
				Status: StatusScratched, TeamID: ptr(int64(awayClub))},
			{YahooPlayerID: yahooFirst + 2, NHLPlayerID: ptr(int64(elsewhere)), Name: "First Elsewhere", SelectedPosition: "D",
				Status: StatusOtherGame, TeamID: ptr(int64(otherClub)), OtherGameID: ptr(int64(otherGame))},
			{YahooPlayerID: yahooFirst + 3, NHLPlayerID: ptr(int64(idle)), Name: "First Idle", SelectedPosition: "BN", Status: StatusNoGame},
			{YahooPlayerID: yahooFirst + 4, NHLPlayerID: ptr(int64(pgGoalie)), Name: "First Goalie", SelectedPosition: "G",
				Status: StatusInGame, TeamID: ptr(int64(awayClub))},
			{YahooPlayerID: pgUnmatchedID, Name: "Pool Name", SelectedPosition: "IR", Status: StatusUnmatched},
		},
	}, night)
}

func TestPGNightWithoutTheDatesSnapshotIsUnavailable(t *testing.T) {
	pool := pgtest.Open(t, "games", "players", "yahoo_leagues", "yahoo_teams", "yahoo_league_players", "app_users")
	user := seedNight(t, pool)

	night, err := newPGService(pool).Night(context.Background(), user, pgEmptyDayGame, nightLeag, nightTeam)

	require.NoError(t, err)
	assert.Equal(t, RosterUnavailable, night.Roster)
	assert.Equal(t, "2024-10-13", night.Date)
	assert.Empty(t, night.Players, "the night before's snapshot is never shown in its place")
}

func TestPGNightRefusesTeamsTheUserIsNotLinkedTo(t *testing.T) {
	pool := pgtest.Open(t, "games", "players", "yahoo_leagues", "yahoo_teams", "yahoo_league_players", "app_users")
	user := seedNight(t, pool)
	ctx := context.Background()
	svc := newPGService(pool)

	_, err := svc.Night(ctx, user, nightGame, nightLeag, pgUnlinkedTeam)
	require.ErrorIs(t, err, ErrTeamNotLinked)

	var stranger pgtype.UUID
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO app_users (instance, auth_provider, auth_subject, username) VALUES ('puckdb-test', 'authentik', 'stranger', 'stranger') RETURNING id`).Scan(&stranger))
	value, err := stranger.Value()
	require.NoError(t, err)
	_, err = svc.Night(ctx, value.(string), nightGame, nightLeag, nightTeam)
	require.ErrorIs(t, err, ErrTeamNotLinked, "another user's team")
	teams, err := svc.Teams(ctx, value.(string), nightGame)
	require.NoError(t, err)
	assert.Empty(t, teams)

	allowlisted := NewService(yahoolink.NewPGStore(pool), NewPGStore(pool), []int32{nightLeag + 1})
	_, err = allowlisted.Night(ctx, user, nightGame, nightLeag, nightTeam)
	require.ErrorIs(t, err, ErrTeamNotLinked, "a league outside the allowlist")

	teams, err = svc.Teams(ctx, user, nightGame)
	require.NoError(t, err)
	assert.Equal(t, []Team{testTeam}, teams)
}

func TestPGUnknownGame(t *testing.T) {
	pool := pgtest.Open(t, "games")
	_, err := NewPGStore(pool).Game(context.Background(), nightGame)
	require.ErrorIs(t, err, ErrGameNotFound)
	_, err = NewPGStore(pool).Night(context.Background(), nightGame, testTeam)
	require.ErrorIs(t, err, ErrGameNotFound)
}
