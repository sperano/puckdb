package curiosity

// PostgreSQL fixtures: small hand-built seasons whose answers were worked
// out by hand in each test.

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
)

// Fixture seasons and clubs.
const (
	fixSeason     = 20232024
	fixPrevSeason = 20222023
	fixOldSeason  = 19951996
	teamA         = int64(1)
	teamB         = int64(2)
	teamC         = int64(3)
)

// fixtureTables are truncated before each test (CASCADE empties the box
// scores, events and builds referencing them).
var fixtureTables = []string{
	"games", "players", "seasons", "curiosity_streak_builds", "player_feature_input_revisions",
}

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	ctx  context.Context
	// nextEvent numbers play-by-play events per fixture.
	nextEvent int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, pool: pgtest.Open(t, fixtureTables...), ctx: context.Background()}
	return f
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	_, err := f.pool.Exec(f.ctx, sql, args...)
	require.NoError(f.t, err, sql)
}

// season inserts a season and its three clubs (abbreviations AAA, BBB, CCC).
func (f *fixture) season(id int) {
	f.t.Helper()
	start := id / seasonIDYears
	f.exec(`INSERT INTO seasons (id, standings_start, standings_end) VALUES ($1, $2, $3)`, id,
		time.Date(start, time.October, 1, 0, 0, 0, 0, time.UTC), time.Date(start+1, time.June, 30, 0, 0, 0, 0, time.UTC))
	for team, abbrev := range map[int64]string{teamA: "AAA", teamB: "BBB", teamC: "CCC"} {
		f.exec(`INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev) VALUES ($1, $2, $3, $4, 'Fixture', 'F')`,
			id, team, abbrev+" club", abbrev)
	}
}

// player inserts a player.
func (f *fixture) player(id int64, last, position string, birth time.Time, active bool) {
	f.t.Helper()
	var birthDate *time.Time
	if !birth.IsZero() {
		birthDate = &birth
	}
	f.exec(`INSERT INTO players (id, first_name, last_name, position, birth_date, is_active)
		VALUES ($1, 'Fix', $2, $3::player_position, $4, $5)`, id, last, position, birthDate, active)
}

// fixGame is one game row.
type fixGame struct {
	id                   int64
	season               int
	gameType             GameType
	date                 time.Time
	home, away           int64
	homeScore, awayScore int
	homeSOG, awaySOG     int
	decision             Decision
	state                string
}

func (f *fixture) game(g fixGame) {
	f.t.Helper()
	if g.gameType == "" {
		g.gameType = RegularSeason
	}
	if g.decision == "" {
		g.decision = DecisionRegulation
	}
	if g.state == "" {
		g.state = "OFF"
	}
	f.exec(`INSERT INTO games (id, season, game_type, game_date, home_team_id, away_team_id, home_team_score,
		away_team_score, home_team_sog, away_team_sog, period_type, game_state)
		VALUES ($1, $2, $3::game_type, $4, $5, $6, $7, $8, $9, $10, $11::period_type, $12::game_state)`,
		g.id, g.season, string(g.gameType), g.date, g.home, g.away, g.homeScore, g.awayScore, g.homeSOG, g.awaySOG,
		string(g.decision), g.state)
}

// skater inserts a skater box-score row (points = goals + assists).
func (f *fixture) skater(gameID, playerID, teamID int64, position string, goals, assists int) {
	f.t.Helper()
	f.exec(`INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals,
		assists, points) VALUES ($1, $2, $3, false, 0, $4::player_position, $5, $6, $7)`,
		gameID, playerID, teamID, position, goals, assists, goals+assists)
}

// fixShootoutPeriod is the period of a fixture's shootout events.
const fixShootoutPeriod = 5

// event inserts a play-by-play event; shooter is the shooting player (the
// scoring player of a goal).
func (f *fixture) event(gameID int64, period int, clock, kind string, teamID, shooter int64, sortOrder int) int64 {
	f.t.Helper()
	f.nextEvent++
	periodType := "REG"
	switch {
	case period >= fixShootoutPeriod:
		periodType = "SO"
	case period > 3:
		periodType = "OT"
	}
	var shooting, scoring *int64
	if shooter != 0 {
		if kind == "goal" {
			scoring = &shooter
		} else {
			shooting = &shooter
		}
	}
	var owner *int64
	if teamID != 0 {
		owner = &teamID
	}
	f.exec(`INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining,
		type_desc_key, sort_order, event_owner_team_id, shooting_player_id, scoring_player_id)
		VALUES ($1, $2, $3, $4::period_type, $5, '00:00', $6::play_event_type, $7, $8, $9, $10)`,
		gameID, f.nextEvent, period, periodType, clock, kind, sortOrder, owner, shooting, scoring)
	return f.nextEvent
}

// goal inserts a goal event.
func (f *fixture) goal(gameID int64, period int, clock string, teamID int64) {
	f.t.Helper()
	f.event(gameID, period, clock, "goal", teamID, 0, int(f.nextEvent))
}

// day is the n-th day of the fixture season (October n+1).
func day(n int) time.Time {
	return time.Date(fixSeason/seasonIDYears, time.October, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
}

// gameID is the fixture game ID of the n-th game.
func gameID(n int) int64 { return int64(2023020000 + n) }
