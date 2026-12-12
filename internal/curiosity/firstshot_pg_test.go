package curiosity

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Shooters of the first-shot fixture.
const (
	shooterA1 = int64(11) // AAA, debuts game 0
	shooterA2 = int64(12) // AAA, debuts game 0
	shooterB1 = int64(21) // BBB
	shooterB2 = int64(22) // BBB, debuts game 1, scores on his first shot
	rookieB3  = int64(23) // BBB, debuts game 2 (unverified), first shot game 3
	veteranA3 = int64(13) // AAA, debuted in 1995-96
	quietA4   = int64(14) // AAA, never shoots
)

// firstShotFixture builds 2023-24 games, AAA home v BBB:
//   - game 0 (2 shots each): AAA's first shot (01:00) is a goal by A1;
//     BBB's first is a save at 00:30, so the game's first shot is no goal.
//   - game 1 (2 shots each): two BBB events at 02:00 share sort order 5;
//     event ID decides: B2's goal (inserted first) is BBB's first shot,
//     and AAA's first shot comes later, so the game's first shot is a goal.
//   - game 2: header says 3 AAA shots, play by play has 2: excluded.
//   - game 3 (1 shot each): A1 saves; B3's first career shot is a goal.
func firstShotFixture(t *testing.T) *PGStore {
	f := newFixture(t)
	f.season(fixSeason)
	f.season(fixOldSeason)
	for id, pos := range map[int64]string{shooterA1: "C", shooterA2: "D", shooterB1: "C", shooterB2: "LW",
		rookieB3: "RW", veteranA3: "C", quietA4: "D"} {
		f.player(id, "Shooter", pos, time.Time{}, true)
	}
	old := int64(1995020001)
	f.game(fixGame{id: old, season: fixOldSeason, date: time.Date(1995, time.November, 1, 0, 0, 0, 0, time.UTC),
		home: teamA, away: teamB})
	f.skater(old, veteranA3, teamA, "C", 0, 0)

	sog := [][2]int{{2, 2}, {2, 2}, {3, 1}, {1, 1}}
	scores := [][2]int{{1, 0}, {0, 1}, {0, 0}, {0, 1}}
	for n := range sog {
		f.game(fixGame{id: gameID(n), season: fixSeason, date: day(n), home: teamA, away: teamB,
			homeScore: scores[n][0], awayScore: scores[n][1], homeSOG: sog[n][0], awaySOG: sog[n][1]})
	}
	box := map[int][]int64{0: {shooterA1, shooterA2, shooterB1, veteranA3, quietA4}, 1: {shooterA1, shooterB2},
		2: {shooterA1, rookieB3}, 3: {shooterA1, rookieB3, quietA4}}
	for n, players := range box {
		for _, p := range players {
			team := teamA
			if p >= shooterB1 {
				team = teamB
			}
			f.skater(gameID(n), p, team, "C", 0, 0)
		}
	}
	f.event(gameID(0), 1, "00:30", "shot-on-goal", teamB, shooterB1, 1)
	f.event(gameID(0), 1, "01:00", "goal", teamA, shooterA1, 2)
	f.event(gameID(0), 2, "01:00", "shot-on-goal", teamA, shooterA2, 3)
	f.event(gameID(0), 2, "02:00", "shot-on-goal", teamB, shooterB1, 4)
	f.event(gameID(1), 1, "02:00", "goal", teamB, shooterB2, 5)
	f.event(gameID(1), 1, "02:00", "shot-on-goal", teamB, shooterB1, 5)
	f.event(gameID(1), 1, "03:00", "shot-on-goal", teamA, shooterA1, 6)
	f.event(gameID(1), 1, "04:00", "shot-on-goal", teamA, shooterA1, 7)
	f.event(gameID(2), 1, "01:00", "shot-on-goal", teamA, shooterA1, 1)
	f.event(gameID(2), 1, "02:00", "shot-on-goal", teamA, shooterA1, 2)
	f.event(gameID(2), 1, "03:00", "shot-on-goal", teamB, shooterB1, 3)
	f.event(gameID(3), 1, "01:00", "shot-on-goal", teamA, shooterA1, 1)
	f.event(gameID(3), 1, "05:00", "goal", teamB, rookieB3, 2)
	return NewPGStore(f.pool)
}

func TestFirstShotsFromTheDatabase(t *testing.T) {
	store := firstShotFixture(t)

	got, err := store.FirstShots(context.Background(), FirstShotQuery{Scope: scope2324()})
	require.NoError(t, err)

	assert.Equal(t, Coverage{
		Cutoff: day(3), FinalGames: 4, EligibleGames: 3, Excluded: []Exclusion{{Reason: ExcludedShotsIncomplete, Games: 1}},
	}, got.Coverage)
	assert.Equal(t, 1, got.GameFirstShotGoals, "game 1 only: game 3 opens with an AAA save")
	require.Len(t, got.Teams, 2)
	b, a := got.Teams[0], got.Teams[1]
	assert.Equal(t, teamB, b.TeamID, "BBB scored on its first shot in games 1 and 3")
	assert.Equal(t, []int{1, 3, 2}, []int{b.Rank, b.Games, b.Goals})
	assert.Equal(t, shooterB2, b.SourceGames[0].ShooterID, "the duplicate sort order is broken by event ID")
	assert.Equal(t, TeamFirstShots{
		Rank: 2, TeamID: teamA, Team: "AAA", Games: 3, Goals: 1, Rate: 1.0 / 3,
		SourceGames: []ShotEvent{{
			GameID: gameID(0), Date: day(0), Season: fixSeason, TeamID: teamA, Team: "AAA", OpponentID: teamB,
			Opponent: "BBB", Period: 1, Clock: "01:00", ShooterID: shooterA1, Goal: true, sortOrder: 2, eventID: 2,
			seconds: 60,
		}},
	}, a)
}

func TestPlayerFirstShotsFromTheDatabase(t *testing.T) {
	store := firstShotFixture(t)

	got, err := store.PlayerFirstShots(context.Background(), PlayerFirstShotQuery{
		Scope: Scope{GameType: RegularSeason, FromSeason: fixOldSeason, ToSeason: fixSeason},
	})
	require.NoError(t, err)

	assert.Equal(t, 7, got.Debuts)
	assert.Equal(t, day(2), got.Cutoff, "B3's debut is the latest")
	assert.Equal(t, Page{Total: 4}, got.Page)
	assert.Equal(t, []Exclusion{
		{Reason: ExcludedBeforeCoverage, Games: 1}, {Reason: ExcludedNoShotYet, Games: 1},
		{Reason: ExcludedShotsIncomplete, Games: 1},
	}, got.Excluded, "veteran A3 debuted in 1995-96; A4 never shot; B3's debut game 2 is unverified")
	assert.Equal(t, 4, got.Eligible)
	assert.Equal(t, 2, got.Goals, "A1 and B2")
	var ids []int64
	for _, p := range got.Players {
		ids = append(ids, p.PlayerID)
	}
	assert.Equal(t, []int64{shooterA1, shooterA2, shooterB1, shooterB2}, ids, "by shot date, game, then player")

	goals, err := store.PlayerFirstShots(context.Background(), PlayerFirstShotQuery{Scope: scope2324(), GoalsOnly: true})
	require.NoError(t, err)
	require.Len(t, goals.Players, 2)
	assert.Equal(t, PlayerFirstShot{
		PlayerID: shooterB2, Name: "Fix Shooter", DebutGameID: gameID(1), DebutDate: day(1), GamesPlayed: 1,
		Shot: ShotEvent{
			GameID: gameID(1), Date: day(1), Season: fixSeason, TeamID: teamB, Team: "BBB", OpponentID: teamA,
			Opponent: "AAA", Period: 1, Clock: "02:00", ShooterID: shooterB2, Goal: true,
		},
	}, goals.Players[1])

	one, err := store.PlayerFirstShots(context.Background(), PlayerFirstShotQuery{Scope: scope2324(), Limit: 1})
	require.NoError(t, err)
	require.Len(t, one.Players, 1)
	assert.Equal(t, shooterA1, one.Players[0].PlayerID)
	assert.Equal(t, 4, one.Page.Total, "the limit cuts A2, B1 and B2")
}

func TestFirstShotsExcludeShootoutShotsAndUnreadableClocks(t *testing.T) {
	f := newFixture(t)
	f.season(fixSeason)
	// Game 0: one shot a side, plus a shootout shot the header leaves out.
	f.game(fixGame{id: gameID(0), season: fixSeason, date: day(0), home: teamA, away: teamB,
		homeScore: 1, homeSOG: 1, awaySOG: 1, decision: DecisionShootout})
	f.event(gameID(0), 1, "01:00", "shot-on-goal", teamA, shooterA1, 1)
	f.event(gameID(0), 1, "02:00", "shot-on-goal", teamB, shooterB1, 2)
	f.event(gameID(0), fixShootoutPeriod, "00:00", "goal", teamA, shooterA1, 3)
	// Game 1: AAA's only shot has 75 seconds.
	f.game(fixGame{id: gameID(1), season: fixSeason, date: day(1), home: teamA, away: teamB,
		homeSOG: 1, awaySOG: 1})
	f.event(gameID(1), 1, "03:75", "shot-on-goal", teamA, shooterA1, 1)
	f.event(gameID(1), 1, "04:00", "shot-on-goal", teamB, shooterB1, 2)
	f.player(shooterA1, "Shooter", "C", time.Time{}, true)
	f.player(shooterB1, "Shooter", "C", time.Time{}, true)
	f.skater(gameID(0), shooterA1, teamA, "C", 0, 0)
	f.skater(gameID(0), shooterB1, teamB, "C", 0, 0)
	store := NewPGStore(f.pool)

	got, err := store.FirstShots(context.Background(), FirstShotQuery{Scope: scope2324()})
	require.NoError(t, err)

	assert.Equal(t, Coverage{
		Cutoff: day(1), FinalGames: 2, EligibleGames: 1, Excluded: []Exclusion{{Reason: ExcludedClockInvalid, Games: 1}},
	}, got.Coverage)
	assert.Equal(t, 0, got.GameFirstShotGoals, "game 0 opens with AAA's 01:00 save, not the shootout goal")

	players, err := store.PlayerFirstShots(context.Background(), PlayerFirstShotQuery{Scope: scope2324()})
	require.NoError(t, err)
	assert.Equal(t, 2, players.Eligible, "game 0 verifies: its shootout shot is not counted")
	assert.Equal(t, 0, players.Goals)
}
