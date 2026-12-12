package curiosity

import (
	"fmt"
	"sort"
	"time"
)

// TeamStreakKind is the condition every game of a team streak meets.
type TeamStreakKind string

const (
	// TeamStreakWins: a win (regulation, overtime or shootout).
	TeamStreakWins TeamStreakKind = "wins"
	// TeamStreakPoints: the team earned a standings point (see earnsPoint).
	TeamStreakPoints TeamStreakKind = "points"
	// TeamStreakRegulationLosses: a loss decided in regulation.
	TeamStreakRegulationLosses TeamStreakKind = "regulation_losses"
	// TeamStreakWinless: no win.
	TeamStreakWinless TeamStreakKind = "winless"
)

// TeamStreakQuery asks for the longest team streaks of a kind.
type TeamStreakQuery struct {
	Scope
	Kind TeamStreakKind
	// TeamID, when set, keeps one team's streaks.
	TeamID int64
	// IncludeActive lists the streaks still running at the cutoff, which
	// are otherwise left out (counted in ActiveLeftOut).
	IncludeActive bool
	Limit         int
}

func (q TeamStreakQuery) normalize() (TeamStreakQuery, error) {
	if err := q.Scope.Validate(); err != nil {
		return q, err
	}
	switch q.Kind {
	case TeamStreakWins, TeamStreakPoints, TeamStreakRegulationLosses, TeamStreakWinless:
	default:
		return q, fmt.Errorf("%w: team streak kind %q is not wins, points, regulation_losses or winless",
			ErrInvalidQuery, q.Kind)
	}
	var err error
	q.Limit, err = normalizeLimit(q.Limit)
	return q, err
}

// TeamStreak is one maximal run of a team's consecutive final games in one
// season and game type, each meeting the kind's condition.
type TeamStreak struct {
	Rank        int
	Season      int
	Kind        TeamStreakKind
	TeamID      int64
	Team        string
	StartGameID int64
	EndGameID   int64
	StartDate   time.Time
	EndDate     time.Time
	Games       int
	// Active: the streak reaches the team's last game of a season still
	// open; its length is a lower bound.
	Active bool
}

// TeamStreakAnswer lists the longest team streaks.
type TeamStreakAnswer struct {
	Version  string
	Coverage Coverage
	Streaks  []TeamStreak
	Page     Page
	// ActiveLeftOut counts the active streaks not listed because the query
	// did not include them.
	ActiveLeftOut int
}

// teamGame is one final game from one team's side.
type teamGame struct {
	key      gameKey
	season   int
	abbrev   string
	result   Result
	decision Decision
}

// meets reports whether a team game meets the kind's condition.
func (g teamGame) meets(gameType GameType, kind TeamStreakKind) bool {
	switch kind {
	case TeamStreakWins:
		return g.result == ResultWin
	case TeamStreakPoints:
		return earnsPoint(gameType, g.season, g.result, g.decision)
	case TeamStreakRegulationLosses:
		return g.result == ResultLoss && g.decision == DecisionRegulation
	default:
		return g.result != ResultWin
	}
}

// findTeamStreaks ranks the team streaks of the scope's games (ordered by
// date and ID); openSeasons are the seasons still being played.
func findTeamStreaks(q TeamStreakQuery, games []scopeGame, openSeasons map[int]bool) TeamStreakAnswer {
	counter := newCoverageCounter()
	type teamSeason struct {
		team   int64
		season int
	}
	byTeam := map[teamSeason][]teamGame{}
	for _, g := range games {
		counter.add(g.Season, g.Date, "")
		for _, side := range [][2]gameSide{{g.Home, g.Away}, {g.Away, g.Home}} {
			own, opp := side[0], side[1]
			if q.TeamID != 0 && own.TeamID != q.TeamID {
				continue
			}
			key := teamSeason{own.TeamID, g.Season}
			byTeam[key] = append(byTeam[key], teamGame{
				key: gameKey{g.Date, g.ID}, season: g.Season, abbrev: own.Abbrev,
				result: teamResult(own.Score, opp.Score), decision: g.Decision,
			})
		}
	}
	var streaks []TeamStreak
	activeLeftOut := 0
	for key, tg := range byTeam {
		for _, s := range teamRuns(q, key.team, tg, openSeasons[key.season]) {
			if s.Active && !q.IncludeActive {
				activeLeftOut++
				continue
			}
			streaks = append(streaks, s)
		}
	}
	sort.Slice(streaks, func(i, j int) bool {
		a, b := streaks[i], streaks[j]
		if a.Games != b.Games {
			return a.Games > b.Games
		}
		if !a.StartDate.Equal(b.StartDate) {
			return a.StartDate.Before(b.StartDate)
		}
		return a.TeamID < b.TeamID
	})
	ranks := competitionRanks(len(streaks), func(i, j int) bool { return streaks[i].Games == streaks[j].Games })
	for i := range streaks {
		streaks[i].Rank = ranks[i]
	}
	n, page := cut(ranks, q.Limit)
	return TeamStreakAnswer{
		Version: StreaksVersion, Coverage: counter.coverage(), Streaks: streaks[:n], Page: page,
		ActiveLeftOut: activeLeftOut,
	}
}

// teamRuns finds one team-season's runs (games in order).
func teamRuns(q TeamStreakQuery, teamID int64, games []teamGame, open bool) []TeamStreak {
	var runs []TeamStreak
	for i := 0; i < len(games); {
		if !games[i].meets(q.GameType, q.Kind) {
			i++
			continue
		}
		j := i
		for j+1 < len(games) && games[j+1].meets(q.GameType, q.Kind) {
			j++
		}
		runs = append(runs, TeamStreak{
			Season: games[i].season, Kind: q.Kind, TeamID: teamID, Team: games[j].abbrev,
			StartGameID: games[i].key.id, EndGameID: games[j].key.id,
			StartDate: games[i].key.date, EndDate: games[j].key.date, Games: j - i + 1,
			Active: open && j == len(games)-1,
		})
		i = j + 1
	}
	return runs
}
