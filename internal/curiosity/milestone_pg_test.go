package curiosity

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Milestone fixture skaters (all AAA centers, goals per game below).
const (
	msHatTrick = int64(51) // 50, 48 (2022-23), 3 (2023-24): 98 → 101 in game 2
	msQuick    = int64(52) // 60, 40: reaches 100 in his 2nd game
	msTwin     = int64(53) // 70, 30: also 2 games, a day later than msQuick
	msNull     = int64(54) // 120 goals, his 2023-24 totals row has NULL goals
	msOff      = int64(55) // box 105, totals 110
	msShort    = int64(56) // 95 goals, active
	msGoalie   = int64(57) // 10 shutouts in 10 appearances
)

// gameID(n) is the 2023-24 game n, on day(n); prevGame(n) is the 2022-23
// game n (n = 0..11), on prevDay(n).
func prevGame(n int) int64 { return int64(2022020000 + n) }

func prevDay(n int) time.Time {
	return time.Date(2022, time.October, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
}

func milestoneFixture(t *testing.T) *PGStore {
	f := newFixture(t)
	f.season(fixPrevSeason)
	f.season(fixSeason)
	births := map[int64]time.Time{
		msHatTrick: time.Date(1990, time.October, 3, 0, 0, 0, 0, time.UTC),
		msQuick:    time.Date(1985, time.March, 1, 0, 0, 0, 0, time.UTC),
		msTwin:     time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC),
	}
	for id := msHatTrick; id <= msShort; id++ {
		f.player(id, "Scorer", "C", births[id], true)
	}
	f.player(msGoalie, "Keeper", "G", time.Time{}, true)
	for n := 0; n < 12; n++ {
		f.game(fixGame{id: prevGame(n), season: fixPrevSeason, date: prevDay(n), home: teamA, away: teamB, homeScore: 1})
		f.game(fixGame{id: gameID(n), season: fixSeason, date: day(n), home: teamA, away: teamB, homeScore: 1})
	}
	totals := func(player int64, season int, games int, goals *int) {
		f.exec(`INSERT INTO player_season_totals (player_id, season, game_type, league_abbrev, team_name, games_played,
			goals, assists, points) VALUES ($1, $2, 'regular_season', 'NHL', 'AAA club', $3, $4, 0, $4)`,
			player, season, games, goals)
	}
	ptr := func(v int) *int { return &v }
	f.skater(prevGame(0), msHatTrick, teamA, "C", 50, 0)
	f.skater(prevGame(1), msHatTrick, teamA, "C", 48, 0)
	f.skater(gameID(2), msHatTrick, teamA, "C", 3, 0)
	totals(msHatTrick, fixPrevSeason, 2, ptr(98))
	totals(msHatTrick, fixSeason, 1, ptr(3))
	f.skater(gameID(0), msQuick, teamA, "C", 60, 0)
	f.skater(gameID(1), msQuick, teamA, "C", 40, 0)
	totals(msQuick, fixSeason, 2, ptr(100))
	f.skater(gameID(1), msTwin, teamA, "C", 70, 0)
	f.skater(gameID(2), msTwin, teamA, "C", 30, 0)
	totals(msTwin, fixSeason, 2, ptr(100))
	f.skater(gameID(0), msNull, teamA, "C", 120, 0)
	totals(msNull, fixSeason, 1, nil)
	f.skater(gameID(0), msOff, teamA, "C", 105, 0)
	totals(msOff, fixSeason, 1, ptr(110))
	f.skater(gameID(3), msShort, teamA, "C", 95, 0)
	totals(msShort, fixSeason, 1, ptr(95))
	for n := 0; n < 10; n++ {
		f.exec(`INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, decision,
			goals_against, toi_seconds) VALUES ($1, $2, $3, true, 0, 'W', 0, 3600)`, gameID(n), msGoalie, teamA)
	}
	f.exec(`INSERT INTO club_goalie_stats (season, game_type, team_id, player_id, games_played, games_started, wins,
		losses, overtime_losses, goals_against_average, save_percentage, shots_against, saves, goals_against, shutouts,
		goals, assists, points, penalty_minutes, toi_seconds)
		VALUES ($1, 'regular_season', $2, $3, 10, 10, 10, 0, 0, 0, 1, 0, 0, 0, 10, 0, 0, 0, 0, 36000)`,
		fixSeason, teamA, msGoalie)
	return NewPGStore(f.pool)
}

func TestMilestonesFastestToOneHundredGoals(t *testing.T) {
	store := milestoneFixture(t)

	got, err := store.Milestones(context.Background(), MilestoneQuery{
		GameType: RegularSeason, Stat: MilestoneGoals, Value: 100, Order: OrderFastest,
	})
	require.NoError(t, err)

	require.Len(t, got.Milestones, 3)
	var ids []int64
	var ranks []int
	for _, m := range got.Milestones {
		ids = append(ids, m.PlayerID)
		ranks = append(ranks, m.Rank)
	}
	assert.Equal(t, []int64{msQuick, msTwin, msHatTrick}, ids, "two 2-game milestones, the earlier date first")
	assert.Equal(t, []int{1, 1, 3}, ranks)
	assert.Equal(t, Milestone{
		Rank: 3, PlayerID: msHatTrick, Name: "Fix Scorer", Stat: MilestoneGoals, Value: 100, GameID: gameID(2),
		Date: day(2), Season: fixSeason, TeamID: teamA, Team: "AAA", OpponentID: teamB, Opponent: "BBB",
		InGame: 3, Total: 101, GamesPlayed: 3, AgeDays: 33*365 + 8, AgeYears: 33, AgeRemainderDays: 0,
	}, got.Milestones[2], "a hat trick from 98 reaches 100 in that game; born 1990-10-03, game 2023-10-03: 33 years, 8 of them leap")
	assert.Equal(t, 2, got.UnverifiableTotal)
	assert.Equal(t, []Unverifiable{
		{PlayerID: msNull, Name: "Fix Scorer", Reason: UnverifiableTotalsMissing, Seasons: []int{fixSeason}},
		{PlayerID: msOff, Name: "Fix Scorer", Reason: UnverifiableTotalsMismatch, Seasons: []int{fixSeason}},
	}, got.Unverifiable)
	assert.Equal(t, day(11), got.Cutoff)
}

func TestMilestonesYoungestLeavesOutUnknownBirthDates(t *testing.T) {
	store := milestoneFixture(t)
	_, err := store.pool.Exec(context.Background(), `UPDATE players SET birth_date = NULL WHERE id = $1`, msQuick)
	require.NoError(t, err)

	got, err := store.Milestones(context.Background(), MilestoneQuery{
		GameType: RegularSeason, Stat: MilestoneGoals, Value: 100, Order: OrderYoungest, Limit: 1,
	})
	require.NoError(t, err)

	assert.Equal(t, 1, got.NoBirthDate)
	require.Len(t, got.Milestones, 1)
	assert.Equal(t, msTwin, got.Milestones[0].PlayerID, "23 years old against 33")
	assert.Equal(t, Page{Total: 2}, got.Page)
}

func TestPlayerMilestonesListsEveryValue(t *testing.T) {
	store := milestoneFixture(t)

	goalie, err := store.PlayerMilestones(context.Background(), PlayerMilestoneQuery{
		GameType: RegularSeason, Stat: MilestoneGoalieShutouts, PlayerID: msGoalie,
	})
	require.NoError(t, err)

	assert.True(t, goalie.Verified, "10 shutouts in box scores and club stats")
	require.Len(t, goalie.Milestones, 1)
	assert.Equal(t, gameID(9), goalie.Milestones[0].GameID)
	assert.Equal(t, 10, goalie.Milestones[0].GamesPlayed)
	assert.Equal(t, -1, goalie.Milestones[0].AgeDays, "no birth date")

	off, err := store.PlayerMilestones(context.Background(), PlayerMilestoneQuery{
		GameType: RegularSeason, Stat: MilestoneGoals, PlayerID: msOff,
	})
	require.NoError(t, err)
	assert.False(t, off.Verified)
	require.NotNil(t, off.Unverifiable)
	assert.Equal(t, UnverifiableTotalsMismatch, off.Unverifiable.Reason)
	require.Len(t, off.Milestones, 1, "listed, with the caveat")

	_, err = store.PlayerMilestones(context.Background(), PlayerMilestoneQuery{
		GameType: RegularSeason, Stat: MilestoneGoals, PlayerID: 999,
	})
	assert.ErrorIs(t, err, ErrInvalidQuery)
	assert.ErrorContains(t, err, "no season totals or box scores for player 999")
}

func TestUpcomingMilestones(t *testing.T) {
	store := milestoneFixture(t)

	got, err := store.UpcomingMilestones(context.Background(), UpcomingQuery{
		GameType: RegularSeason, Stat: MilestoneGoals, Margin: 5,
	})
	require.NoError(t, err)

	require.Len(t, got.Players, 1)
	assert.Equal(t, UpcomingMilestone{
		Rank: 1, PlayerID: msShort, Name: "Fix Scorer", Total: 95, Next: 100, Remaining: 5, GamesPlayed: 1,
		LastGameDate: day(3),
	}, got.Players[0])
	assert.Equal(t, 0, got.UnverifiableTotal, "msOff (105) and msNull (120) are 95 and 80 away")
}

func TestMilestoneQueryValidation(t *testing.T) {
	for name, q := range map[string]MilestoneQuery{
		"unknown stat":   {GameType: RegularSeason, Stat: "hits", Value: 100},
		"not a multiple": {GameType: RegularSeason, Stat: MilestoneGoals, Value: 150},
		"zero":           {GameType: RegularSeason, Stat: MilestoneGoals},
		"too large":      {GameType: RegularSeason, Stat: MilestoneGoals, Value: skaterMilestoneStep * (maxMilestoneMultiple + 1)},
		"unknown order":  {GameType: RegularSeason, Stat: MilestoneGoals, Value: 100, Order: "slowest"},
		"unknown type":   {GameType: "preseason", Stat: MilestoneGoals, Value: 100},
	} {
		_, err := q.normalize()
		assert.ErrorIs(t, err, ErrInvalidQuery, name)
	}
	_, err := UpcomingQuery{GameType: RegularSeason, Stat: MilestoneGoalieShutouts, Margin: goalieShutoutsStep + 1}.normalize()
	assert.ErrorIs(t, err, ErrInvalidQuery)
}

// addScorer adds an active AAA center with one box-score row per 2023-24
// game listed in goals (game n: goals[n]) and his season total.
func addScorer(t *testing.T, store *PGStore, id int64, goals map[int]int, total int) {
	t.Helper()
	ctx := context.Background()
	_, err := store.pool.Exec(ctx, `INSERT INTO players (id, first_name, last_name, position, is_active)
		VALUES ($1, 'Fix', 'Scorer', 'C', true)`, id)
	require.NoError(t, err)
	for n, g := range goals {
		_, err = store.pool.Exec(ctx, `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home,
			sweater_number, position, goals, assists, points) VALUES ($1, $2, $3, false, 0, 'C', $4, 0, $4)`,
			gameID(n), id, teamA, g)
		require.NoError(t, err)
	}
	_, err = store.pool.Exec(ctx, `INSERT INTO player_season_totals (player_id, season, game_type, league_abbrev,
		team_name, games_played, goals, assists, points) VALUES ($1, $2, 'regular_season', 'NHL', 'AAA club', $3, $4, 0, $4)`,
		id, fixSeason, len(goals), total)
	require.NoError(t, err)
}

func TestPlayerMilestonesListsTwoValuesInOrder(t *testing.T) {
	store := milestoneFixture(t)
	const twoHundred = int64(58)
	addScorer(t, store, twoHundred, map[int]int{4: 150, 5: 60}, 210)

	got, err := store.PlayerMilestones(context.Background(), PlayerMilestoneQuery{
		GameType: RegularSeason, Stat: MilestoneGoals, PlayerID: twoHundred,
	})
	require.NoError(t, err)

	assert.True(t, got.Verified)
	require.Len(t, got.Milestones, 2)
	assert.Equal(t, []any{100, gameID(4), 150}, []any{got.Milestones[0].Value, got.Milestones[0].GameID, got.Milestones[0].Total})
	assert.Equal(t, []any{200, gameID(5), 210}, []any{got.Milestones[1].Value, got.Milestones[1].GameID, got.Milestones[1].Total})
}

func TestUpcomingMilestonesListsAnUnverifiablePlayerWithinTheMargin(t *testing.T) {
	store := milestoneFixture(t)
	const near = int64(59)
	addScorer(t, store, near, map[int]int{6: 97}, 98)

	got, err := store.UpcomingMilestones(context.Background(), UpcomingQuery{
		GameType: RegularSeason, Stat: MilestoneGoals, Margin: 5,
	})
	require.NoError(t, err)

	assert.Equal(t, 1, got.UnverifiableTotal)
	assert.Equal(t, []Unverifiable{
		{PlayerID: near, Name: "Fix Scorer", Reason: UnverifiableTotalsMismatch, Seasons: []int{fixSeason}},
	}, got.Unverifiable)
	require.Len(t, got.Players, 1, "only msShort is listed")
	assert.Equal(t, msShort, got.Players[0].PlayerID)
}
