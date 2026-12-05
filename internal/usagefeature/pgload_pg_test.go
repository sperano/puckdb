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

// Seeded games: in the season up to the cutoff, game 1 (regulation, every
// input), game 2 (shootout, shift chart and play by play), game 3
// (regulation, box score only, its logs missing a power-play point) and an
// unfinished game 4; out of scope, a game after the cutoff, a playoff game
// and a game of another season, each with every input.
const (
	afterCutoffGame, playoffGame, otherSeasonGame = 5, 6, 7
	otherSeason                                   = 20242025
	loadCutoffDay                                 = 4
)

type seededGame struct {
	id, season      int64
	gameType        string
	day             int
	state, period   string
	gwg, ppGoals    bool // h1 scores the game-winning goal, h2 a power-play goal
	ppPoint         bool // h2's power-play goal is a power-play point
	nullAwayStarter bool // the away goalie's starter is NULL
}

var seededGames = []seededGame{
	{id: 1, season: testSeason, gameType: "regular_season", day: 1, state: "OFF", period: "REG", gwg: true, ppGoals: true, ppPoint: true},
	{id: 2, season: testSeason, gameType: "regular_season", day: 2, state: "FINAL", period: "SO"},
	{id: 3, season: testSeason, gameType: "regular_season", day: 3, state: "OFF", period: "REG", gwg: true, ppGoals: true, nullAwayStarter: true},
	{id: unfinishedGame, season: testSeason, gameType: "regular_season", day: 4, state: "LIVE", period: "REG"},
	{id: afterCutoffGame, season: testSeason, gameType: "regular_season", day: 5, state: "OFF", period: "REG", gwg: true},
	{id: playoffGame, season: testSeason, gameType: "playoffs", day: 2, state: "OFF", period: "REG", gwg: true},
	{id: otherSeasonGame, season: otherSeason, gameType: "regular_season", day: 2, state: "OFF", period: "REG", gwg: true},
}

// Box-score values that differ per column, so a swapped mapping fails.
func skaterTOI(game int64, i int) int   { return 600 + 10*i + int(game) }
func skaterShots(i int) int             { return i + 1 }
func goalieTOI(game int64) int          { return 3000 + int(game) }
func goalieShotsAgainst(game int64) int { return 20 + int(game) }
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// seedGames stores every seeded game with h1-h4 and a1-a3 and one goalie
// per club.
func seedGames(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, id := range append(append([]int64{homeGoalie, awayGoalie}, homeSkaters...), awaySkaters...) {
		exec(t, pool, `INSERT INTO players (id, first_name, last_name) VALUES ($1, 'Usage', 'Fixture')`, id)
	}
	for _, g := range seededGames {
		exec(t, pool, `
INSERT INTO games (id, season, game_type, game_date, game_state, period_type, home_team_id, away_team_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, g.id, g.season, g.gameType, day(g.day), g.state, g.period, homeClub, awayClub)
		seedSkaterRows(t, pool, g)
		for _, goalie := range []struct{ id, club int64 }{{homeGoalie, homeClub}, {awayGoalie, awayClub}} {
			var starter *bool
			if goalie.id == homeGoalie || !g.nullAwayStarter {
				starter = new(bool)
				*starter = true
			}
			exec(t, pool, `
INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, starter, toi_seconds, shots_against)
VALUES ($1, $2, $3, $4, 30, $5, $6, $7)`, g.id, goalie.id, goalie.club, goalie.club == homeClub, starter,
				goalieTOI(g.id), goalieShotsAgainst(g.id))
		}
	}
}

func seedSkaterRows(t *testing.T, pool *pgxpool.Pool, g seededGame) {
	t.Helper()
	for i, p := range append(append([]int64{}, homeSkaters...), awaySkaters...) {
		club := int64(homeClub)
		if i >= len(homeSkaters) {
			club = awayClub
		}
		gwg, ppGoals, ppPoints := boolInt(p == h1 && g.gwg), boolInt(p == h2 && g.ppGoals), boolInt(p == h2 && g.ppPoint)
		exec(t, pool, `
INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position,
    toi_seconds, shots_on_goal, power_play_goals, power_play_points, game_winning_goals)
VALUES ($1, $2, $3, $4, $5, 'C', $6, $7, $8, $9, $10)`, g.id, p, club, club == homeClub, i+1,
			skaterTOI(g.id, i), skaterShots(i), ppGoals, ppPoints, gwg)
	}
}

// seedShiftChart stores game 1's period 1: 40 s of 3v3 (h1-h3 against
// a1-a3), then 60 s of a home 4v3 power play with h4, plus a goal-event
// shift (type 505) that is not a regular shift; game 2's 30 s of 3v3; and
// 50 s of 3v3 in each out-of-scope game.
func seedShiftChart(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	id := int64(0)
	shift := func(game, player, club int64, start, end, typeCode string) {
		id++
		exec(t, pool, `
INSERT INTO shifts (id, game_id, player_id, team_id, period, start_time, end_time, duration,
    shift_number, type_code, detail_code, event_number)
VALUES ($1, $2, $3, $4, 1, $5, $6, '', 1, $7, '0', 0)`, id, game, player, club, start, end, typeCode)
	}
	threeOnThree := func(game int64, end string) {
		for _, p := range []int64{h1, h2, h3, homeGoalie} {
			shift(game, p, homeClub, "00:00", end, "517")
		}
		for _, p := range []int64{a1, a2, a3, awayGoalie} {
			shift(game, p, awayClub, "00:00", end, "517")
		}
	}
	threeOnThree(1, "01:40")
	shift(1, h4, homeClub, "00:40", "01:40", "517")
	shift(1, a1, awayClub, "00:00", "01:40", "505")
	threeOnThree(2, "00:30")
	for _, game := range []int64{afterCutoffGame, playoffGame, otherSeasonGame} {
		threeOnThree(game, "00:50")
	}
}

// seedPlayByPlay stores h1's four attempts in game 1 (shot on goal, miss,
// blocked shot, goal), a faceoff and a shootout goal that are not
// attempts, one shot by a2 in game 2 and one by h1 in each out-of-scope
// game.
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
	for _, game := range []int64{afterCutoffGame, playoffGame, otherSeasonGame} {
		event(game, 1, 1, "REG", "shot-on-goal", player(h1), nil)
	}
}

func TestLoad_ReadsEveryInputAndDerivesTheShiftChart(t *testing.T) {
	pool := pgtest.Open(t, "games", "players")
	seedGames(t, pool)
	seedShiftChart(t, pool)
	seedPlayByPlay(t, pool)

	in, err := NewPGStore(pool).Load(context.Background(), testSeason, day(loadCutoffDay))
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
		{2, playerfeature.GameFinal, true, true, LogsUnverifiable},
		{3, playerfeature.GameFinal, false, false, LogsMissing},
		{unfinishedGame, playerfeature.GameUnfinished, false, false, LogsMissing},
	}, games, "game 3 has its game-winning goal but a power-play goal without a power-play point")
	assert.Equal(t, []ShotAttempts{{GameID: 1, PlayerID: h1, Attempts: 4}, {GameID: 2, PlayerID: a2, Attempts: 1}}, in.ShotAttempts)
	assertShiftCharts(t, in)
	assertBoxScores(t, in)

	f, err := Extract(in)
	require.NoError(t, err)
	u, ok := findSkater(f, h4, playerfeature.WindowSeason)
	require.True(t, ok)
	assert.Equal(t, 3, u.GamesPlayed, "the unfinished game is left out")
	assert.Equal(t, Metric{Status: StatusMissing, Numerator: 60, Denominator: 60, CoveredGames: 1, Games: 3}, u.PowerPlayShare,
		"h4 is in one of the two shift charts of three games")
}

// assertShiftCharts checks each game's own derived rows: game 1's power
// play, game 2's 3v3, nothing of the out-of-scope games.
func assertShiftCharts(t *testing.T, in Input) {
	t.Helper()
	assert.Equal(t, []ClubStrength{
		{GameID: 1, TeamID: homeClub, StrengthTOI: StrengthTOI{Even: 40, PowerPlay: 60}},
		{GameID: 1, TeamID: awayClub, StrengthTOI: StrengthTOI{Even: 40, ShortHanded: 60}},
		{GameID: 2, TeamID: homeClub, StrengthTOI: StrengthTOI{Even: 30}},
		{GameID: 2, TeamID: awayClub, StrengthTOI: StrengthTOI{Even: 30}},
	}, in.ClubStrength)
	assert.Contains(t, in.SkaterStrength, SkaterStrength{GameID: 1, PlayerID: h4, TeamID: homeClub, StrengthTOI: StrengthTOI{PowerPlay: 60}})
	assert.Contains(t, in.SkaterStrength, SkaterStrength{GameID: 1, PlayerID: a1, TeamID: awayClub, StrengthTOI: StrengthTOI{Even: 40, ShortHanded: 60}},
		"the goal-event shift is not a second shift")
	assert.Contains(t, in.SkaterStrength, SkaterStrength{GameID: 2, PlayerID: a1, TeamID: awayClub, StrengthTOI: StrengthTOI{Even: 30}})
	assert.Len(t, in.SkaterStrength, len(homeSkaters)+len(awaySkaters)+6, "game 1's seven skaters, game 2's six")
	assert.Contains(t, in.Pairs, Pair{GameID: 1, PlayerID: h1, TeammateID: h2, SharedSeconds: 40})
	assert.Contains(t, in.Pairs, Pair{GameID: 2, PlayerID: h1, TeammateID: h2, SharedSeconds: 30})
	assert.Len(t, in.Pairs, 24, "every ordered pair of the 3v3 skaters of each club, in games 1 and 2")
}

// assertBoxScores checks the column mapping of one skater and goalie row,
// the NULL starter, and that no out-of-scope game's rows are read.
func assertBoxScores(t *testing.T, in Input) {
	t.Helper()
	assert.Len(t, in.Skaters, 4*(len(homeSkaters)+len(awaySkaters)))
	require.Len(t, in.Goalies, 8)
	for _, r := range in.Skaters {
		assert.LessOrEqual(t, r.GameID, int64(unfinishedGame), "skater row of out-of-scope game %d", r.GameID)
	}
	for _, r := range in.Goalies {
		assert.LessOrEqual(t, r.GameID, int64(unfinishedGame), "goalie row of out-of-scope game %d", r.GameID)
	}
	const h2Index = 1
	assert.Contains(t, in.Skaters, SkaterGame{
		GameID: 1, PlayerID: h2, TeamID: homeClub,
		TOISeconds: skaterTOI(1, h2Index), ShotsOnGoal: skaterShots(h2Index), PowerPlayPoints: 1,
	})
	starter := true
	assert.Contains(t, in.Goalies, GoalieGame{
		GameID: 1, PlayerID: homeGoalie, TeamID: homeClub, Starter: &starter,
		TOISeconds: goalieTOI(1), ShotsAgainst: goalieShotsAgainst(1),
	})
	for _, r := range in.Goalies {
		if r.GameID == 3 && r.PlayerID == awayGoalie {
			assert.Nil(t, r.Starter, "a NULL starter is unknown")
		} else {
			assert.NotNil(t, r.Starter, "game %d goalie %d", r.GameID, r.PlayerID)
		}
	}
}

func TestLoad_EmptySeason(t *testing.T) {
	pool := pgtest.Open(t, "games", "players")

	in, err := NewPGStore(pool).Load(context.Background(), testSeason, day(loadCutoffDay))
	require.NoError(t, err)
	f, err := Extract(in)
	require.NoError(t, err)

	assert.Empty(t, f.Skaters)
	assert.Empty(t, f.Goalies)
}

func TestLoad_ReadsTheSeasonInputRevision(t *testing.T) {
	pool := pgtest.Open(t, "games", "players", "player_feature_input_revisions")
	store := NewPGStore(pool)

	in, err := store.Load(context.Background(), testSeason, day(loadCutoffDay))
	require.NoError(t, err)
	assert.Zero(t, in.InputRevision, "a season never bumped is at revision 0")

	exec(t, pool, `INSERT INTO player_feature_input_revisions (season, revision, changed_at) VALUES ($1, 7, now()), ($2, 99, now())`,
		testSeason, otherSeason)
	in, err = store.Load(context.Background(), testSeason, day(loadCutoffDay))
	require.NoError(t, err)
	assert.Equal(t, int64(7), in.InputRevision, "the loaded season's revision, not another season's")
}
