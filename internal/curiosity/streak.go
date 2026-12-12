package curiosity

import (
	"fmt"
	"slices"
	"sort"
	"time"
)

// StreaksVersion versions the streak definitions; a stored build of another
// version is rebuilt by the next refresh and not served.
const StreaksVersion = "streaks-v1"

// MinStoredStreakGames is the shortest player streak stored: one-game runs
// are left out of the materialized table.
const MinStoredStreakGames = 2

// StreakKind is the condition every game of a player streak meets.
type StreakKind string

const (
	// StreakPoints: at least one point.
	StreakPoints StreakKind = "points"
	// StreakGoals: at least one goal.
	StreakGoals StreakKind = "goals"
	// StreakAssists: at least one assist.
	StreakAssists StreakKind = "assists"
)

// StreakKinds lists the player streak kinds.
var StreakKinds = []StreakKind{StreakPoints, StreakGoals, StreakAssists}

// validStreakKind refuses an unknown kind.
func validStreakKind(kind StreakKind) error {
	if slices.Contains(StreakKinds, kind) {
		return nil
	}
	return fmt.Errorf("%w: streak kind %q is not points, goals or assists", ErrInvalidQuery, kind)
}

// PlayerStreak is one maximal run of a player's consecutive appearances
// (box-score rows) in one season and game type, each meeting the kind's
// condition. A club game he missed neither extends nor ends it.
type PlayerStreak struct {
	Rank        int
	Season      int
	GameType    GameType
	Kind        StreakKind
	PlayerID    int64
	Name        string
	Position    string
	StartGameID int64
	EndGameID   int64
	StartDate   time.Time
	EndDate     time.Time
	// Games is the length; StatTotal the kind's stat summed over it.
	Games     int
	StatTotal int
	// TeamIDs are the clubs, in order (a traded player's streak continues).
	TeamIDs []int64
	// Censored: a club game inside the streak or next to its ends has no
	// box score, so the player may have played it.
	Censored bool
	// Active: the streak reaches the player's last appearance of a season
	// still open; its length is a lower bound.
	Active bool
}

// clubGame is one final game of one club, and whether it has box-score rows.
type clubGame struct {
	GameID      int64
	Date        time.Time
	TeamID      int64
	HasBoxScore bool
}

// skaterRow is one skater box-score row.
type skaterRow struct {
	PlayerID int64
	GameID   int64
	Date     time.Time
	TeamID   int64
	Position string
	Goals    int
	Assists  int
	Points   int
}

// stat is the row's value of a kind's stat.
func (r skaterRow) stat(kind StreakKind) int {
	switch kind {
	case StreakGoals:
		return r.Goals
	case StreakAssists:
		return r.Assists
	default:
		return r.Points
	}
}

// streakInput is one season and game type's box scores.
type streakInput struct {
	Season     int
	GameType   GameType
	SeasonOpen bool
	ClubGames  []clubGame
	Rows       []skaterRow
}

// gameKey orders games of one player or team: date, then ID.
type gameKey struct {
	date time.Time
	id   int64
}

func (k gameKey) before(o gameKey) bool {
	if !k.date.Equal(o.date) {
		return k.date.Before(o.date)
	}
	return k.id < o.id
}

// missingBoxScores lists, per club, the keys of its games without a box
// score, sorted by date and ID.
type missingBoxScores map[int64][]gameKey

func newMissingBoxScores(games []clubGame) missingBoxScores {
	m := missingBoxScores{}
	for _, g := range games {
		if !g.HasBoxScore {
			m[g.TeamID] = append(m[g.TeamID], gameKey{g.Date, g.GameID})
		}
	}
	for _, keys := range m {
		sort.Slice(keys, func(i, j int) bool { return keys[i].before(keys[j]) })
	}
	return m
}

// between reports whether club teamID has a game without box score strictly
// between from and to; a nil bound is open.
func (m missingBoxScores) between(teamID int64, from, to *gameKey) bool {
	for _, k := range m[teamID] {
		if (from == nil || from.before(k)) && (to == nil || k.before(*to)) {
			return true
		}
	}
	return false
}

// computePlayerStreaks returns every streak of at least
// MinStoredStreakGames of every kind.
func computePlayerStreaks(in streakInput) []PlayerStreak {
	missing := newMissingBoxScores(in.ClubGames)
	byPlayer := map[int64][]skaterRow{}
	for _, r := range in.Rows {
		byPlayer[r.PlayerID] = append(byPlayer[r.PlayerID], r)
	}
	players := make([]int64, 0, len(byPlayer))
	for id := range byPlayer {
		players = append(players, id)
	}
	sort.Slice(players, func(i, j int) bool { return players[i] < players[j] })
	var streaks []PlayerStreak
	for _, id := range players {
		rows := byPlayer[id]
		sort.Slice(rows, func(i, j int) bool {
			return gameKey{rows[i].Date, rows[i].GameID}.before(gameKey{rows[j].Date, rows[j].GameID})
		})
		for _, kind := range StreakKinds {
			streaks = append(streaks, playerRuns(in, missing, rows, kind)...)
		}
	}
	return streaks
}

// playerRuns finds one player's runs of one kind.
func playerRuns(in streakInput, missing missingBoxScores, rows []skaterRow, kind StreakKind) []PlayerStreak {
	var streaks []PlayerStreak
	for i := 0; i < len(rows); {
		if rows[i].stat(kind) <= 0 {
			i++
			continue
		}
		j := i
		for j+1 < len(rows) && rows[j+1].stat(kind) > 0 {
			j++
		}
		if j-i+1 >= MinStoredStreakGames {
			streaks = append(streaks, newPlayerStreak(in, missing, rows, i, j, kind))
		}
		i = j + 1
	}
	return streaks
}

// newPlayerStreak builds the streak of rows[i..j].
func newPlayerStreak(in streakInput, missing missingBoxScores, rows []skaterRow, i, j int, kind StreakKind) PlayerStreak {
	s := PlayerStreak{
		Season: in.Season, GameType: in.GameType, Kind: kind, PlayerID: rows[i].PlayerID,
		Position: rows[i].Position, StartGameID: rows[i].GameID, EndGameID: rows[j].GameID,
		StartDate: rows[i].Date, EndDate: rows[j].Date, Games: j - i + 1,
		Active: j == len(rows)-1 && in.SeasonOpen,
	}
	for k := i; k <= j; k++ {
		s.StatTotal += rows[k].stat(kind)
		if len(s.TeamIDs) == 0 || s.TeamIDs[len(s.TeamIDs)-1] != rows[k].TeamID {
			s.TeamIDs = append(s.TeamIDs, rows[k].TeamID)
		}
	}
	// Every gap from the appearance before the streak to the one after it.
	for k := i - 1; k <= j && !s.Censored; k++ {
		s.Censored = gapMissing(missing, rows, k, k+1)
	}
	return s
}

// gapMissing reports whether a club game without box score lies between
// rows[a] and rows[b] (a < 0: from the season's start; b past the end: to
// its cutoff), for either row's club.
func gapMissing(missing missingBoxScores, rows []skaterRow, a, b int) bool {
	var from, to *gameKey
	var teams []int64
	if a >= 0 {
		from = &gameKey{rows[a].Date, rows[a].GameID}
		teams = append(teams, rows[a].TeamID)
	}
	if b < len(rows) {
		to = &gameKey{rows[b].Date, rows[b].GameID}
		teams = append(teams, rows[b].TeamID)
	}
	for _, team := range teams {
		if missing.between(team, from, to) {
			return true
		}
	}
	return false
}
