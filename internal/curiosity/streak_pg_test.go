package curiosity

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// streakFixture: AAA plays BBB on days 0..5 of 2023-24 (AAA home, 3-1 wins
// except game 4, lost 1-2). Skater 100 (AAA, C) has points in games 0, 1,
// 3 and 4, misses game 2 and is pointless in game 5: a 4-game point
// streak. Skater 101 (AAA, D) scores in games 0-1 only. Skater 200 (BBB,
// D) scores in games 4-5. Game 6 (day 6) has no box score.
func streakFixture(t *testing.T) (*fixture, *PGStore) {
	f := newFixture(t)
	f.season(fixSeason)
	f.player(100, "Center", "C", time.Time{}, true)
	f.player(101, "Defender", "D", time.Time{}, true)
	f.player(200, "Visitor", "D", time.Time{}, true)
	for n := 0; n < 7; n++ {
		home, away := 3, 1
		if n == 4 {
			home, away = 1, 2
		}
		f.game(fixGame{id: gameID(n), season: fixSeason, date: day(n), home: teamA, away: teamB, homeScore: home, awayScore: away})
	}
	for n, pts := range map[int][2]int{0: {1, 0}, 1: {0, 1}, 3: {0, 2}, 4: {1, 0}, 5: {0, 0}} {
		f.skater(gameID(n), 100, teamA, "C", pts[0], pts[1])
	}
	for n := 0; n < 6; n++ {
		goals := 0
		if n < 2 {
			goals = 1
		}
		f.skater(gameID(n), 101, teamA, "D", goals, 0)
		goals = 0
		if n >= 4 {
			goals = 1
		}
		f.skater(gameID(n), 200, teamB, "D", goals, 0)
	}
	store := NewPGStore(f.pool)
	store.now = func() time.Time { return time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC) }
	return f, store
}

func scope2324() Scope {
	return Scope{GameType: RegularSeason, FromSeason: fixSeason, ToSeason: fixSeason}
}

func TestRefreshStreaksStoresAndServesStreaks(t *testing.T) {
	f, store := streakFixture(t)
	f.exec(`INSERT INTO player_feature_input_revisions (season, revision, changed_at) VALUES ($1, 3, now())`, fixSeason)
	ctx := context.Background()

	builds, err := store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)
	require.Len(t, builds, 2)
	assert.Equal(t, StreakBuild{
		Season: fixSeason, GameType: RegularSeason, InputRevision: 3, Cutoff: day(6), FinalGames: 7,
		GamesWithoutBoxScore: 1, Streaks: 6, BuiltAt: store.now().UTC(),
	}, builds[0], "100: points 0-4, assists 1-3; 101: goals and points 0-1; 200: goals and points 4-5")
	assert.Equal(t, 0, builds[1].FinalGames, "no playoff game")

	got, err := store.PlayerStreaks(ctx, PlayerStreakQuery{Scope: scope2324(), Kind: StreakPoints})
	require.NoError(t, err)
	require.Len(t, got.Streaks, 2)
	assert.Equal(t, PlayerStreak{
		Rank: 1, Season: fixSeason, GameType: RegularSeason, Kind: StreakPoints, PlayerID: 100, Name: "Fix Center",
		Position: "C", StartGameID: gameID(0), EndGameID: gameID(4), StartDate: day(0), EndDate: day(4),
		Games: 4, StatTotal: 5, TeamIDs: []int64{teamA},
	}, got.Streaks[0])
	assert.Equal(t, int64(101), got.Streaks[1].PlayerID)
	assert.Equal(t, 1, got.OpenLeftOut, "skater 200's streak ends next to the game without box score")
	assert.Equal(t, Coverage{
		Cutoff: day(6), FinalGames: 7, EligibleGames: 6, Excluded: []Exclusion{{Reason: ExcludedNoBoxScore, Games: 1}},
	}, got.Coverage)
	assert.Empty(t, got.Unbuilt)
	assert.Empty(t, got.Stale)
}

func TestPlayerStreaksFiltersAndOpenStreaks(t *testing.T) {
	_, store := streakFixture(t)
	ctx := context.Background()
	_, err := store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)

	defense, err := store.PlayerStreaks(ctx, PlayerStreakQuery{
		Scope: scope2324(), Kind: StreakGoals, Position: "D", IncludeOpen: true,
	})
	require.NoError(t, err)

	require.Len(t, defense.Streaks, 2)
	assert.Equal(t, []int{1, 1}, []int{defense.Streaks[0].Rank, defense.Streaks[1].Rank}, "two 2-game streaks tie")
	assert.Equal(t, int64(101), defense.Streaks[0].PlayerID, "the earlier start first")
	assert.True(t, defense.Streaks[1].Censored)
	assert.Equal(t, 0, defense.OpenLeftOut)

	limited, err := store.PlayerStreaks(ctx, PlayerStreakQuery{
		Scope: scope2324(), Kind: StreakGoals, IncludeOpen: true, Limit: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, Page{Total: 2, MoreAtLastRank: 1}, limited.Page)

	byTeam, err := store.PlayerStreaks(ctx, PlayerStreakQuery{Scope: scope2324(), Kind: StreakGoals, TeamID: teamB, IncludeOpen: true})
	require.NoError(t, err)
	require.Len(t, byTeam.Streaks, 1)
	assert.Equal(t, int64(200), byTeam.Streaks[0].PlayerID)
}

func TestPlayerStreaksPositionFSelectsEveryForward(t *testing.T) {
	f, store := streakFixture(t)
	// Forwards stored as LW, RW and F, each with a point in games 0 and 1
	// and none in game 2: one 2-game streak each, beside the center's.
	const fwdLW, fwdRW, fwdF = int64(102), int64(103), int64(104)
	for id, pos := range map[int64]string{fwdLW: "LW", fwdRW: "RW", fwdF: "F"} {
		f.player(id, "Forward", pos, time.Time{}, true)
		for n, goals := range []int{1, 1, 0} {
			f.skater(gameID(n), id, teamA, pos, goals, 0)
		}
	}
	ctx := context.Background()
	_, err := store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)

	forwards, err := store.PlayerStreaks(ctx, PlayerStreakQuery{
		Scope: scope2324(), Kind: StreakPoints, Position: "F", IncludeOpen: true,
	})
	require.NoError(t, err)

	got := map[int64]string{}
	for _, s := range forwards.Streaks {
		got[s.PlayerID] = s.Position
	}
	assert.Equal(t, map[int64]string{100: "C", fwdLW: "LW", fwdRW: "RW", fwdF: "F"}, got,
		"every forward's streak; the defensemen's are left out")
	assert.Len(t, forwards.Streaks, 4)
	assert.Equal(t, Page{Total: 4}, forwards.Page)
}

func TestPlayerStreaksReportUnbuiltAndStaleSeasons(t *testing.T) {
	f, store := streakFixture(t)
	ctx := context.Background()

	unbuilt, err := store.PlayerStreaks(ctx, PlayerStreakQuery{Scope: scope2324(), Kind: StreakPoints})
	require.NoError(t, err)
	assert.Equal(t, []int{fixSeason}, unbuilt.Unbuilt)
	assert.Empty(t, unbuilt.Streaks)

	_, err = store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)
	f.exec(`INSERT INTO player_feature_input_revisions (season, revision, changed_at) VALUES ($1, 1, now())`, fixSeason)

	stale, err := store.PlayerStreaks(ctx, PlayerStreakQuery{Scope: scope2324(), Kind: StreakPoints})
	require.NoError(t, err)
	assert.Equal(t, []int{fixSeason}, stale.Stale)
	assert.Len(t, stale.Streaks, 2, "a stale build is still served, and said to be stale")

	f.exec(`UPDATE curiosity_streak_builds SET definitions_version = 'streaks-v0'`)
	old, err := store.PlayerStreaks(ctx, PlayerStreakQuery{Scope: scope2324(), Kind: StreakPoints})
	require.NoError(t, err)
	assert.Equal(t, []int{fixSeason}, old.Unbuilt)
	assert.Empty(t, old.Streaks, "a build of other definitions is not served")
}

func TestRefreshStreaksReplacesCorrectedRows(t *testing.T) {
	f, store := streakFixture(t)
	ctx := context.Background()
	_, err := store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)
	// A correction takes skater 100's point in game 1 away.
	f.exec(`UPDATE game_skater_stats SET assists = 0, points = 0 WHERE game_id = $1 AND player_id = 100`, gameID(1))

	_, err = store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)
	got, err := store.PlayerStreaks(ctx, PlayerStreakQuery{Scope: scope2324(), Kind: StreakPoints, PlayerID: 100})
	require.NoError(t, err)

	require.Len(t, got.Streaks, 1)
	assert.Equal(t, 2, got.Streaks[0].Games, "games 3-4 remain; the old 4-game streak is gone")
}

func TestRefreshStreaksMarksTheOpenSeasonsActiveStreaks(t *testing.T) {
	_, store := streakFixture(t)
	store.now = func() time.Time { return time.Date(2023, time.December, 1, 0, 0, 0, 0, time.UTC) }
	ctx := context.Background()

	builds, err := store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)
	assert.True(t, builds[0].SeasonOpen)
	got, err := store.PlayerStreaks(ctx, PlayerStreakQuery{Scope: scope2324(), Kind: StreakGoals, PlayerID: 200, IncludeOpen: true})
	require.NoError(t, err)
	require.Len(t, got.Streaks, 1)
	assert.True(t, got.Streaks[0].Active)
}

func TestTeamStreaksFromTheDatabase(t *testing.T) {
	_, store := streakFixture(t)

	got, err := store.TeamStreaks(context.Background(), TeamStreakQuery{Scope: scope2324(), Kind: TeamStreakWins, TeamID: teamA})
	require.NoError(t, err)

	require.Len(t, got.Streaks, 2)
	assert.Equal(t, TeamStreak{
		Rank: 1, Season: fixSeason, Kind: TeamStreakWins, TeamID: teamA, Team: "AAA",
		StartGameID: gameID(0), EndGameID: gameID(3), StartDate: day(0), EndDate: day(3), Games: 4,
	}, got.Streaks[0])
	assert.Equal(t, 2, got.Streaks[1].Games, "games 5-6")
	assert.Equal(t, 7, got.Coverage.FinalGames)
}

func TestRefreshStreaksRefusesAMalformedSeason(t *testing.T) {
	_, err := NewPGStore(nil).RefreshStreaks(context.Background(), 2023)
	assert.ErrorIs(t, err, ErrInvalidQuery)
}

func TestRefreshStreaksKeepsABuildOfNewerInput(t *testing.T) {
	f, store := streakFixture(t)
	ctx := context.Background()
	_, err := store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)
	// Another refresh read revision 5 and saved first; this one reads 0.
	f.exec(`UPDATE curiosity_streak_builds SET input_revision = 5 WHERE season = $1`, fixSeason)
	f.exec(`UPDATE game_skater_stats SET assists = 0, points = 0 WHERE game_id = $1 AND player_id = 100`, gameID(1))

	builds, err := store.RefreshStreaks(ctx, fixSeason)
	require.NoError(t, err)

	assert.True(t, builds[0].Superseded)
	got, err := store.PlayerStreaks(ctx, PlayerStreakQuery{Scope: scope2324(), Kind: StreakPoints, PlayerID: 100})
	require.NoError(t, err)
	require.Len(t, got.Streaks, 1)
	assert.Equal(t, 4, got.Streaks[0].Games, "the newer build's 4-game streak stays")
}

func TestRefreshStreaksClosesThePlayoffsOnceTheCupIsWon(t *testing.T) {
	for _, tc := range []struct {
		name     string
		finalWin int
		open     bool
	}{
		{"three final wins", 3, true},
		{"the Cup won", 4, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, store := streakFixture(t)
			store.now = func() time.Time { return time.Date(2024, time.June, 30, 0, 0, 0, 0, time.UTC) }
			for n := 1; n <= tc.finalWin; n++ {
				f.game(fixGame{id: int64(2023030410 + n), season: fixSeason, gameType: Playoffs,
					date: day(240 + n), home: teamA, away: teamB, homeScore: 2, awayScore: 1})
			}
			// A first-round game AAA won does not count toward the Cup.
			f.game(fixGame{id: 2023030111, season: fixSeason, gameType: Playoffs, date: day(200),
				home: teamA, away: teamC, homeScore: 3})
			// Skater 100 is pointless in the first round, then scores in
			// every final game: a point streak ending in the last game.
			f.skater(2023030111, 100, teamA, "C", 0, 0)
			for n := 1; n <= tc.finalWin; n++ {
				f.skater(int64(2023030410+n), 100, teamA, "C", 1, 0)
			}

			builds, err := store.RefreshStreaks(context.Background(), fixSeason)
			require.NoError(t, err)

			require.Len(t, builds, 2)
			assert.Equal(t, Playoffs, builds[1].GameType)
			assert.Equal(t, tc.open, builds[1].SeasonOpen)
			assert.False(t, builds[0].SeasonOpen, "the regular season ended with the first final playoff game")
			got, err := store.PlayerStreaks(context.Background(), PlayerStreakQuery{
				Scope: Scope{GameType: Playoffs, FromSeason: fixSeason, ToSeason: fixSeason},
				Kind:  StreakPoints, PlayerID: 100, IncludeOpen: true,
			})
			require.NoError(t, err)
			require.Len(t, got.Streaks, 1)
			assert.Equal(t, tc.finalWin, got.Streaks[0].Games)
			assert.Equal(t, tc.open, got.Streaks[0].Active, "active only while the playoffs run")
		})
	}
}

// TestRefreshStreaksWaitsForAConcurrentFirstSave holds the save lock of a
// season with no stored build while storing a build of a newer revision,
// as a concurrent refresh would: the refresh that read the older revision
// waits for it, then keeps it instead of overwriting it.
func TestRefreshStreaksWaitsForAConcurrentFirstSave(t *testing.T) {
	f, store := streakFixture(t)
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	require.NoError(t, lockBuild(ctx, tx, fixSeason, RegularSeason))
	_, err = tx.Exec(ctx, `INSERT INTO curiosity_streak_builds
  (season, game_type, definitions_version, input_revision, final_games, games_without_box_score, season_open, built_at)
VALUES ($1, 'regular_season', $2, 5, 0, 0, false, now())`, fixSeason, StreaksVersion)
	require.NoError(t, err)

	type result struct {
		builds []StreakBuild
		err    error
	}
	done := make(chan result, 1)
	go func() {
		builds, err := store.RefreshStreaks(ctx, fixSeason)
		done <- result{builds, err}
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := f.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
  WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		return err == nil && waiting
	}, lockWaitTimeout, lockWaitTick, "the refresh never waited for the held save")
	require.NoError(t, tx.Commit(ctx))

	res := <-done
	require.NoError(t, res.err)
	assert.True(t, res.builds[0].Superseded)
	var stored int64
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT input_revision FROM curiosity_streak_builds
  WHERE season = $1 AND game_type = 'regular_season'`, fixSeason).Scan(&stored))
	assert.Equal(t, int64(5), stored)
}

// lockWaitTimeout bounds the wait for the refresh to block on the held
// save, polled every lockWaitTick.
const (
	lockWaitTimeout = 10 * time.Second
	lockWaitTick    = 10 * time.Millisecond
)
