package planner

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
)

const (
	loadLeagueID = 1001
	loadTeamID   = 3
	loadTeamKey  = testLeagueKey + ".t.3"
	loadMoves    = 12
)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func seedRules(t *testing.T, q *sqlcdb.Queries) {
	t.Helper()
	snapshot := testSnapshot()
	data, err := json.Marshal(snapshot.Rules)
	require.NoError(t, err)
	_, err = q.UpsertYahooLeagueRuleSnapshot(context.Background(), sqlcdb.UpsertYahooLeagueRuleSnapshotParams{
		Season: 2026, LeagueID: loadLeagueID, LeagueKey: testLeagueKey, GameKey: pgtype.Int4{Int32: 465, Valid: true},
		Source: string(draft.SourceYahooAPI), SourceSeason: 2026, SourceLeagueKey: testLeagueKey,
		FetchedAt: pgtype.Timestamptz{Time: day(12, 1), Valid: true}, RulesHash: "seeded-hash", Rules: data,
	})
	require.NoError(t, err)
}

func seedTeamWeek(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `INSERT INTO yahoo_leagues (id, league_key, name, season) VALUES ($1, $2, 'Planner League', 2026)`, loadLeagueID, testLeagueKey)
	exec(t, pool, `INSERT INTO yahoo_teams (league_id, id, team_key, name, number_of_moves) VALUES ($1, $2, $3, 'Mine', $4), ($1, 4, $5, 'Other', 0)`,
		loadLeagueID, loadTeamID, loadTeamKey, loadMoves, testLeagueKey+".t.4")
	roster := `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, selected_position, player_status, eligible_positions)
VALUES ($1, $2, $3, $4, $5, $6, $7)`
	for _, row := range []struct {
		date     time.Time
		player   int
		slot     string
		status   *string
		eligible []string
	}{
		{day(12, 5), 101, "C", nil, []string{"C"}},
		{day(12, 5), 102, "BN", ptr("DTD"), []string{"LW", "RW"}},
		{day(12, 5), 103, "IR", ptr("IR"), []string{"D", "IR"}},
		{day(12, 5), 104, "BN", nil, nil},
		{day(12, 8), 101, "BN", nil, []string{"C"}}, // after From: never read
	} {
		exec(t, pool, roster, loadLeagueID, loadTeamID, row.date, row.player, row.slot, row.status, row.eligible)
	}
	exec(t, pool, `INSERT INTO players (id, first_name, last_name, yahoo_id, team_id) VALUES
		(8001, 'A', 'One', 101, 10), (8002, 'B', 'Two', 102, 20), (8003, 'C', 'Three', 103, NULL)`)
	exec(t, pool, `INSERT INTO games (id, season, game_type, game_date, start_time_utc, game_schedule_state, home_team_id, away_team_id) VALUES
		(1, 20262027, 'regular_season', '2026-12-07', '2026-12-08T03:00:00Z', 'OK', 10, 30),
		(2, 20262027, 'regular_season', '2026-12-08', NULL, 'PPD', 40, 20),
		(3, 20262027, 'regular_season', '2026-12-07', '2026-12-08T00:00:00Z', 'OK', 30, 40),
		(4, 20262027, 'regular_season', '2026-12-15', '2026-12-16T00:00:00Z', 'OK', 10, 40),
		(5, 20262027, 'preseason', '2026-12-08', '2026-12-09T00:00:00Z', 'OK', 10, 40),
		(6, 20262027, 'regular_season', '2026-12-09', '2026-12-10T00:00:00Z', 'TBD', 20, 30),
		(7, 20262027, 'regular_season', '2026-12-10', '2026-12-11T00:00:00Z', 'COMPLETED', 40, 10)`)
	seedTransactions(t, pool)
}

func seedTransactions(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	weekStartAt := time.Date(2026, 12, 7, 0, 0, 0, 0, dayZone).Unix()
	for _, tx := range []struct {
		key, status, source, destination, destinationKey string
		at                                               int64
	}{
		{"t1", "successful", "freeagents", "team", loadTeamKey, weekStartAt},
		{"t2", "successful", "waivers", "team", loadTeamKey, weekStartAt - 1},
		{"t3", "successful", "team", "waivers", "", weekStartAt + 1},
		{"t4", "successful", "freeagents", "team", testLeagueKey + ".t.4", weekStartAt + 1},
		{"t5", "failed", "waivers", "team", loadTeamKey, weekStartAt + 1},
		{"t6", "successful", "waivers", "team", loadTeamKey, weekStartAt + 1},
	} {
		exec(t, pool, `INSERT INTO yahoo_transactions (league_id, transaction_key, type, timestamp, status) VALUES ($1, $2, 'add', $3, $4)`,
			loadLeagueID, tx.key, tx.at, tx.status)
		exec(t, pool, `INSERT INTO yahoo_transaction_players (league_id, transaction_key, player_id, type, source_type, destination_type, destination_team_key)
VALUES ($1, $2, 200, 'add', $3, $4, $5)`, loadLeagueID, tx.key, tx.source, tx.destination, tx.destinationKey)
	}
}

func openLoadDB(t *testing.T) (*pgxpool.Pool, *sqlcdb.Queries) {
	pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "games", "players", "season_teams")
	return pool, sqlcdb.New(pool)
}

func TestLoadTeamWeekReadsTheTeamsWindow(t *testing.T) {
	pool, q := openLoadDB(t)
	seedRules(t, q)
	seedTeamWeek(t, pool)
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)

	week, err := LoadTeamWeek(context.Background(), q, noSchedules(), TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 13), Now: now,
	})

	require.NoError(t, err)
	require.NoError(t, week.Constraints.Err())
	assert.Equal(t, "seeded-hash", week.Constraints.RulesHash)
	assert.Equal(t, day(12, 5), week.RosterDate)
	assert.Equal(t, StartsInput{From: day(12, 7), To: day(12, 13), Now: now,
		Roster: []RosterPlayer{
			{YahooPlayerID: 101, EligiblePositions: []string{"C"}, Slot: "C", Availability: AvailableHealthy, NHLTeamID: 10},
			{YahooPlayerID: 102, EligiblePositions: []string{"LW", "RW"}, Slot: "BN", Availability: AvailableDayToDay, NHLTeamID: 20},
			{YahooPlayerID: 103, EligiblePositions: []string{"D", "IR"}, Slot: "IR", Availability: AvailableInjuredReserve},
			{YahooPlayerID: 104, Slot: "BN", Availability: AvailableUnknown},
		},
		Games: []Game{
			{ID: 1, HomeTeamID: 10, AwayTeamID: 30, Day: day(12, 7), Start: time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC), Playable: true},
			{ID: 2, HomeTeamID: 40, AwayTeamID: 20, Day: day(12, 8)},
			{ID: 6, HomeTeamID: 20, AwayTeamID: 30, Day: day(12, 9), Start: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), Playable: true},
			{ID: 7, HomeTeamID: 40, AwayTeamID: 10, Day: day(12, 10), Start: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), Playable: true},
		},
	}, normalizeTimes(week.Input))
	assert.Equal(t, day(12, 7), week.WeekStart)
	assert.Equal(t, loadMoves, week.SeasonAdds)
	assert.Equal(t, 2, week.WeekAdds, "a free-agent and a waiver add since Monday")
	assert.Equal(t, AddBudget{Remaining: 2, Limited: true}, week.Budget)

	report, err := AvailableStarts(week.Constraints, week.Input)
	require.NoError(t, err)
	assert.Equal(t, 3, report.Current.Starts)
	assert.Equal(t, []int{103, 104}, report.Unscheduled)
}

func TestLoadTeamWeekNeedsARosterByTheFirstDay(t *testing.T) {
	pool, q := openLoadDB(t)
	seedRules(t, q)
	seedTeamWeek(t, pool)

	_, err := LoadTeamWeek(context.Background(), q, noSchedules(), TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 4), To: day(12, 6), Now: day(12, 4),
	})

	require.ErrorIs(t, err, ErrNoRoster)
	assert.Equal(t, "league 1001 team 3 on or before 2026-12-04: no imported roster", err.Error())
}

func TestLoadTeamWeekNeedsImportedRules(t *testing.T) {
	pool, q := openLoadDB(t)
	seedTeamWeek(t, pool)

	_, err := LoadTeamWeek(context.Background(), q, noSchedules(), TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 13), Now: day(12, 7),
	})

	require.ErrorIs(t, err, draft.ErrNoRules)
}

// seedSeasonTeams gives club 10 (TOR) and club 20 (MTL) their abbreviations;
// club 40 has no season_teams row. Both rows are deleted at cleanup: other
// packages delete seasons, which season_teams rows would block.
func seedSeasonTeams(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM season_teams WHERE season = 20262027`)
		exec(t, pool, `DELETE FROM seasons WHERE id = 20262027`)
	})
	exec(t, pool, `INSERT INTO seasons (id, standings_start, standings_end) VALUES (20262027, '2026-10-07', '2027-04-15')
		ON CONFLICT (id) DO NOTHING`)
	exec(t, pool, `INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev) VALUES
		(20262027, 10, 'Toronto', 'TOR', 'Atlantic', 'A'), (20262027, 20, 'Montreal', 'MTL', 'Atlantic', 'A')`)
}

func TestLoadTeamWeekReadsScheduledGamesPastTheLastImportedDay(t *testing.T) {
	pool, q := openLoadDB(t)
	seedRules(t, q)
	seedTeamWeek(t, pool)
	seedSeasonTeams(t, pool)
	fetchedAt := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	storage := store.NewMemStorage()
	completed := regularGame(7, "2026-12-10", "2026-12-11T00:00:00Z", 40, 10)
	completed.GameState = "OFF"
	postponed := regularGame(21, "2026-12-13", "2026-12-14T00:00:00Z", 10, 40)
	postponed.GameScheduleState = "PPD"
	writeSchedule(t, storage, clubTOR, fetchedAt,
		regularGame(1, "2026-12-07", "2026-12-08T03:00:00Z", 10, 30),
		regularGame(4, "2026-12-15", "2026-12-16T00:00:00Z", 10, 40),
		completed,
		regularGame(20, "2026-12-12", "2026-12-13T00:00:00Z", 30, 10),
		postponed)
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)

	week, err := LoadTeamWeek(context.Background(), q, CachedSchedules{Storage: storage}, TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 13), Now: now,
	})

	require.NoError(t, err)
	assert.Equal(t, []Game{
		{ID: 1, HomeTeamID: 10, AwayTeamID: 30, Day: day(12, 7), Start: time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC), Playable: true},
		{ID: 2, HomeTeamID: 40, AwayTeamID: 20, Day: day(12, 8)},
		{ID: 6, HomeTeamID: 20, AwayTeamID: 30, Day: day(12, 9), Start: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), Playable: true},
		{ID: 7, HomeTeamID: 40, AwayTeamID: 10, Day: day(12, 10), Start: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), Playable: true},
		{ID: 20, HomeTeamID: 30, AwayTeamID: 10, Day: day(12, 12), Start: time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC), Playable: true},
		{ID: 21, HomeTeamID: 10, AwayTeamID: 40, Day: day(12, 13), Start: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)},
	}, normalizeTimes(week.Input).Games)
	assert.Equal(t, []int64{20}, week.Schedule.MissingClubs, "MTL has no cached schedule")
	assert.Equal(t, fetchedAt, week.Schedule.FetchedAt.UTC())
	assert.Equal(t, day(12, 15), week.Schedule.Through.UTC(), "TOR's last listed game, past the window")
}

func TestLoadTeamWeekReportsTheOldestScheduleFetchTime(t *testing.T) {
	older := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name                   string
		torFetched, mtlFetched time.Time
		mtlDate, mtlStart      string
		through                time.Time
	}{
		{"first club older", older, newer, "2026-12-09", "2026-12-10T00:00:00Z", day(12, 7)},
		{"second club older", newer, older, "2026-12-06", "2026-12-07T00:00:00Z", day(12, 6)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool, q := openLoadDB(t)
			seedRules(t, q)
			seedTeamWeek(t, pool)
			seedSeasonTeams(t, pool)
			storage := store.NewMemStorage()
			writeSchedule(t, storage, clubTOR, tt.torFetched, regularGame(1, "2026-12-07", "2026-12-08T03:00:00Z", 10, 30))
			writeSchedule(t, storage, clubMTL, tt.mtlFetched, regularGame(6, tt.mtlDate, tt.mtlStart, 20, 30))

			week, err := LoadTeamWeek(context.Background(), q, CachedSchedules{Storage: storage}, TeamWeekRequest{
				Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 13), Now: day(12, 7),
			})

			require.NoError(t, err)
			assert.Empty(t, week.Schedule.MissingClubs)
			assert.Equal(t, older, week.Schedule.FetchedAt.UTC())
			assert.Equal(t, tt.through, week.Schedule.Through.UTC(), "the earliest last game of the schedules read")
		})
	}
}

func TestLoadTeamWeekCountsAScheduleListingNoGameAsMissing(t *testing.T) {
	pool, q := openLoadDB(t)
	seedRules(t, q)
	seedTeamWeek(t, pool)
	seedSeasonTeams(t, pool)
	storage := store.NewMemStorage()
	torFetched := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	writeSchedule(t, storage, clubTOR, torFetched, regularGame(4, "2026-12-15", "2026-12-16T00:00:00Z", 10, 40))
	writeSchedule(t, storage, clubMTL, time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), []scheduleGame{}...)

	week, err := LoadTeamWeek(context.Background(), q, CachedSchedules{Storage: storage}, TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 13), Now: day(12, 7),
	})

	require.NoError(t, err)
	assert.Equal(t, ScheduleCoverage{MissingClubs: []int64{20}, FetchedAt: torFetched, Through: day(12, 15)},
		normalizeCoverage(week.Schedule), "MTL's empty schedule neither covers a day nor counts as read")
}

func normalizeCoverage(c ScheduleCoverage) ScheduleCoverage {
	c.FetchedAt, c.Through = c.FetchedAt.UTC(), c.Through.UTC()
	return c
}

func TestLoadTeamWeekReportsClubsWithoutASeasonTeam(t *testing.T) {
	pool, q := openLoadDB(t)
	seedRules(t, q)
	seedTeamWeek(t, pool)

	week, err := LoadTeamWeek(context.Background(), q, noSchedules(), TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 13), Now: day(12, 7),
	})

	require.NoError(t, err)
	assert.Equal(t, ScheduleCoverage{MissingClubs: []int64{10, 20}}, week.Schedule)
}

func TestLoadTeamWeekFailsOnAnUnreadableSchedule(t *testing.T) {
	pool, q := openLoadDB(t)
	seedRules(t, q)
	seedTeamWeek(t, pool)
	seedSeasonTeams(t, pool)
	storage := store.NewMemStorage()
	storage.SetFile(schedulePath(scheduleSeason, clubTOR), []byte("{"))

	_, err := LoadTeamWeek(context.Background(), q, CachedSchedules{Storage: storage}, TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 13), Now: day(12, 7),
	})

	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoSchedule)
	assert.Equal(t, "parse club schedule TOR 2026: unexpected end of JSON input", err.Error())
}

// normalizeTimes puts the loaded instants in UTC so they compare with ==.
func normalizeTimes(in StartsInput) StartsInput {
	for i := range in.Games {
		in.Games[i].Day = in.Games[i].Day.UTC()
		if !in.Games[i].Start.IsZero() {
			in.Games[i].Start = in.Games[i].Start.UTC()
		}
	}
	return in
}

func TestLoadTeamWeekLoadsTheExtraClubsGames(t *testing.T) {
	pool, q := openLoadDB(t)
	seedRules(t, q)
	seedTeamWeek(t, pool)

	week, err := LoadTeamWeek(context.Background(), q, noSchedules(), TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 7), Now: day(12, 7),
		ExtraClubs: []int64{30, 40, 10, 0},
	})

	require.NoError(t, err)
	var ids []int64
	for _, game := range week.Input.Games {
		ids = append(ids, game.ID)
	}
	assert.Equal(t, []int64{1, 3}, ids, "game 3 involves only the extra clubs 30 and 40")
	assert.Equal(t, []int64{10, 20, 30, 40}, week.Schedule.MissingClubs)
}

func TestLoadTeamWeekReadsAnExtraClubsCachedSchedule(t *testing.T) {
	pool, q := openLoadDB(t)
	seedRules(t, q)
	seedTeamWeek(t, pool)
	seedSeasonTeams(t, pool)
	exec(t, pool, `INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev) VALUES
		(20262027, 30, 'Boston', 'BOS', 'Atlantic', 'A')`)
	fetchedAt := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	storage := store.NewMemStorage()
	writeSchedule(t, storage, "BOS", fetchedAt, regularGame(50, "2026-12-07", "2026-12-08T01:00:00Z", 30, 40))

	week, err := LoadTeamWeek(context.Background(), q, CachedSchedules{Storage: storage}, TeamWeekRequest{
		Season: 2026, LeagueID: loadLeagueID, TeamID: loadTeamID, From: day(12, 7), To: day(12, 7), Now: day(12, 7),
		ExtraClubs: []int64{30},
	})

	require.NoError(t, err)
	var ids []int64
	for _, game := range week.Input.Games {
		ids = append(ids, game.ID)
	}
	assert.Equal(t, []int64{1, 3, 50}, ids, "game 50 of the extra club 30 is only in its cached schedule")
	assert.Equal(t, []int64{10, 20}, week.Schedule.MissingClubs, "the extra club 30 has its schedule")
	assert.Equal(t, fetchedAt, week.Schedule.FetchedAt.UTC())
}
