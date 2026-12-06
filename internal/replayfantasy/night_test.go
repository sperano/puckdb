package replayfantasy

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	nightGame  = 2024020033
	otherGame  = 2024020034
	laterGame  = 2024020040
	homeClub   = 30
	awayClub   = 55
	otherClub  = 8
	dressed    = 8478402
	scratched  = 8478403
	elsewhere  = 8478404
	idle       = 8478405
	nightDate  = "2024-10-12"
	nightTeam  = 7
	nightLeag  = 29249
	yahooFirst = 6743
)

func ptr[T any](v T) *T { return &v }

var (
	testGame = Game{ID: nightGame, Season: 20242025, Date: nightDate}
	testTeam = Team{LeagueID: nightLeag, LeagueName: "Pool", TeamID: nightTeam, TeamName: "Mine", Season: 2024}
)

// Each status in turn, the roster's order kept, an other-game player placed
// in the lowest-numbered other game whatever the row order.
func TestClassifyPlacesEachPlayerAgainstTheGame(t *testing.T) {
	roster := []RosterEntry{
		{YahooPlayerID: yahooFirst, Name: "No Match", SelectedPosition: "BN"},
		{YahooPlayerID: yahooFirst + 1, NHLPlayerID: ptr(int64(dressed)), Name: "Dressed", SelectedPosition: "C"},
		{YahooPlayerID: yahooFirst + 2, NHLPlayerID: ptr(int64(scratched)), Name: "Scratched", SelectedPosition: "LW"},
		{YahooPlayerID: yahooFirst + 3, NHLPlayerID: ptr(int64(elsewhere)), Name: "Elsewhere", SelectedPosition: "D"},
		{YahooPlayerID: yahooFirst + 4, NHLPlayerID: ptr(int64(idle)), Name: "Idle", SelectedPosition: "IR"},
	}
	appearances := []Appearance{
		{GameID: laterGame, PlayerID: elsewhere, TeamID: otherClub + 1},
		{GameID: nightGame, PlayerID: dressed, TeamID: homeClub},
		{GameID: otherGame, PlayerID: elsewhere, TeamID: otherClub},
	}
	scratches := []Scratch{{PlayerID: scratched, TeamID: awayClub}}

	night := Classify(testGame, testTeam, roster, appearances, scratches)

	assert.Equal(t, Night{
		Team: testTeam, GameID: nightGame, Date: nightDate, Roster: RosterAvailable,
		Players: []Player{
			{YahooPlayerID: yahooFirst, Name: "No Match", SelectedPosition: "BN", Status: StatusUnmatched},
			{YahooPlayerID: yahooFirst + 1, NHLPlayerID: ptr(int64(dressed)), Name: "Dressed", SelectedPosition: "C",
				Status: StatusInGame, TeamID: ptr(int64(homeClub))},
			{YahooPlayerID: yahooFirst + 2, NHLPlayerID: ptr(int64(scratched)), Name: "Scratched", SelectedPosition: "LW",
				Status: StatusScratched, TeamID: ptr(int64(awayClub))},
			{YahooPlayerID: yahooFirst + 3, NHLPlayerID: ptr(int64(elsewhere)), Name: "Elsewhere", SelectedPosition: "D",
				Status: StatusOtherGame, TeamID: ptr(int64(otherClub)), OtherGameID: ptr(int64(otherGame))},
			{YahooPlayerID: yahooFirst + 4, NHLPlayerID: ptr(int64(idle)), Name: "Idle", SelectedPosition: "IR", Status: StatusNoGame},
		},
	}, night)
}

// A box-score row in this game wins over a scratch row and another game's
// row for the same player.
func TestClassifyPrefersThisGamesBoxScore(t *testing.T) {
	roster := []RosterEntry{{YahooPlayerID: yahooFirst, NHLPlayerID: ptr(int64(dressed))}}
	night := Classify(testGame, testTeam, roster,
		[]Appearance{{GameID: otherGame, PlayerID: dressed, TeamID: otherClub}, {GameID: nightGame, PlayerID: dressed, TeamID: awayClub}},
		[]Scratch{{PlayerID: dressed, TeamID: homeClub}})
	assert.Equal(t, StatusInGame, night.Players[0].Status)
	assert.Equal(t, ptr(int64(awayClub)), night.Players[0].TeamID)
	assert.Nil(t, night.Players[0].OtherGameID)
}

// A scratch from this game wins over a box-score row in another game of the
// date for the same player.
func TestClassifyPrefersThisGamesScratchOverAnotherGame(t *testing.T) {
	roster := []RosterEntry{{YahooPlayerID: yahooFirst, NHLPlayerID: ptr(int64(scratched))}}
	night := Classify(testGame, testTeam, roster,
		[]Appearance{{GameID: otherGame, PlayerID: scratched, TeamID: otherClub}},
		[]Scratch{{PlayerID: scratched, TeamID: awayClub}})
	assert.Equal(t, StatusScratched, night.Players[0].Status)
	assert.Equal(t, ptr(int64(awayClub)), night.Players[0].TeamID)
	assert.Nil(t, night.Players[0].OtherGameID)
}

// No roster row for the date is an unavailable snapshot with no players,
// never an empty roster.
func TestClassifyWithoutRosterIsUnavailable(t *testing.T) {
	night := Classify(testGame, testTeam, nil, []Appearance{{GameID: nightGame, PlayerID: dressed, TeamID: homeClub}}, nil)
	assert.Equal(t, Night{Team: testTeam, GameID: nightGame, Date: nightDate, Roster: RosterUnavailable, Players: []Player{}}, night)
}

func TestGameStartYear(t *testing.T) {
	assert.Equal(t, int32(2024), Game{Season: 20242025}.StartYear())
}
