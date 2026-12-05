package usagefeature

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/playerfeature"
)

const (
	h1, h2, h3, h4         = 11, 12, 13, 14
	a1, a2, a3             = 21, 22, 23
	homeGoalie, awayGoalie = 31, 32
	unfinishedGame         = 4
)

var (
	homeSkaters = []int64{h1, h2, h3, h4}
	awaySkaters = []int64{a1, a2, a3}
)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

// seedGames stores game 1 (regulation, every input), game 2 (shootout,
// box score and play by play), game 3 (regulation, box score only) and an
// unfinished game 4, each with h1-h4 and a1-a3 and one goalie per club.
func seedGames(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, id := range append(append([]int64{homeGoalie, awayGoalie}, homeSkaters...), awaySkaters...) {
		exec(t, pool, `INSERT INTO players (id, first_name, last_name) VALUES ($1, 'Usage', 'Fixture')`, id)
	}
	for _, g := range []struct {
		id     int64
		day    int
		state  string
		period string
	}{{1, 1, "OFF", "REG"}, {2, 2, "FINAL", "SO"}, {3, 3, "OFF", "REG"}, {unfinishedGame, 4, "LIVE", "REG"}} {
		exec(t, pool, `
INSERT INTO games (id, season, game_type, game_date, game_state, period_type, home_team_id, away_team_id)
VALUES ($1, $2, 'regular_season', $3, $4, $5, $6, $7)`, g.id, testSeason, day(g.day), g.state, g.period, homeClub, awayClub)
		for i, p := range append(append([]int64{}, homeSkaters...), awaySkaters...) {
			club, gwg := int64(homeClub), 0
			if i >= len(homeSkaters) {
				club = awayClub
			}
			if p == h1 && g.id == 1 {
				gwg = 1
			}
			exec(t, pool, `
INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position,
    toi_seconds, shots_on_goal, power_play_goals, power_play_points, game_winning_goals)
VALUES ($1, $2, $3, $4, $5, 'C', 120, 1, 0, 0, $6)`, g.id, p, club, club == homeClub, i+1, gwg)
		}
		for _, goalie := range []struct{ id, club int64 }{{homeGoalie, homeClub}, {awayGoalie, awayClub}} {
			exec(t, pool, `
INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, starter, toi_seconds, shots_against)
VALUES ($1, $2, $3, $4, 30, true, 120, 2)`, g.id, goalie.id, goalie.club, goalie.club == homeClub)
		}
	}
}

// seedShiftChart stores game 1's period 1: 40 s of 3v3 (h1-h3 against
// a1-a3), then 60 s of a home 4v3 power play with h4; plus a goal-event
// shift (type 505) that is not a regular shift.
func seedShiftChart(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	id := int64(0)
	shift := func(player, club int64, start, end, typeCode string) {
		id++
		exec(t, pool, `
INSERT INTO shifts (id, game_id, player_id, team_id, period, start_time, end_time, duration,
    shift_number, type_code, detail_code, event_number)
VALUES ($1, 1, $2, $3, 1, $4, $5, '', 1, $6, '0', 0)`, id, player, club, start, end, typeCode)
	}
	for _, p := range []int64{h1, h2, h3, homeGoalie} {
		shift(p, homeClub, "00:00", "01:40", "517")
	}
	shift(h4, homeClub, "00:40", "01:40", "517")
	for _, p := range []int64{a1, a2, a3, awayGoalie} {
		shift(p, awayClub, "00:00", "01:40", "517")
	}
	shift(a1, awayClub, "00:00", "01:40", "505")
}

// seedPlayByPlay stores h1's four attempts in game 1 (shot on goal, miss,
// blocked shot, goal), a faceoff and a shootout goal that are not
// attempts, and one shot by a2 in game 2.
func seedPlayByPlay(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	event := func(game, eventID int64, period int, periodType, kind string, shooter, scorer *int64) {
		exec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining,
    type_desc_key, sort_order, shooting_player_id, scoring_player_id)
VALUES ($1, $2, $3, $4, '00:10', '19:50', $5, $6, $7, $8)`, game, eventID, period, periodType, kind, eventID, shooter, scorer)
	}
	player := func(id int64) *int64 { return &id }
	event(1, 1, 1, "REG", "shot-on-goal", player(h1), nil)
	event(1, 2, 1, "REG", "missed-shot", player(h1), nil)
	event(1, 3, 1, "REG", "blocked-shot", player(h1), nil)
	event(1, 4, 1, "REG", "goal", nil, player(h1))
	event(1, 5, 1, "REG", "faceoff", nil, nil)
	event(1, 6, 5, "SO", "goal", nil, player(h1))
	event(2, 1, 1, "REG", "shot-on-goal", player(a2), nil)
}

func TestLoad_ReadsEveryInputAndDerivesTheShiftChart(t *testing.T) {
	pool := pgtest.Open(t, "games", "players")
	seedGames(t, pool)
	seedShiftChart(t, pool)
	seedPlayByPlay(t, pool)

	in, err := NewPGStore(pool).Load(context.Background(), testSeason, day(4))
	require.NoError(t, err)

	type gameInputs struct {
		id                     int64
		state                  playerfeature.GameState
		shiftChart, playByPlay bool
		logs                   LogCoverage
	}
	var games []gameInputs
	for _, g := range in.Games {
		games = append(games, gameInputs{g.ID, g.State, g.ShiftChart, g.PlayByPlay, g.Logs})
	}
	assert.Equal(t, []gameInputs{
		{1, playerfeature.GameFinal, true, true, LogsImported},
		{2, playerfeature.GameFinal, false, true, LogsUnverifiable},
		{3, playerfeature.GameFinal, false, false, LogsMissing},
		{unfinishedGame, playerfeature.GameUnfinished, false, false, LogsMissing},
	}, games)
	assert.Equal(t, []ShotAttempts{{GameID: 1, PlayerID: h1, Attempts: 4}, {GameID: 2, PlayerID: a2, Attempts: 1}}, in.ShotAttempts)
	assert.Equal(t, []ClubStrength{
		{GameID: 1, TeamID: homeClub, StrengthTOI: StrengthTOI{Even: 40, PowerPlay: 60}},
		{GameID: 1, TeamID: awayClub, StrengthTOI: StrengthTOI{Even: 40, ShortHanded: 60}},
	}, in.ClubStrength)
	assert.Contains(t, in.SkaterStrength, SkaterStrength{GameID: 1, PlayerID: h4, TeamID: homeClub, StrengthTOI: StrengthTOI{PowerPlay: 60}})
	assert.Contains(t, in.SkaterStrength, SkaterStrength{GameID: 1, PlayerID: a1, TeamID: awayClub, StrengthTOI: StrengthTOI{Even: 40, ShortHanded: 60}},
		"the goal-event shift is not a second shift")
	assert.Len(t, in.SkaterStrength, len(homeSkaters)+len(awaySkaters))
	assert.Contains(t, in.Pairs, Pair{GameID: 1, PlayerID: h1, TeammateID: h2, SharedSeconds: 40})
	assert.Len(t, in.Pairs, 12, "every ordered pair of the 3v3 skaters of each club")
	assert.Len(t, in.Skaters, 4*(len(homeSkaters)+len(awaySkaters)))
	require.Len(t, in.Goalies, 8)
	require.NotNil(t, in.Goalies[0].Starter)
	assert.True(t, *in.Goalies[0].Starter)

	f, err := Extract(in)
	require.NoError(t, err)
	u, ok := findSkater(f, h4, playerfeature.WindowSeason)
	require.True(t, ok)
	assert.Equal(t, 3, u.GamesPlayed, "the unfinished game is left out")
	assert.Equal(t, Metric{Status: StatusMissing, Numerator: 60, Denominator: 60, CoveredGames: 1, Games: 3}, u.PowerPlayShare,
		"one shift chart in three games")
}

func TestLoad_EmptySeason(t *testing.T) {
	pool := pgtest.Open(t, "games", "players")

	in, err := NewPGStore(pool).Load(context.Background(), testSeason, day(4))
	require.NoError(t, err)
	f, err := Extract(in)
	require.NoError(t, err)

	assert.Empty(t, f.Skaters)
	assert.Empty(t, f.Goalies)
}
