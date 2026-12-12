package curiosity

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func fsGame(homeSOG, awaySOG int, home, away firstShotSide) firstShotGame {
	g := firstShotGame{
		scopeGame: scopeGame{ID: 1, Season: fixSeason, Date: day(0),
			Home: gameSide{TeamID: teamA, Abbrev: "AAA", Shots: homeSOG},
			Away: gameSide{TeamID: teamB, Abbrev: "BBB", Shots: awaySOG}},
		sides: map[int64]firstShotSide{},
	}
	home.First.TeamID, away.First.TeamID = teamA, teamB
	g.sides[teamA], g.sides[teamB] = home, away
	return g
}

func side(shots int, clock string, goal bool) firstShotSide {
	return firstShotSide{Shots: shots, First: ShotEvent{Period: 1, Clock: clock, Goal: goal}}
}

func TestVerifyShots(t *testing.T) {
	assert.Equal(t, ExclusionReason(""), verifyShots(fsGame(2, 1, side(2, "01:00", false), side(1, "02:00", true))))
	assert.Equal(t, ExcludedShotsIncomplete, verifyShots(fsGame(3, 1, side(2, "01:00", false), side(1, "02:00", true))))
	assert.Equal(t, ExcludedShotsIncomplete, verifyShots(fsGame(0, 0, side(0, "", false), side(0, "", false))),
		"a header without shots verifies nothing")
	bad := side(1, "01:00", false)
	bad.BadClocks = 1
	assert.Equal(t, ExcludedClockInvalid, verifyShots(fsGame(1, 1, bad, side(1, "02:00", false))))
	assert.Equal(t, ExcludedClockInvalid, verifyShots(fsGame(1, 1, side(1, "03:75", false), side(1, "02:00", false))),
		"a first shot clock parseClock refuses excludes the game")
}

func TestFindFirstShotsTeamFilterAndGameFirstShot(t *testing.T) {
	games := []firstShotGame{
		fsGame(2, 1, side(2, "03:00", false), side(1, "02:00", true)),
		fsGame(1, 1, side(1, "01:00", true), side(1, "04:00", false)),
	}
	q, err := FirstShotQuery{Scope: scope2324(), TeamID: teamB}.normalize()
	assert.NoError(t, err)

	got, err := findFirstShots(q, games)

	assert.NoError(t, err)
	assert.Equal(t, 2, got.GameFirstShotGoals, "BBB's 02:00 goal opens game 1, AAA's 01:00 goal game 2")
	if assert.Len(t, got.Teams, 1) {
		assert.Equal(t, []any{teamB, 2, 1, 0.5}, []any{got.Teams[0].TeamID, got.Teams[0].Games, got.Teams[0].Goals, got.Teams[0].Rate})
	}
}

func TestFindFirstShotsCapsSourceGames(t *testing.T) {
	var games []firstShotGame
	for i := 0; i < FirstShotGamesPerTeam+2; i++ {
		games = append(games, fsGame(1, 1, side(1, "01:00", true), side(1, "02:00", false)))
	}
	q, _ := FirstShotQuery{Scope: scope2324(), TeamID: teamA}.normalize()

	got, err := findFirstShots(q, games)

	assert.NoError(t, err)
	assert.Len(t, got.Teams[0].SourceGames, FirstShotGamesPerTeam)
	assert.Equal(t, 2, got.Teams[0].MoreGames)
}

func TestClassifyDebut(t *testing.T) {
	ok := debutRow{Season: fixSeason, HasShot: true, VerifiedGames: 2, PlayerFirstShot: PlayerFirstShot{GamesPlayed: 2}}
	assert.Equal(t, ExclusionReason(""), classifyDebut(ok))
	old := ok
	old.Season = 19961997
	assert.Equal(t, ExcludedBeforeCoverage, classifyDebut(old))
	unverified := ok
	unverified.VerifiedGames = 1
	assert.Equal(t, ExcludedShotsIncomplete, classifyDebut(unverified))
	none := ok
	none.HasShot = false
	assert.Equal(t, ExcludedNoShotYet, classifyDebut(none))
}
