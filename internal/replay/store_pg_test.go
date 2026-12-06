package replay

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
)

const (
	storeGame   = 2024020033
	storeSkater = 101
	storeScorer = 201
	strayPlayer = 999 // has shifts but no box-score row
)

func pgExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

// seedStoreGame stores a final shootout game: one skater and one goalie a
// club in the box score, a goal with a clip, a penalty, a shootout save
// with a highlight row but no clip and a shootout goal without one, regular
// and goal-event shifts, and two shootout attempts.
func seedStoreGame(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, id := range []int64{storeSkater, homeGoalie, storeScorer, awayGoalie, strayPlayer} {
		pgExec(t, pool, `INSERT INTO players (id, first_name, last_name) VALUES ($1, 'Replay', 'Fixture')`, id)
	}
	pgExec(t, pool, `
INSERT INTO games (id, season, game_type, game_date, game_state, period_number, period_type,
    max_regulation_periods, home_team_id, away_team_id, home_team_score, away_team_score)
VALUES ($1, 20242025, 'regular_season', '2024-10-12', 'OFF', 5, 'SO', 3, $2, $3, 0, 2)`, storeGame, homeClub, awayClub)
	pgExec(t, pool, `
INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position)
VALUES ($1, $2, $3, true, 9, 'C'), ($1, $4, $5, false, 19, 'LW')`, storeGame, storeSkater, homeClub, storeScorer, awayClub)
	pgExec(t, pool, `
INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number)
VALUES ($1, $2, $3, true, 30), ($1, $4, $5, false, 31)`, storeGame, homeGoalie, homeClub, awayGoalie, awayClub)
	seedStoreEvents(t, pool)
	seedStoreShifts(t, pool)
	pgExec(t, pool, `
INSERT INTO goal_highlights (game_id, event_id, player_id, period, time_in_period, highlight_clip_id, highlight_clip_url)
VALUES ($1, 20, $2, 1, '09:22', 555, 'https://clips/555'), ($1, 61, $2, 5, '00:00', NULL, NULL)`, storeGame, storeScorer)
	pgExec(t, pool, `
INSERT INTO shootout_attempts (game_id, sequence, player_id, team_id, shot_type, result, game_winner)
VALUES ($1, 1, $2, $3, 'wrist', 'save', false), ($1, 2, $4, $5, 'snap', 'goal', true)`,
		storeGame, storeSkater, homeClub, storeScorer, awayClub)
}

func seedStoreEvents(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	frame := func(id int64, period int, periodType, kind, clock string, sortOrder int) {
		pgExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining, type_desc_key, sort_order)
VALUES ($1, $2, $3, $4, $5, '', $6, $7)`, storeGame, id, period, periodType, clock, kind, sortOrder)
	}
	for p := 1; p <= 3; p++ {
		frame(int64(p*2-1), p, "REG", "period-start", "00:00", p*1000)
		frame(int64(p*2), p, "REG", "period-end", "20:00", p*1000+999)
	}
	frame(7, 4, "OT", "period-start", "00:00", 4000)
	frame(8, 4, "OT", "period-end", "05:00", 4999)
	frame(60, 5, "SO", "period-start", "00:00", 5000)
	pgExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining, situation_code,
    type_desc_key, sort_order, x_coord, y_coord, zone_code, event_owner_team_id, shot_type, scoring_player_id,
    assist1_player_id, goalie_in_net_id, away_score, home_score, highlight_clip_id, highlight_clip_url)
VALUES ($1, 20, 1, 'REG', '09:22', '10:38', 1551, 'goal', 1143, -74, 1, 'O', $2, 'wrist', $3, NULL, $4, 1, 0,
    555, 'https://clips/555')`, storeGame, awayClub, storeScorer, homeGoalie)
	pgExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining, type_desc_key,
    sort_order, x_coord, y_coord, event_owner_team_id, penalty_type_code, penalty_desc_key, penalty_duration,
    committed_by_player_id, drawn_by_player_id)
VALUES ($1, 21, 2, 'REG', '03:00', '17:00', 'penalty', 2100, NULL, NULL, $2, 'MIN', 'tripping', 2, $3, $4)`,
		storeGame, homeClub, storeSkater, storeScorer)
	pgExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining, type_desc_key,
    sort_order, reason)
VALUES ($1, 22, 2, 'REG', '03:00', '17:00', 'stoppage', 2099, 'chlg-hm-off-side')`, storeGame)
	// Every player column at once, each a distinct ID, to pin the column-to-role mapping.
	pgExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining, type_desc_key,
    sort_order, x_coord, y_coord, winning_player_id, losing_player_id, hitting_player_id, hittee_player_id,
    scoring_player_id, assist1_player_id, assist2_player_id, shooting_player_id, blocking_player_id,
    goalie_in_net_id, committed_by_player_id, drawn_by_player_id, player_id)
VALUES ($1, 23, 2, 'REG', '10:00', '10:00', 'hit', 2200, 0, 0,
    301, 302, 303, 304, 305, 306, 307, 308, 309, 310, 311, 312, 313)`, storeGame)
	pgExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining, type_desc_key,
    sort_order, x_coord, y_coord, event_owner_team_id, shooting_player_id, goalie_in_net_id)
VALUES ($1, 61, 5, 'SO', '00:00', '00:00', 'shot-on-goal', 5001, 70, 0, $2, $3, $4),
       ($1, 62, 5, 'SO', '00:00', '00:00', 'goal', 5002, -70, 0, $5, $6, $7)`,
		storeGame, homeClub, storeSkater, awayGoalie, awayClub, storeScorer, homeGoalie)
}

func seedStoreShifts(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	id := int64(0)
	shift := func(player, club int64, period int, start, end, typeCode string) {
		id++
		pgExec(t, pool, `
INSERT INTO shifts (id, game_id, player_id, team_id, period, start_time, end_time, duration,
    shift_number, type_code, detail_code, event_number)
VALUES ($1, $2, $3, $4, $5, $6, $7, '', $8, $9, '0', 0)`, id, storeGame, player, club, period, start, end, id, typeCode)
	}
	for p := 1; p <= 3; p++ {
		shift(storeSkater, homeClub, p, "00:00", "20:00", "517")
		shift(homeGoalie, homeClub, p, "00:00", "20:00", "517")
		shift(storeScorer, awayClub, p, "00:00", "20:00", "517")
		shift(awayGoalie, awayClub, p, "00:00", "20:00", "517")
	}
	shift(storeSkater, homeClub, 4, "00:00", "05:00", "517")
	shift(storeScorer, awayClub, 4, "00:00", "05:00", "517")
	shift(storeScorer, awayClub, 1, "09:22", "09:22", "505") // a goal-event row, not a shift
	shift(strayPlayer, homeClub, 1, "01:00", "02:00", "517")
}

func TestPGStore_LoadReadsEveryRow(t *testing.T) {
	pool := pgtest.Open(t, "games", "players")
	seedStoreGame(t, pool)

	in, err := NewPGStore(pool).Load(context.Background(), storeGame)
	require.NoError(t, err)

	assert.Equal(t, Game{
		ID: storeGame, Season: 20242025, GameType: "regular_season", Date: "2024-10-12", State: "OFF",
		LastPeriod: 5, LastPeriodType: PeriodShootout, MaxRegulationPeriods: 3,
		HomeTeamID: homeClub, AwayTeamID: awayClub, HomeScore: 0, AwayScore: 2,
	}, in.Game)
	byID := map[int64]RawEvent{}
	for _, e := range in.Events {
		byID[e.EventID] = e
	}
	require.Len(t, in.Events, 15)
	assert.Equal(t, RawEvent{
		EventID: 20, Period: 1, PeriodType: PeriodRegulation, Clock: "09:22", Situation: ptr(int32(1551)),
		Type: "goal", SortOrder: 1143, X: ptr(int32(-74)), Y: ptr(int32(1)), Zone: "O", OwnerTeamID: ptr(int64(awayClub)),
		ShotType: "wrist", Players: []Player{{PlayerID: storeScorer, Role: "scorer"}, {PlayerID: homeGoalie, Role: "goalie"}},
		AwayScore: ptr(int32(1)), HomeScore: ptr(int32(0)), HighlightClipID: ptr(int64(555)), HighlightURL: "https://clips/555",
	}, byID[20])
	assert.Equal(t, RawEvent{
		EventID: 21, Period: 2, PeriodType: PeriodRegulation, Clock: "03:00", Type: "penalty", SortOrder: 2100,
		OwnerTeamID: ptr(int64(homeClub)), PenaltyTypeCode: "MIN", PenaltyDescKey: "tripping", PenaltyMinutes: ptr(int32(2)),
		Players: []Player{{PlayerID: storeSkater, Role: "committedBy"}, {PlayerID: storeScorer, Role: "drawnBy"}},
	}, byID[21])
	assert.Equal(t, "chlg-hm-off-side", byID[22].Reason)
	assert.Equal(t, []Player{
		{PlayerID: 301, Role: "winner"}, {PlayerID: 302, Role: "loser"},
		{PlayerID: 303, Role: "hitter"}, {PlayerID: 304, Role: "hittee"},
		{PlayerID: 305, Role: "scorer"}, {PlayerID: 306, Role: "assist1"}, {PlayerID: 307, Role: "assist2"},
		{PlayerID: 308, Role: "shooter"}, {PlayerID: 309, Role: "blocker"}, {PlayerID: 310, Role: "goalie"},
		{PlayerID: 311, Role: "committedBy"}, {PlayerID: 312, Role: "drawnBy"}, {PlayerID: 313, Role: "player"},
	}, byID[23].Players)

	assert.Equal(t, expectedStoreShifts(), in.Shifts, "the goal-event row (type 505, ID 15) is not a shift")
	assert.Equal(t, []RawHighlight{
		{EventID: 20, PlayerID: storeScorer, Period: 1, Clock: "09:22", ClipID: ptr(int64(555)), URL: "https://clips/555"},
		{EventID: 61, PlayerID: storeScorer, Period: 5, Clock: "00:00"},
	}, in.Highlights)
	assert.Equal(t, []Attempt{
		{Sequence: 1, PlayerID: storeSkater, TeamID: homeClub, ShotType: "wrist"},
		{Sequence: 2, PlayerID: storeScorer, TeamID: awayClub, ShotType: "snap", Goal: true, GameWinner: true},
	}, in.Shootout)
}

// expectedStoreShifts lists seedStoreShifts' shifts in the store's order
// (period, start, ID).
func expectedStoreShifts() []RawShift {
	var want []RawShift
	for p := int32(1); p <= 3; p++ {
		first := int64(4*(p-1)) + 1
		want = append(want,
			sh(first, storeSkater, homeClub, RoleSkater, p, "00:00", "20:00"),
			sh(first+1, homeGoalie, homeClub, RoleGoalie, p, "00:00", "20:00"),
			sh(first+2, storeScorer, awayClub, RoleSkater, p, "00:00", "20:00"),
			sh(first+3, awayGoalie, awayClub, RoleGoalie, p, "00:00", "20:00"))
		if p == 1 {
			want = append(want, sh(16, strayPlayer, homeClub, RoleUnknown, 1, "01:00", "02:00"))
		}
	}
	return append(want,
		sh(13, storeSkater, homeClub, RoleSkater, 4, "00:00", "05:00"),
		sh(14, storeScorer, awayClub, RoleSkater, 4, "00:00", "05:00"))
}

func TestPGStore_TimelineOfAStoredGame(t *testing.T) {
	pool := pgtest.Open(t, "games", "players")
	seedStoreGame(t, pool)

	tl, err := NewPGStore(pool).Timeline(context.Background(), storeGame)
	require.NoError(t, err)

	assert.Equal(t, FinalScore{Derived: &Score{Away: 2}, Recorded: Score{Away: 2}, Shootout: Score{Away: 1}, Matches: true}, tl.Final)
	assert.Equal(t, int32(3900), tl.Duration)
	assert.Equal(t, HighlightAvailable, eventByID(t, tl, 20).Highlight)
	assert.Equal(t, int64(22), tl.Events[eventByID(t, tl, 21).Seq-1].EventID, "the stoppage sorts before the penalty at 03:00")
	assert.Equal(t, []IssueKind{IssueShiftPlayerNotInBoxScore, IssueMissingCoordinates, IssueHighlightWithoutGoal}, issueKinds(tl),
		"the stray shift, the penalty without coordinates, the highlight row of the shootout save")
}

func TestPGStore_UnknownGame(t *testing.T) {
	pool := pgtest.Open(t, "games", "players")

	_, err := NewPGStore(pool).Timeline(context.Background(), storeGame)
	assert.True(t, errors.Is(err, ErrGameNotFound), "err = %v", err)
}

func TestPGStore_RefusesAGameAboveTheEventBound(t *testing.T) {
	pool := pgtest.Open(t, "games", "players")
	seedStoreGame(t, pool)
	pgExec(t, pool, `
INSERT INTO play_events (game_id, event_id, period, period_type, time_in_period, time_remaining, type_desc_key, sort_order)
SELECT $1, 1000 + n, 1, 'REG', '10:00', '10:00', 'stoppage', 1000 + n FROM generate_series(1, $2::int) AS n`,
		storeGame, MaxEvents)

	_, err := NewPGStore(pool).Timeline(context.Background(), storeGame)
	assert.True(t, errors.Is(err, ErrTooLarge), "err = %v", err)
}

func TestPGStore_RefusesAGameAboveTheOtherRowBounds(t *testing.T) {
	for name, seed := range map[string]func(t *testing.T, pool *pgxpool.Pool){
		"shifts": func(t *testing.T, pool *pgxpool.Pool) {
			pgExec(t, pool, `
INSERT INTO shifts (id, game_id, player_id, team_id, period, start_time, end_time, duration,
    shift_number, type_code, detail_code, event_number)
SELECT 1000 + n, $1, $2, $3, 1, '00:00', '00:30', '', 1000 + n, '517', '0', 0 FROM generate_series(1, $4::int) AS n`,
				storeGame, storeSkater, homeClub, MaxShifts+1)
		},
		"highlights": func(t *testing.T, pool *pgxpool.Pool) {
			pgExec(t, pool, `
INSERT INTO goal_highlights (game_id, event_id, player_id, period, time_in_period)
SELECT $1, 1000 + n, $2, 1, '10:00' FROM generate_series(1, $3::int) AS n`,
				storeGame, storeScorer, MaxHighlights+1)
		},
		"attempts": func(t *testing.T, pool *pgxpool.Pool) {
			pgExec(t, pool, `
INSERT INTO shootout_attempts (game_id, sequence, player_id, team_id, shot_type, result, game_winner)
SELECT $1, 100 + n, $2, $3, 'wrist', 'save', false FROM generate_series(1, $4::int) AS n`,
				storeGame, storeSkater, homeClub, MaxAttempts+1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			pool := pgtest.Open(t, "games", "players")
			seedStoreGame(t, pool)
			seed(t, pool)

			_, err := NewPGStore(pool).Timeline(context.Background(), storeGame)
			assert.True(t, errors.Is(err, ErrTooLarge), "err = %v", err)
		})
	}
}
