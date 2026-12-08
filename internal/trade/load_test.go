package trade

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const loadLeagueID = 1001

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func seedLeague(t *testing.T, pool *pgxpool.Pool, q *sqlcdb.Queries) {
	t.Helper()
	data, err := json.Marshal(testSnapshot().Rules)
	require.NoError(t, err)
	_, err = q.UpsertYahooLeagueRuleSnapshot(context.Background(), sqlcdb.UpsertYahooLeagueRuleSnapshotParams{
		Season: 2026, LeagueID: loadLeagueID, LeagueKey: testLeagueKey, GameKey: pgtype.Int4{Int32: 465, Valid: true},
		Source: string(draft.SourceYahooAPI), SourceSeason: 2026, SourceLeagueKey: testLeagueKey,
		FetchedAt: pgtype.Timestamptz{Time: day(12, 1), Valid: true}, RulesHash: "seeded-hash", Rules: data,
	})
	require.NoError(t, err)
	exec(t, pool, `INSERT INTO yahoo_leagues (id, league_key, name, season) VALUES ($1, $2, 'Trade League', 2026)`, loadLeagueID, testLeagueKey)
	exec(t, pool, `INSERT INTO yahoo_teams (league_id, id, team_key, name, number_of_moves) VALUES ($1, $2, $3, 'A', 0), ($1, $4, $5, 'B', 0)`,
		loadLeagueID, teamA, testLeagueKey+".t.10", teamB, testLeagueKey+".t.20")
	roster := `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, selected_position, player_status, eligible_positions)
VALUES ($1, $2, $3, $4, $5, '', $6)`
	for _, row := range []struct {
		team, player int
		date         time.Time
		slot         string
		eligible     []string
	}{
		{teamA, 101, day(12, 6), "C", []string{"C"}},
		{teamA, 102, day(12, 6), "BN", []string{"D"}},
		{teamB, 201, day(12, 6), "G", []string{"G"}},
		{teamB, 202, day(12, 5), "LW", []string{"LW"}}, // B's latest roster is Dec 6: not read
		{teamB, 203, day(12, 6), "IR", []string{"D", "IR"}},
	} {
		exec(t, pool, roster, loadLeagueID, row.team, row.date, row.player, row.slot, row.eligible)
	}
	poolRow := `INSERT INTO yahoo_league_players (league_key, season, league_id, game_key, player_id, player_key, full_name, eligible_positions, status, fetched_at)
VALUES ($1, 2026, $2, 465, $3, $4, $5, $6, $7, now())`
	for _, p := range []struct {
		id       int
		name     string
		eligible []string
		status   string
	}{
		{101, "Rostered A", []string{"C"}, ""},
		{202, "Dropped Since", []string{"LW"}, ""},
		{301, "Free Center", []string{"C"}, "DTD"},
		{302, "Free Goalie", []string{"G"}, ""},
	} {
		exec(t, pool, poolRow, testLeagueKey, loadLeagueID, p.id, fmt.Sprintf("465.p.%d", p.id), p.name, p.eligible, p.status)
	}
	exec(t, pool, `INSERT INTO players (id, first_name, last_name, yahoo_id, team_id) VALUES
		(8101, 'A', 'One', 101, 10), (8201, 'B', 'Two', 201, 20), (8301, 'C', 'Three', 301, 30), (8302, 'D', 'Four', 302, NULL)`)
	exec(t, pool, `INSERT INTO games (id, season, game_type, game_date, start_time_utc, game_schedule_state, home_team_id, away_team_id) VALUES
		(1, 20262027, 'regular_season', '2026-12-08', '2026-12-09T03:00:00Z', 'OK', 10, 20),
		(2, 20262027, 'regular_season', '2026-12-10', '2026-12-11T00:00:00Z', 'OK', 30, 40),
		(3, 20262027, 'regular_season', '2026-12-11', '2026-12-12T00:00:00Z', 'OK', 50, 60),
		(4, 20262027, 'regular_season', '2026-12-20', '2026-12-21T00:00:00Z', 'OK', 10, 30),
		(5, 20262027, 'preseason', '2026-12-30', '2026-12-31T00:00:00Z', 'OK', 10, 30)`)
}

func TestLoadReadsBothTeamsAndTheirSurroundings(t *testing.T) {
	pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "yahoo_league_players", "games", "players")
	q := sqlcdb.New(pool)
	seedLeague(t, pool, q)
	req := Request{
		Season: 2026, LeagueID: loadLeagueID, From: day(12, 7), To: day(12, 13), Now: morning,
		Teams: [2]TeamRequest{{TeamID: teamA, Sends: []int{101}}, {TeamID: teamB, Sends: []int{201}}},
	}

	loaded, err := Load(context.Background(), q, req)

	require.NoError(t, err)
	assert.Equal(t, "seeded-hash", loaded.Constraints.RulesHash)
	assert.Equal(t, ReviewVote, loaded.Rules.Review)
	assert.Equal(t, [2]time.Time{day(12, 6), day(12, 6)}, utcDays(loaded.RosterDates))
	in := loaded.Input
	assert.Equal(t, morning, in.Now)
	assert.Equal(t, day(12, 7), in.From)
	assert.Equal(t, day(12, 13), in.To)
	assert.Equal(t, day(12, 20), in.ScheduledThrough.UTC(), "the season's last imported regular-season game")
	assert.Equal(t, []string{replacementAssumption}, in.Assumptions)
	assert.Equal(t, Side{TeamID: teamA, Sends: []int{101},
		Budget: planner.AddBudget{Remaining: 4, Limited: true},
		Roster: []planner.RosterPlayer{
			{YahooPlayerID: 101, EligiblePositions: []string{"C"}, Slot: "C", Availability: planner.AvailableHealthy, NHLTeamID: 10},
			{YahooPlayerID: 102, EligiblePositions: []string{"D"}, Slot: "BN", Availability: planner.AvailableHealthy},
		}}, in.Sides[0])
	assert.Equal(t, []int{201, 203}, ids(in.Sides[1].Roster))
	claimDay := day(12, 9)
	assert.Equal(t, []planner.Candidate{
		{Player: planner.RosterPlayer{YahooPlayerID: 202, Name: "Dropped Since", EligiblePositions: []string{"LW"},
			Availability: planner.AvailableHealthy}, AvailableFrom: claimDay},
		{Player: planner.RosterPlayer{YahooPlayerID: 301, Name: "Free Center", EligiblePositions: []string{"C"},
			Availability: planner.AvailableDayToDay, NHLTeamID: 30}, AvailableFrom: claimDay},
		{Player: planner.RosterPlayer{YahooPlayerID: 302, Name: "Free Goalie", EligiblePositions: []string{"G"},
			Availability: planner.AvailableHealthy}, AvailableFrom: claimDay},
	}, in.Replacements, "the pool without the players on a roster on the league's latest roster day")
	var gameIDs []int64
	for _, g := range in.Games {
		gameIDs = append(gameIDs, g.ID)
	}
	assert.Equal(t, []int64{1, 2}, gameIDs, "horizon games of the rostered and replacement clubs only")

	s, err := Build(loaded.Constraints, loaded.Rules, in)
	require.NoError(t, err)
	assert.Equal(t, StatusLegal, s.Status, "%v %v", s.Infeasible, s.Unknown)
}

func TestLoadNeedsImportedRules(t *testing.T) {
	pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "yahoo_league_players", "games", "players")
	q := sqlcdb.New(pool)

	_, err := Load(context.Background(), q, Request{Season: 2026, LeagueID: loadLeagueID, From: day(12, 7), To: day(12, 13), Now: morning,
		Teams: [2]TeamRequest{{TeamID: teamA}, {TeamID: teamB}}})

	require.ErrorIs(t, err, draft.ErrNoRules)
}

func TestLoadNeedsBothTeamsRosters(t *testing.T) {
	pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "yahoo_league_players", "games", "players")
	q := sqlcdb.New(pool)
	seedLeague(t, pool, q)

	_, err := Load(context.Background(), q, Request{Season: 2026, LeagueID: loadLeagueID, From: day(12, 7), To: day(12, 13), Now: morning,
		Teams: [2]TeamRequest{{TeamID: teamA}, {TeamID: 30}}})

	require.ErrorIs(t, err, planner.ErrNoRoster)
}

func utcDays(days [2]time.Time) [2]time.Time {
	return [2]time.Time{days[0].UTC(), days[1].UTC()}
}

// fakeSchedules serves the listed clubs' schedules; any other club has none.
type fakeSchedules map[string]planner.ClubSchedule

func (f fakeSchedules) ClubSchedule(_ context.Context, _ int, abbrev string) (planner.ClubSchedule, error) {
	if schedule, ok := f[abbrev]; ok {
		return schedule, nil
	}
	return planner.ClubSchedule{}, planner.ErrNoSchedule
}

func seedLoadSeasonTeams(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `INSERT INTO seasons (id, standings_start, standings_end) VALUES (20262027, '2026-10-07', '2027-04-15')
		ON CONFLICT (id) DO NOTHING`)
	exec(t, pool, `INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev) VALUES
		(20262027, 10, 'Ten', 'TEN', 'D', 'D'), (20262027, 20, 'Twenty', 'TWE', 'D', 'D'), (20262027, 30, 'Thirty', 'THI', 'D', 'D')`)
}

func scheduledGame(id int64, date time.Time, home, away int64) planner.ScheduledGame {
	return planner.ScheduledGame{ID: id, HomeTeamID: home, AwayTeamID: away, Date: date,
		Start: date.Add(24 * time.Hour), Playable: true}
}

func TestLoadReadsTheCachedSchedulesPastTheImportedDays(t *testing.T) {
	fetched := day(12, 6)
	schedules := fakeSchedules{
		"TEN": {FetchedAt: fetched, Games: []planner.ScheduledGame{scheduledGame(1, day(12, 8), 10, 20), scheduledGame(9, day(12, 12), 10, 30),
			scheduledGame(90, time.Date(2027, time.April, 14, 0, 0, 0, 0, time.UTC), 10, 30)}},
		"TWE": {FetchedAt: fetched, Games: []planner.ScheduledGame{scheduledGame(1, day(12, 8), 10, 20),
			scheduledGame(91, time.Date(2027, time.April, 12, 0, 0, 0, 0, time.UTC), 20, 30)}},
		"THI": {FetchedAt: fetched, Games: []planner.ScheduledGame{scheduledGame(9, day(12, 12), 10, 30),
			scheduledGame(90, time.Date(2027, time.April, 14, 0, 0, 0, 0, time.UTC), 10, 30)}},
	}
	tests := []struct {
		name      string
		schedules fakeSchedules
		games     []int64
		through   time.Time
		missing   []int64
	}{
		{"every club's schedule read", schedules, []int64{1, 2, 9},
			time.Date(2027, time.April, 12, 0, 0, 0, 0, time.UTC), nil},
		{"a club without a schedule keeps the imported end", fakeSchedules{"TEN": schedules["TEN"], "TWE": schedules["TWE"]},
			[]int64{1, 2, 9}, day(12, 20), []int64{30}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "yahoo_league_players", "games", "players", "season_teams", "seasons")
			q := sqlcdb.New(pool)
			seedLeague(t, pool, q)
			seedLoadSeasonTeams(t, pool)

			loaded, err := Load(context.Background(), q, Request{
				Season: 2026, LeagueID: loadLeagueID, From: day(12, 7), To: day(12, 13), Now: morning, Schedules: tt.schedules,
				Teams: [2]TeamRequest{{TeamID: teamA, Sends: []int{101}}, {TeamID: teamB, Sends: []int{201}}},
			})

			require.NoError(t, err)
			var gameIDs []int64
			for _, g := range loaded.Input.Games {
				gameIDs = append(gameIDs, g.ID)
			}
			assert.Equal(t, tt.games, gameIDs)
			assert.Equal(t, tt.through, loaded.Input.ScheduledThrough.UTC())
			assert.Equal(t, tt.missing, loaded.Schedule.MissingClubs)
			assert.Equal(t, day(12, 6), loaded.ReplacementRosterDate.UTC())
		})
	}
}
