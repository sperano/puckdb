package planner

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/nhl-api-go/nhl"

	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/store"
)

const (
	scheduleSeason = 2026
	clubTOR        = "TOR"
	clubMTL        = "MTL"
)

// scheduleGame is one game of a test club schedule file, in the NHL API's
// JSON shape.
type scheduleGame struct {
	ID                int64  `json:"id"`
	GameType          int    `json:"gameType"`
	GameDate          string `json:"gameDate,omitempty"`
	StartTimeUTC      string `json:"startTimeUTC"`
	GameState         string `json:"gameState"`
	GameScheduleState string `json:"gameScheduleState,omitempty"`
	HomeTeam          struct {
		ID int64 `json:"id"`
	} `json:"homeTeam"`
	AwayTeam struct {
		ID int64 `json:"id"`
	} `json:"awayTeam"`
}

func regularGame(id int64, date, start string, home, away int64) scheduleGame {
	game := scheduleGame{ID: id, GameType: 2, GameDate: date, StartTimeUTC: start, GameState: "FUT"}
	game.HomeTeam.ID, game.AwayTeam.ID = home, away
	return game
}

func schedulePath(season int, abbrev string) string {
	return fmt.Sprintf("seasons/%d/club-schedule/club-schedule-%s.json", season, abbrev)
}

func writeSchedule(t *testing.T, storage *store.MemStorage, abbrev string, fetchedAt time.Time, games ...scheduleGame) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"games": games})
	require.NoError(t, err)
	storage.SetFileWithTime(schedulePath(scheduleSeason, abbrev), data, fetchedAt)
}

func noSchedules() CachedSchedules {
	return CachedSchedules{Storage: store.NewMemStorage()}
}

func TestCachedSchedulesReadsRegularSeasonGamesAndPostponements(t *testing.T) {
	storage := store.NewMemStorage()
	fetchedAt := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	preseason := regularGame(1, "2026-09-25", "2026-09-25T23:00:00Z", 10, 20)
	preseason.GameType = 1
	postponedState := regularGame(3, "2026-12-09", "2026-12-10T00:00:00Z", 10, 30)
	postponedState.GameState = "PPD"
	suspended := regularGame(4, "2026-12-10", "2026-12-11T00:00:00Z", 40, 10)
	suspended.GameState = "SUSP"
	postponedSchedule := regularGame(5, "2026-12-11", "2026-12-12T00:00:00Z", 10, 50)
	postponedSchedule.GameScheduleState = "PPD"
	cancelled := regularGame(6, "2026-12-12", "2026-12-13T00:00:00Z", 10, 60)
	cancelled.GameScheduleState = "CNCL"
	final := regularGame(7, "2026-12-01", "2026-12-02T00:00:00Z", 10, 70)
	final.GameState, final.GameScheduleState = "OFF", "OK"
	noStart := regularGame(8, "2026-12-14", "", 80, 10)
	suspendedSchedule := regularGame(9, "2026-12-15", "2026-12-16T00:00:00Z", 10, 90)
	suspendedSchedule.GameScheduleState = "SUSP"
	dontPlay := regularGame(11, "2026-12-16", "2026-12-17T00:00:00Z", 100, 10)
	dontPlay.GameScheduleState = "DONT_PLAY"
	writeSchedule(t, storage, clubTOR, fetchedAt, preseason,
		regularGame(2, "2026-12-08", "2026-12-09T00:00:00Z", 10, 20),
		postponedState, suspended, postponedSchedule, cancelled, final, noStart, suspendedSchedule, dontPlay)

	schedule, err := CachedSchedules{Storage: storage}.ClubSchedule(context.Background(), scheduleSeason, clubTOR)

	require.NoError(t, err)
	assert.Equal(t, fetchedAt, schedule.FetchedAt.UTC())
	at := func(s string) time.Time { return mustTime(t, s) }
	assert.Equal(t, []ScheduledGame{
		{ID: 2, HomeTeamID: 10, AwayTeamID: 20, Date: day(12, 8), Start: at("2026-12-09T00:00:00Z"), Playable: true},
		{ID: 3, HomeTeamID: 10, AwayTeamID: 30, Date: day(12, 9), Start: at("2026-12-10T00:00:00Z")},
		{ID: 4, HomeTeamID: 40, AwayTeamID: 10, Date: day(12, 10), Start: at("2026-12-11T00:00:00Z")},
		{ID: 5, HomeTeamID: 10, AwayTeamID: 50, Date: day(12, 11), Start: at("2026-12-12T00:00:00Z")},
		{ID: 6, HomeTeamID: 10, AwayTeamID: 60, Date: day(12, 12), Start: at("2026-12-13T00:00:00Z"), Cancelled: true},
		{ID: 7, HomeTeamID: 10, AwayTeamID: 70, Date: day(12, 1), Start: at("2026-12-02T00:00:00Z"), Playable: true},
		{ID: 8, HomeTeamID: 80, AwayTeamID: 10, Date: day(12, 14), Playable: true},
		{ID: 9, HomeTeamID: 10, AwayTeamID: 90, Date: day(12, 15), Start: at("2026-12-16T00:00:00Z")},
		{ID: 11, HomeTeamID: 100, AwayTeamID: 10, Date: day(12, 16), Start: at("2026-12-17T00:00:00Z")},
	}, schedule.Games)
}

// TestCachedSchedulesCountsScheduledGames counts a club's regular-season
// games for the projection's season length: preseason and cancelled games
// left out, postponed, suspended and played ones kept.
func TestCachedSchedulesCountsScheduledGames(t *testing.T) {
	storage := store.NewMemStorage()
	preseason := regularGame(1, "2026-09-25", "2026-09-25T23:00:00Z", 10, 20)
	preseason.GameType = 1
	cancelled := regularGame(3, "2026-12-12", "2026-12-13T00:00:00Z", 10, 60)
	cancelled.GameScheduleState = "CNCL"
	postponed := regularGame(4, "2026-12-11", "2026-12-12T00:00:00Z", 10, 50)
	postponed.GameScheduleState = "PPD"
	final := regularGame(5, "2026-12-01", "2026-12-02T00:00:00Z", 10, 70)
	final.GameState = "OFF"
	writeSchedule(t, storage, clubTOR, time.Now(), preseason,
		regularGame(2, "2026-12-08", "2026-12-09T00:00:00Z", 10, 20), cancelled, postponed, final)
	schedules := CachedSchedules{Storage: storage}

	games, ok, err := schedules.ScheduledGames(context.Background(), scheduleSeason, clubTOR)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 3, games)

	games, ok, err = schedules.ScheduledGames(context.Background(), scheduleSeason, clubMTL)
	require.NoError(t, err, "a missing schedule is no error")
	assert.False(t, ok)
	assert.Zero(t, games)

	storage.SetFile(schedulePath(scheduleSeason, clubMTL), []byte("{"))
	_, _, err = schedules.ScheduledGames(context.Background(), scheduleSeason, clubMTL)
	require.EqualError(t, err, "parse club schedule MTL 2026: unexpected end of JSON input")
}

func TestCachedSchedulesReportsAMissingSchedule(t *testing.T) {
	_, err := noSchedules().ClubSchedule(context.Background(), scheduleSeason, clubTOR)

	require.ErrorIs(t, err, ErrNoSchedule)
	assert.Equal(t, "TOR 2026: no cached club schedule", err.Error())
}

func TestCachedSchedulesRefusesUnreadableFiles(t *testing.T) {
	noDate := regularGame(9, "", "2026-12-09T00:00:00Z", 10, 20)
	badDate := regularGame(9, "2026/12/08", "2026-12-09T00:00:00Z", 10, 20)
	badStart := regularGame(9, "2026-12-08", "7 pm", 10, 20)
	tests := []struct {
		name    string
		write   func(*store.MemStorage)
		wantErr string
	}{
		{"malformed JSON", func(s *store.MemStorage) { s.SetFile(schedulePath(scheduleSeason, clubTOR), []byte("{")) },
			"parse club schedule TOR 2026: unexpected end of JSON input"},
		{"no game date", func(s *store.MemStorage) { writeSchedule(t, s, clubTOR, time.Now(), noDate) },
			"club schedule TOR 2026 game 9: no game date"},
		{"unreadable game date", func(s *store.MemStorage) { writeSchedule(t, s, clubTOR, time.Now(), badDate) },
			`club schedule TOR 2026 game 9: game date: parsing time "2026/12/08" as "2006-01-02": cannot parse "/12/08" as "-"`},
		{"unreadable start", func(s *store.MemStorage) { writeSchedule(t, s, clubTOR, time.Now(), badStart) },
			`club schedule TOR 2026 game 9: start time: parsing time "7 pm" as "2006-01-02T15:04:05Z07:00": cannot parse "7 pm" as "2006"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := store.NewMemStorage()
			tt.write(storage)

			_, err := CachedSchedules{Storage: storage}.ClubSchedule(context.Background(), scheduleSeason, clubTOR)

			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrNoSchedule)
			assert.Equal(t, tt.wantErr, err.Error())
		})
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	require.NoError(t, err)
	return at
}

// TestCachedSchedulesReadsTheScheduleStateTheFetchCaches runs an NHL API
// response through the resource the season fetch caches it with, so the
// typed nhl.ScheduleGame must keep gameScheduleState for the planner to see
// a postponement whose gameState is still FUT.
func TestCachedSchedulesReadsTheScheduleStateTheFetchCaches(t *testing.T) {
	response := `{"games": [
		{"id": 21, "gameType": 2, "gameDate": "2026-12-08", "startTimeUTC": "2026-12-09T00:00:00Z",
		 "awayTeam": {"id": 20, "abbrev": "MTL", "logo": ""}, "homeTeam": {"id": 10, "abbrev": "TOR", "logo": ""},
		 "gameState": "FUT", "gameScheduleState": "OK"},
		{"id": 22, "gameType": 2, "gameDate": "2026-12-10", "startTimeUTC": "2026-12-11T00:00:00Z",
		 "awayTeam": {"id": 10, "abbrev": "TOR", "logo": ""}, "homeTeam": {"id": 30, "abbrev": "BOS", "logo": ""},
		 "gameState": "FUT", "gameScheduleState": "PPD"}]}`
	ctx := context.Background()
	storage := store.NewMemStorage()
	res := resource.ClubScheduleSeason{Season: nhl.NewSeason(scheduleSeason), TeamAbbrev: clubTOR}
	parsed, err := res.Parse([]byte(response))
	require.NoError(t, err)
	require.NoError(t, resource.WriteParsed(ctx, storage, res, parsed))

	schedule, err := CachedSchedules{Storage: storage}.ClubSchedule(ctx, scheduleSeason, clubTOR)

	require.NoError(t, err)
	assert.Equal(t, []ScheduledGame{
		{ID: 21, HomeTeamID: 10, AwayTeamID: 20, Date: day(12, 8), Start: mustTime(t, "2026-12-09T00:00:00Z"), Playable: true},
		{ID: 22, HomeTeamID: 30, AwayTeamID: 10, Date: day(12, 10), Start: mustTime(t, "2026-12-11T00:00:00Z")},
	}, schedule.Games)
}
