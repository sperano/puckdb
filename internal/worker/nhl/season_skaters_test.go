package nhl

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
)

// seedSchedule caches a day's schedule of final regular-season games.
func seedSchedule(t *testing.T, mem *store.MemStorage, day time.Time, games ...nhlapi.GameID) {
	t.Helper()
	schedule := &nhlapi.DailySchedule{}
	for _, id := range games {
		schedule.Games = append(schedule.Games, nhlapi.ScheduleGame{ID: id, GameType: nhlapi.GameTypeRegularSeason, GameState: nhlapi.GameStateOff})
	}
	require.NoError(t, resource.WriteParsed(context.Background(), mem, resource.DailySchedule{Date: day}, schedule))
}

// seedTeams caches a boxscore with the given home and away player stats.
func seedTeams(t *testing.T, mem *store.MemStorage, res resource.Boxscore, home, away nhlapi.TeamPlayerStats) {
	t.Helper()
	data, err := json.Marshal(struct {
		PlayerByGameStats nhlapi.PlayerByGameStats `json:"playerByGameStats"`
	}{nhlapi.PlayerByGameStats{HomeTeam: home, AwayTeam: away}})
	require.NoError(t, err)
	require.NoError(t, mem.Write(context.Background(), res.Path(), data))
}

func skater(id int64) nhlapi.SkaterStats { return nhlapi.SkaterStats{PlayerID: nhlapi.PlayerID(id)} }

func collectSkaters(t *testing.T, mem *store.MemStorage, first, last time.Time) SeasonSkaterManifest {
	t.Helper()
	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestActivityEnvironment()
	act := &ImportActivities{Storage: mem, GobCache: cache.NewGobCache(nil)}
	env.RegisterActivity(act.CollectSeasonSkaters)
	future, err := env.ExecuteActivity(act.CollectSeasonSkaters, CollectSeasonSkatersInput{
		Season: nhlapi.SeasonInfo{
			ID:             nhlapi.NewSeason(2023),
			StandingsStart: nhlapi.DateFromTime(first),
			StandingsEnd:   nhlapi.DateFromTime(last),
		},
		EndDate: last,
	})
	require.NoError(t, err)
	var manifest SeasonSkaterManifest
	require.NoError(t, future.Get(&manifest))
	return manifest
}

// TestCollectSeasonSkatersListsEachSkaterOnce scans boxscores that repeat
// skaters across games, teams and positions and list goalies, next to an
// unreadable schedule, a missing and an unreadable boxscore: each skater is
// listed once, in order, goalies are not, and every skipped file is counted.
func TestCollectSeasonSkatersListsEachSkaterOnce(t *testing.T) {
	mem := store.NewMemStorage()
	day1 := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	day3 := day2.AddDate(0, 0, 1)
	game1, game2 := nhlapi.GameID(2023020001), nhlapi.GameID(2023020002)
	missing, corrupt := nhlapi.GameID(2023020003), nhlapi.GameID(2023020004)

	seedSchedule(t, mem, day1, game1)
	seedSchedule(t, mem, day2, game2, missing, corrupt)
	require.NoError(t, mem.Write(context.Background(), resource.DailySchedule{Date: day3}.Path(), []byte("{not json")))
	seedTeams(t, mem, resource.Boxscore{Date: day1, GameID: game1},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(30), skater(10)}, Defense: []nhlapi.SkaterStats{skater(20)},
			Goalies: []nhlapi.GoalieStats{{PlayerID: 90}}},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(10)}})
	seedTeams(t, mem, resource.Boxscore{Date: day2, GameID: game2},
		nhlapi.TeamPlayerStats{Defense: []nhlapi.SkaterStats{skater(30), skater(40)}, Goalies: []nhlapi.GoalieStats{{PlayerID: 91}}},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(20)}})
	require.NoError(t, mem.Write(context.Background(), resource.Boxscore{Date: day2, GameID: corrupt}.Path(), []byte("{not json")))

	manifest := collectSkaters(t, mem, day1, day3)

	assert.Equal(t, SeasonSkaterManifest{
		PlayerIDs:           []int64{10, 20, 30, 40},
		UnreadableSchedules: 1,
		MissingBoxscores:    1,
		UnreadableBoxscores: 1,
	}, manifest)
	assert.True(t, manifest.Incomplete())
}

func TestCollectSeasonSkatersCompleteCache(t *testing.T) {
	mem := store.NewMemStorage()
	day := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	game := nhlapi.GameID(2023020001)
	seedSchedule(t, mem, day, game)
	seedTeams(t, mem, resource.Boxscore{Date: day, GameID: game},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(10)}}, nhlapi.TeamPlayerStats{})

	manifest := collectSkaters(t, mem, day, day.AddDate(0, 0, 1))

	assert.Equal(t, []int64{10}, manifest.PlayerIDs)
	assert.False(t, manifest.Incomplete())
}

// testPlayoffSeason is the season collectSkaters scans.
const testPlayoffSeason = 2023

// seedPlayoffClubSchedule caches a team's club schedule of testPlayoffSeason.
func seedPlayoffClubSchedule(t *testing.T, mem *store.MemStorage, team string, games ...nhlapi.ScheduleGame) {
	t.Helper()
	require.NoError(t, resource.WriteParsed(context.Background(), mem,
		resource.ClubScheduleSeason{Season: nhlapi.NewSeason(testPlayoffSeason), TeamAbbrev: team},
		&nhlapi.TeamScheduleResponse{Games: games}))
}

// TestCollectSeasonSkatersListsPlayoffSkaters: the playoff skaters come from
// the final playoff games of the club schedules (a game listed by both
// teams scanned once, so its missing boxscore is counted once; a
// regular-season or unfinished playoff game not at all), each listed once,
// in order, goalies not; a final playoff game without a cached boxscore is
// counted.
func TestCollectSeasonSkatersListsPlayoffSkaters(t *testing.T) {
	mem := store.NewMemStorage()
	day := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	regular := nhlapi.GameID(2023020001)
	seedSchedule(t, mem, day, regular)
	seedTeams(t, mem, resource.Boxscore{Date: day, GameID: regular},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(10), skater(20)}}, nhlapi.TeamPlayerStats{})

	const round1, round2, missing, sharedMissing, future = 2023030111, 2023030121, 2023030112, 2023030114, 2023030113
	seedPlayoffClubSchedule(t, mem, "TOR",
		scheduleGame(2023020002, nhlapi.GameTypeRegularSeason, nhlapi.GameStateOff, "TOR", "BOS", "2024-01-16"),
		scheduleGame(round1, nhlapi.GameTypePlayoffs, nhlapi.GameStateOff, "TOR", "BOS", "2024-04-20"),
		scheduleGame(missing, nhlapi.GameTypePlayoffs, nhlapi.GameStateOff, "BOS", "TOR", "2024-04-22"),
		scheduleGame(sharedMissing, nhlapi.GameTypePlayoffs, nhlapi.GameStateOff, "TOR", "BOS", "2024-04-23"),
		scheduleGame(future, nhlapi.GameTypePlayoffs, nhlapi.GameStateFuture, "TOR", "BOS", "2024-04-24"))
	seedPlayoffClubSchedule(t, mem, "BOS",
		scheduleGame(round1, nhlapi.GameTypePlayoffs, nhlapi.GameStateOff, "TOR", "BOS", "2024-04-20"),
		scheduleGame(sharedMissing, nhlapi.GameTypePlayoffs, nhlapi.GameStateOff, "TOR", "BOS", "2024-04-23"),
		scheduleGame(round2, nhlapi.GameTypePlayoffs, nhlapi.GameStateFinal, "BOS", "FLA", "2024-05-06"))
	seedTeams(t, mem, resource.Boxscore{Date: time.Date(2024, 4, 20, 0, 0, 0, 0, time.UTC), GameID: round1},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(50), skater(20)}, Goalies: []nhlapi.GoalieStats{{PlayerID: 91}}},
		nhlapi.TeamPlayerStats{Defense: []nhlapi.SkaterStats{skater(40)}})
	seedTeams(t, mem, resource.Boxscore{Date: time.Date(2024, 5, 6, 0, 0, 0, 0, time.UTC), GameID: round2},
		nhlapi.TeamPlayerStats{Defense: []nhlapi.SkaterStats{skater(50)}}, nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(60)}})

	manifest := collectSkaters(t, mem, day, day)

	assert.Equal(t, SeasonSkaterManifest{
		PlayerIDs: []int64{10, 20},
		Playoffs:  PlayoffSkaters{PlayerIDs: []int64{20, 40, 50, 60}, MissingBoxscores: 2},
	}, manifest)
	assert.True(t, manifest.Incomplete())
}

// TestCollectSeasonSkatersUnreadableClubSchedule: club schedules that
// cannot be read list no playoff skater and mark the scan incomplete, while
// the regular-season skaters are still listed.
func TestCollectSeasonSkatersUnreadableClubSchedule(t *testing.T) {
	mem := store.NewMemStorage()
	day := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	game := nhlapi.GameID(2023020001)
	seedSchedule(t, mem, day, game)
	seedTeams(t, mem, resource.Boxscore{Date: day, GameID: game},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(10)}}, nhlapi.TeamPlayerStats{})
	require.NoError(t, mem.Write(context.Background(),
		resource.ClubScheduleSeason{Season: nhlapi.NewSeason(testPlayoffSeason), TeamAbbrev: "TOR"}.Path(), []byte("{not json")))

	manifest := collectSkaters(t, mem, day, day)

	assert.Equal(t, SeasonSkaterManifest{
		PlayerIDs: []int64{10},
		Playoffs:  PlayoffSkaters{UnreadableSchedules: true},
	}, manifest)
	assert.True(t, manifest.Incomplete())
}

// TestCollectSeasonSkatersCancelledDuringPlayoffScan: a scan cancelled
// once the regular-season days are done (here: none to scan) returns the
// context's error, not a manifest with a truncated playoff list.
func TestCollectSeasonSkatersCancelledDuringPlayoffScan(t *testing.T) {
	mem := store.NewMemStorage()
	const game = 2023030111
	seedPlayoffClubSchedule(t, mem, "TOR",
		scheduleGame(game, nhlapi.GameTypePlayoffs, nhlapi.GameStateOff, "TOR", "BOS", "2024-04-20"))
	seedTeams(t, mem, resource.Boxscore{Date: time.Date(2024, 4, 20, 0, 0, 0, 0, time.UTC), GameID: game},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(30)}}, nhlapi.TeamPlayerStats{})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestActivityEnvironment()
	env.SetWorkerOptions(worker.Options{BackgroundActivityContext: ctx})
	act := &ImportActivities{Storage: mem, GobCache: cache.NewGobCache(nil)}
	env.RegisterActivity(act.CollectSeasonSkaters)
	start := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)
	_, err := env.ExecuteActivity(act.CollectSeasonSkaters, CollectSeasonSkatersInput{
		Season: nhlapi.SeasonInfo{
			ID:             nhlapi.NewSeason(testPlayoffSeason),
			StandingsStart: nhlapi.DateFromTime(start),
			StandingsEnd:   nhlapi.DateFromTime(start),
		},
		EndDate: start.AddDate(0, 0, -1),
	})

	require.ErrorContains(t, err, context.Canceled.Error())
}

// TestCollectPlayoffSkatersActivity: the fetch's activity lists the same
// playoff skaters as the import's scan, without the regular season.
func TestCollectPlayoffSkatersActivity(t *testing.T) {
	mem := store.NewMemStorage()
	const game = 2023030111
	seedPlayoffClubSchedule(t, mem, "TOR",
		scheduleGame(game, nhlapi.GameTypePlayoffs, nhlapi.GameStateOff, "TOR", "BOS", "2024-04-20"))
	seedTeams(t, mem, resource.Boxscore{Date: time.Date(2024, 4, 20, 0, 0, 0, 0, time.UTC), GameID: game},
		nhlapi.TeamPlayerStats{Forwards: []nhlapi.SkaterStats{skater(30), skater(10)}}, nhlapi.TeamPlayerStats{})

	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestActivityEnvironment()
	act := &ImportActivities{Storage: mem, GobCache: cache.NewGobCache(nil)}
	env.RegisterActivity(act.CollectPlayoffSkaters)
	future, err := env.ExecuteActivity(act.CollectPlayoffSkaters, CollectPlayoffSkatersInput{StartYear: testPlayoffSeason})
	require.NoError(t, err)
	var skaters PlayoffSkaters
	require.NoError(t, future.Get(&skaters))

	assert.Equal(t, PlayoffSkaters{PlayerIDs: []int64{10, 30}}, skaters)
	assert.False(t, skaters.Incomplete())
}
