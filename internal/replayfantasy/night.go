// Package replayfantasy builds the fantasy-team night view of the rink
// replay: one Yahoo team's roster snapshot of a game's date, each player
// placed against that game (dressed, scratched, in another game that night,
// in no box score, or with no NHL match). It carries no statistics and no
// score, so the replay page can stay spoiler-free: whatever a player did is
// counted on the page from the timeline's events up to what the viewer has
// seen.
//
// A team is served only to a user linked to it (internal/yahoolink), within
// the instance's Yahoo league allowlist and the game's season (Service). A
// roster snapshot is the exact date's or nothing: a nearby day's roster is
// never shown in its place (see wiki puckdb/replay-timeline.md).
package replayfantasy

import "errors"

// Roster statuses of a Night.
const (
	// RosterAvailable: the team's roster snapshot of the game's date was
	// imported.
	RosterAvailable = "available"
	// RosterUnavailable: no snapshot of that date was imported; Players is
	// empty.
	RosterUnavailable = "unavailable"
)

// Player statuses, in the order Classify tries them.
const (
	// StatusUnmatched: the Yahoo player has no NHL match (players.yahoo_id),
	// so nothing can be said about the game.
	StatusUnmatched = "unmatched"
	// StatusInGame: the player has a box-score row in the game.
	StatusInGame = "in_game"
	// StatusScratched: the player is listed scratched from the game.
	StatusScratched = "scratched"
	// StatusOtherGame: the player has a box-score row in another game of the
	// same date.
	StatusOtherGame = "other_game"
	// StatusNoGame: the player is in no imported box score of that date (no
	// game, or a game whose box score is not imported yet).
	StatusNoGame = "no_game"
)

// ErrGameNotFound is returned for a game ID with no games row.
var ErrGameNotFound = errors.New("game not found")

// ErrTeamNotLinked is returned for a team the user is not linked to, outside
// the instance's league allowlist, or of another season than the game's.
// The three are one error, so a refusal tells nothing about other users'
// teams.
var ErrTeamNotLinked = errors.New("fantasy team is not one of your teams for this game's season")

// Game is what the night view needs of the NHL game.
type Game struct {
	ID     int64
	Season int32
	// Date is the game's date (YYYY-MM-DD), the fantasy day whose roster is
	// read.
	Date string
}

// StartYear is the season's start year (20242025 → 2024), Yahoo's season
// numbering.
func (g Game) StartYear() int32 { return g.Season / seasonYearFactor }

// seasonYearFactor splits a full NHL season ID into its start year.
const seasonYearFactor = 10000

// Team is one Yahoo fantasy team of a league.
type Team struct {
	LeagueID   int32  `json:"leagueId"`
	LeagueName string `json:"leagueName"`
	TeamID     int32  `json:"teamId"`
	TeamName   string `json:"teamName"`
	// Season is the league's season (Yahoo's start year).
	Season int32 `json:"season"`
}

// Night is one team's players against one game.
type Night struct {
	Team    Team     `json:"team"`
	GameID  int64    `json:"gameId"`
	Date    string   `json:"date"`
	Roster  string   `json:"roster"`
	Players []Player `json:"players"`
}

// Player is one rostered player of the night. TeamID is the NHL club of the
// box-score or scratch row (nil otherwise); OtherGameID is set for
// StatusOtherGame.
type Player struct {
	YahooPlayerID    int32  `json:"yahooPlayerId"`
	NHLPlayerID      *int64 `json:"nhlPlayerId"`
	Name             string `json:"name"`
	SelectedPosition string `json:"selectedPosition"`
	Status           string `json:"status"`
	TeamID           *int64 `json:"teamId"`
	OtherGameID      *int64 `json:"otherGameId"`
}

// RosterEntry is one row of the team's roster snapshot.
type RosterEntry struct {
	YahooPlayerID    int32
	NHLPlayerID      *int64
	Name             string
	SelectedPosition string
}

// Appearance is one box-score row of an NHL player in a game of the date.
type Appearance struct {
	GameID   int64
	PlayerID int64
	TeamID   int64
}

// Scratch is one player scratched from the game.
type Scratch struct {
	PlayerID int64
	TeamID   int64
}

// Classify places each roster entry against the game, keeping the roster's
// order. An empty roster is RosterUnavailable: a team always has players, so
// no rows means no snapshot of that date.
func Classify(game Game, team Team, roster []RosterEntry, appearances []Appearance, scratches []Scratch) Night {
	night := Night{Team: team, GameID: game.ID, Date: game.Date, Roster: RosterAvailable, Players: []Player{}}
	if len(roster) == 0 {
		night.Roster = RosterUnavailable
		return night
	}
	inGame, elsewhere := splitAppearances(game.ID, appearances)
	scratched := make(map[int64]int64, len(scratches))
	for _, s := range scratches {
		scratched[s.PlayerID] = s.TeamID
	}
	for _, r := range roster {
		night.Players = append(night.Players, classifyOne(r, inGame, scratched, elsewhere))
	}
	return night
}

// splitAppearances keys the game's box-score rows by player, and the other
// games' by player (the lowest game ID when a player has several, so the
// result does not depend on row order).
func splitAppearances(gameID int64, appearances []Appearance) (inGame map[int64]int64, elsewhere map[int64]Appearance) {
	inGame = map[int64]int64{}
	elsewhere = map[int64]Appearance{}
	for _, a := range appearances {
		if a.GameID == gameID {
			inGame[a.PlayerID] = a.TeamID
			continue
		}
		if prev, ok := elsewhere[a.PlayerID]; !ok || a.GameID < prev.GameID {
			elsewhere[a.PlayerID] = a
		}
	}
	return inGame, elsewhere
}

func classifyOne(r RosterEntry, inGame, scratched map[int64]int64, elsewhere map[int64]Appearance) Player {
	p := Player{YahooPlayerID: r.YahooPlayerID, NHLPlayerID: r.NHLPlayerID, Name: r.Name, SelectedPosition: r.SelectedPosition}
	if r.NHLPlayerID == nil {
		p.Status = StatusUnmatched
		return p
	}
	id := *r.NHLPlayerID
	if team, ok := inGame[id]; ok {
		p.Status, p.TeamID = StatusInGame, &team
		return p
	}
	if team, ok := scratched[id]; ok {
		p.Status, p.TeamID = StatusScratched, &team
		return p
	}
	if a, ok := elsewhere[id]; ok {
		p.Status, p.TeamID, p.OtherGameID = StatusOtherGame, &a.TeamID, &a.GameID
		return p
	}
	p.Status = StatusNoGame
	return p
}

// nhlPlayerIDs lists the roster's NHL player IDs.
func nhlPlayerIDs(roster []RosterEntry) []int64 {
	ids := []int64{}
	for _, r := range roster {
		if r.NHLPlayerID != nil {
			ids = append(ids, *r.NHLPlayerID)
		}
	}
	return ids
}
