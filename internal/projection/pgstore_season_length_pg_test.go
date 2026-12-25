package projection

// PostgreSQL-backed tests of nhl-baseline-v8's season lengths: history
// seasons from the games table up to the cutoff, the target season from the
// games table once a later season exists, else from a ScheduleSource. Skips
// unless PUCKDB_TEST_PG_URL names a test database (see CLAUDE.md
// "Database-backed tests"). Fixtures use seasons and IDs no other test
// touches; the newest fixture season must stay the newest in the table.

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/stretchr/testify/require"
)

const (
	lengthPGEarlySeason  = 20972098
	lengthPGPriorSeason  = 20982099
	lengthPGDoneSeason   = 20992100
	lengthPGNewestSeason = 21002101
	lengthPGFirstGame    = 3_900_900_000
	lengthPGClubA        = 9_501
	lengthPGClubB        = 9_502
	lengthPGClubC        = 9_503
)

// lengthPGCutoff is after every history game but the one dated 2099-05-01.
var lengthPGCutoff = time.Date(2099, time.April, 30, 0, 0, 0, 0, time.UTC)

// lengthPGGames: 2097-98 has three clubs playing three regular-season games
// (6 club games / 3 clubs = 2) plus a playoff game; 2098-99 has two clubs,
// two games on or before the cutoff (one still LIVE) and one after it; the
// completed 2099-00 has three games between two clubs, all after the cutoff;
// the newest 2100-01 has one imported game, so its length must come from the
// club schedules, not from a partial count of the games table.
var lengthPGGames = []struct {
	season     int
	kind, date string
	state      string
	home, away int64
}{
	{season: lengthPGEarlySeason, kind: "regular_season", date: "2097-11-01", state: "FINAL", home: lengthPGClubA, away: lengthPGClubB},
	{season: lengthPGEarlySeason, kind: "regular_season", date: "2097-11-02", state: "FINAL", home: lengthPGClubB, away: lengthPGClubC},
	{season: lengthPGEarlySeason, kind: "regular_season", date: "2097-11-03", state: "OFF", home: lengthPGClubC, away: lengthPGClubA},
	{season: lengthPGEarlySeason, kind: "playoffs", date: "2098-04-20", state: "FINAL", home: lengthPGClubA, away: lengthPGClubB},
	{season: lengthPGPriorSeason, kind: "regular_season", date: "2098-11-01", state: "FINAL", home: lengthPGClubA, away: lengthPGClubB},
	{season: lengthPGPriorSeason, kind: "regular_season", date: "2099-04-30", state: "LIVE", home: lengthPGClubB, away: lengthPGClubA},
	{season: lengthPGPriorSeason, kind: "regular_season", date: "2099-05-01", state: "FINAL", home: lengthPGClubA, away: lengthPGClubB},
	{season: lengthPGDoneSeason, kind: "regular_season", date: "2099-11-01", state: "FINAL", home: lengthPGClubA, away: lengthPGClubB},
	{season: lengthPGDoneSeason, kind: "regular_season", date: "2099-11-02", state: "FINAL", home: lengthPGClubB, away: lengthPGClubA},
	{season: lengthPGDoneSeason, kind: "regular_season", date: "2099-11-03", state: "FINAL", home: lengthPGClubA, away: lengthPGClubB},
	{season: lengthPGNewestSeason, kind: "regular_season", date: "2100-10-06", state: "FINAL", home: lengthPGClubA, away: lengthPGClubB},
}

func seedSeasonLengths(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	lastGame := lengthPGFirstGame + len(lengthPGGames) - 1
	t.Cleanup(func() {
		execAll(t, pool,
			fmt.Sprintf(`DELETE FROM games WHERE id BETWEEN %d AND %d`, lengthPGFirstGame, lastGame),
			fmt.Sprintf(`DELETE FROM season_teams WHERE season = %d`, lengthPGNewestSeason),
			fmt.Sprintf(`DELETE FROM seasons WHERE id IN (%d, %d)`, lengthPGDoneSeason, lengthPGNewestSeason))
	})
	statements := []string{
		fmt.Sprintf(`INSERT INTO seasons (id, standings_start, standings_end) VALUES
			(%d, '2099-10-01', '2100-04-15'), (%d, '2100-10-05', '2101-04-15')`, lengthPGDoneSeason, lengthPGNewestSeason),
		fmt.Sprintf(`INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev) VALUES
			(%d, %d, 'Club A', 'LNA', 'Atlantic', 'A'), (%d, %d, 'Club B', 'LNB', 'Atlantic', 'A')`,
			lengthPGNewestSeason, lengthPGClubA, lengthPGNewestSeason, lengthPGClubB),
		// An international team of the season has no NHL schedule.
		fmt.Sprintf(`INSERT INTO season_teams (season, team_id, full_name, abbrev, team_kind) VALUES
			(%d, %d, 'National', 'LNN', 'international')`, lengthPGNewestSeason, lengthPGClubC),
	}
	for i, game := range lengthPGGames {
		statements = append(statements, fmt.Sprintf(`INSERT INTO games (id, season, game_type, game_date, home_team_id, away_team_id, game_state)
			VALUES (%d, %d, '%s', DATE '%s', %d, %d, '%s')`,
			lengthPGFirstGame+i, game.season, game.kind, game.date, game.home, game.away, game.state))
	}
	execAll(t, pool, statements...)
}

// fakeSchedules answers ScheduledGames from a map; a club it lacks has no
// schedule, and failing makes every call fail.
type fakeSchedules struct {
	games   map[string]int
	failing error
	asked   []int
}

func (f *fakeSchedules) ScheduledGames(_ context.Context, startYear int, teamAbbrev string) (int, bool, error) {
	f.asked = append(f.asked, startYear)
	if f.failing != nil {
		return 0, false, f.failing
	}
	games, ok := f.games[teamAbbrev]
	return games, ok, nil
}

func TestLoadSeasonLengths(t *testing.T) {
	pool := pgtest.Open(t)
	seedSeasonLengths(t, pool)
	ctx := context.Background()
	cfg := versionConfig(SeasonLengthModelVersion)
	cutoff := dateValue(lengthPGCutoff)
	history := []SeasonLength{
		{Season: lengthPGEarlySeason, ClubGames: 2},
		{Season: lengthPGPriorSeason, ClubGames: 2},
	}

	t.Run("completed target season from the games table", func(t *testing.T) {
		store := NewPGStore(pool)
		store.Schedules = &fakeSchedules{failing: errors.New("never asked")}
		lengths, err := store.loadSeasonLengths(ctx, cfg, lengthPGDoneSeason, cutoff)
		require.NoError(t, err)
		require.Equal(t, append(history, SeasonLength{Season: lengthPGDoneSeason, ClubGames: 3}), lengths)
	})

	t.Run("newest season from the club schedules", func(t *testing.T) {
		store := NewPGStore(pool)
		schedules := &fakeSchedules{games: map[string]int{"LNA": 84, "LNB": 83}}
		store.Schedules = schedules
		lengths, err := store.loadSeasonLengths(ctx, cfg, lengthPGNewestSeason, cutoff)
		require.NoError(t, err)
		require.Equal(t, append(history, SeasonLength{Season: lengthPGNewestSeason, ClubGames: 83.5}), lengths,
			"2099-00 has no game on or before the cutoff; 2100-01's imported game is not its length")
		require.Equal(t, []int{2100, 2100}, schedules.asked, "start year, NHL clubs only")
	})

	t.Run("newest season unknown without schedules", func(t *testing.T) {
		lengths, err := NewPGStore(pool).loadSeasonLengths(ctx, cfg, lengthPGNewestSeason, dateValue(lengthPGCutoff.AddDate(1, 0, 0)))
		require.NoError(t, err)
		require.Equal(t, []SeasonLength{
			{Season: lengthPGEarlySeason, ClubGames: 2},
			{Season: lengthPGPriorSeason, ClubGames: 3},
			{Season: lengthPGDoneSeason, ClubGames: 3},
		}, lengths, "a later cutoff counts the 2099-05-01 game; no target length")
	})

	t.Run("newest season unknown when a club has no schedule", func(t *testing.T) {
		store := NewPGStore(pool)
		store.Schedules = &fakeSchedules{games: map[string]int{"LNA": 84}}
		lengths, err := store.loadSeasonLengths(ctx, cfg, lengthPGNewestSeason, cutoff)
		require.NoError(t, err)
		require.NotContains(t, seasonsOf(lengths), lengthPGNewestSeason)
	})

	t.Run("newest season unknown when a schedule has no games", func(t *testing.T) {
		store := NewPGStore(pool)
		store.Schedules = &fakeSchedules{games: map[string]int{"LNA": 84, "LNB": 0}}
		lengths, err := store.loadSeasonLengths(ctx, cfg, lengthPGNewestSeason, cutoff)
		require.NoError(t, err)
		require.NotContains(t, seasonsOf(lengths), lengthPGNewestSeason)
	})

	t.Run("schedule failure", func(t *testing.T) {
		store := NewPGStore(pool)
		failure := errors.New("disk on fire")
		store.Schedules = &fakeSchedules{failing: failure}
		_, err := store.loadSeasonLengths(ctx, cfg, lengthPGNewestSeason, cutoff)
		require.ErrorIs(t, err, failure)
		require.EqualError(t, err, "count season 21002101 games of LNA: disk on fire")
	})

	t.Run("earlier versions load none", func(t *testing.T) {
		lengths, err := NewPGStore(pool).loadSeasonLengths(ctx, versionConfig(GoalieShareModelVersion), lengthPGDoneSeason, cutoff)
		require.NoError(t, err)
		require.Nil(t, lengths)
	})

	t.Run("LoadInput carries them", func(t *testing.T) {
		store := NewPGStore(pool)
		store.Schedules = &fakeSchedules{games: map[string]int{"LNA": 84, "LNB": 84}}
		input, err := store.LoadInput(ctx, cfg, lengthPGNewestSeason, time.Date(2100, time.September, 1, 0, 0, 0, 0, time.UTC))
		require.NoError(t, err)
		require.Contains(t, input.SeasonLengths, SeasonLength{Season: lengthPGNewestSeason, ClubGames: 84})
		require.Contains(t, input.SeasonLengths, SeasonLength{Season: lengthPGDoneSeason, ClubGames: 3})
	})

	t.Run("LoadEvaluationInput carries them", func(t *testing.T) {
		input, err := NewPGStore(pool).LoadEvaluationInput(ctx, cfg, lengthPGDoneSeason,
			time.Date(2099, time.September, 1, 0, 0, 0, 0, time.UTC), time.Date(2100, time.May, 1, 0, 0, 0, 0, time.UTC))
		require.NoError(t, err)
		require.Equal(t, []SeasonLength{
			{Season: lengthPGEarlySeason, ClubGames: 2},
			{Season: lengthPGPriorSeason, ClubGames: 3},
			{Season: lengthPGDoneSeason, ClubGames: 3},
		}, input.SeasonLengths)
	})
}

func seasonsOf(lengths []SeasonLength) []int {
	seasons := make([]int, 0, len(lengths))
	for _, length := range lengths {
		seasons = append(seasons, length.Season)
	}
	return seasons
}
