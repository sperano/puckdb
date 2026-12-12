package curiosity

import (
	"fmt"
	"sort"
	"time"
)

// FirstShotsVersion versions the first-shot definitions.
const FirstShotsVersion = "first-shots-v1"

// FirstShotSeason is the first season whose play by play holds shots
// (1997-98); every earlier game is excluded as shots_incomplete.
const FirstShotSeason = 19971998

// FirstShotGamesPerTeam is the number of source games listed per team.
const FirstShotGamesPerTeam = 25

// FirstShotQuery asks how often teams score on their first shot of a game.
type FirstShotQuery struct {
	Scope
	// TeamID, when set, keeps that team only.
	TeamID int64
	// Limit is the number of teams listed.
	Limit int
}

func (q FirstShotQuery) normalize() (FirstShotQuery, error) {
	if err := q.Scope.Validate(); err != nil {
		return q, err
	}
	var err error
	q.Limit, err = normalizeLimit(q.Limit)
	return q, err
}

// ShotEvent is one shot on goal or goal of the play by play.
type ShotEvent struct {
	GameID     int64
	Date       time.Time
	Season     int
	TeamID     int64
	Team       string
	OpponentID int64
	Opponent   string
	Period     int
	Clock      string
	ShooterID  int64
	Goal       bool
	sortOrder  int
	eventID    int64
	seconds    int
}

// before is the total event order within a game.
func (e ShotEvent) before(o ShotEvent) bool {
	return eventBefore(
		goalEvent{Period: e.Period, seconds: e.seconds, SortOrder: e.sortOrder, EventID: e.eventID},
		goalEvent{Period: o.Period, seconds: o.seconds, SortOrder: o.sortOrder, EventID: o.eventID})
}

// TeamFirstShots is one team's first-shot record over the scope.
type TeamFirstShots struct {
	Rank   int
	TeamID int64
	// Team is the abbreviation of the team's latest season in scope.
	Team string
	// Games is the denominator: the team's verified games.
	Games int
	// Goals counts the games whose team first shot was a goal.
	Goals int
	Rate  float64
	// SourceGames are the first-shot goals, the earliest first, at most
	// FirstShotGamesPerTeam; MoreGames counts the others.
	SourceGames []ShotEvent
	MoreGames   int
}

// FirstShotAnswer ranks teams by first-shot goals.
type FirstShotAnswer struct {
	Version  string
	Coverage Coverage
	Teams    []TeamFirstShots
	Page     Page
	// GameFirstShotGoals counts the verified games (Coverage.EligibleGames)
	// whose first shot by either team was a goal.
	GameFirstShotGoals int
}

// firstShotSide is one team's shots of one game: how many and its first.
type firstShotSide struct {
	Shots     int
	BadClocks int
	First     ShotEvent
}

// firstShotGame is one final game with each team's shots.
type firstShotGame struct {
	scopeGame
	sides map[int64]firstShotSide
}

// verifyShots returns why a game's shots cannot be read: an invalid clock
// (counted by the query, or a first shot's that parseClock refuses), or a
// team whose play-by-play shot count differs from its header shots
// on goal (or has none).
func verifyShots(g firstShotGame) ExclusionReason {
	for _, side := range []gameSide{g.Home, g.Away} {
		s := g.sides[side.TeamID]
		if s.BadClocks > 0 {
			return ExcludedClockInvalid
		}
		if _, err := parseClock(s.First.Clock); side.Shots > 0 && err != nil {
			return ExcludedClockInvalid
		}
		if side.Shots <= 0 || s.Shots != side.Shots {
			return ExcludedShotsIncomplete
		}
	}
	return ""
}

// teamTally accumulates one team's record.
type teamTally struct {
	TeamFirstShots
	latestSeason int
}

// findFirstShots ranks teams by first-shot goals over verified games.
func findFirstShots(q FirstShotQuery, games []firstShotGame) (FirstShotAnswer, error) {
	counter := newCoverageCounter()
	tallies := map[int64]*teamTally{}
	answer := FirstShotAnswer{Version: FirstShotsVersion}
	for _, g := range games {
		reason := verifyShots(g)
		counter.add(g.Season, g.Date, reason)
		if reason != "" {
			continue
		}
		home, away := g.sides[g.Home.TeamID].First, g.sides[g.Away.TeamID].First
		var err error
		if home.seconds, err = parseClock(home.Clock); err != nil {
			return FirstShotAnswer{}, fmt.Errorf("game %d: %w", g.ID, err)
		}
		if away.seconds, err = parseClock(away.Clock); err != nil {
			return FirstShotAnswer{}, fmt.Errorf("game %d: %w", g.ID, err)
		}
		first := away
		if home.before(away) {
			first = home
		}
		if first.Goal {
			answer.GameFirstShotGoals++
		}
		for _, shot := range []ShotEvent{home, away} {
			if q.TeamID == 0 || shot.TeamID == q.TeamID {
				tallyShot(tallies, g, shot)
			}
		}
	}
	answer.Coverage = counter.coverage()
	answer.Teams, answer.Page = rankTeams(tallies, q.Limit)
	return answer, nil
}

// tallyShot counts one team's first shot of a verified game.
func tallyShot(tallies map[int64]*teamTally, g firstShotGame, shot ShotEvent) {
	t := tallies[shot.TeamID]
	if t == nil {
		t = &teamTally{TeamFirstShots: TeamFirstShots{TeamID: shot.TeamID}}
		tallies[shot.TeamID] = t
	}
	if g.Season >= t.latestSeason {
		t.latestSeason, t.Team = g.Season, shot.Team
	}
	t.Games++
	if !shot.Goal {
		return
	}
	t.Goals++
	if len(t.SourceGames) < FirstShotGamesPerTeam {
		t.SourceGames = append(t.SourceGames, shot)
	} else {
		t.MoreGames++
	}
}

// rankTeams orders teams by first-shot goals, then the smaller team ID.
func rankTeams(tallies map[int64]*teamTally, limit int) ([]TeamFirstShots, Page) {
	teams := make([]TeamFirstShots, 0, len(tallies))
	for _, t := range tallies {
		t.Rate = float64(t.Goals) / float64(t.Games)
		teams = append(teams, t.TeamFirstShots)
	}
	sort.Slice(teams, func(i, j int) bool {
		if teams[i].Goals != teams[j].Goals {
			return teams[i].Goals > teams[j].Goals
		}
		return teams[i].TeamID < teams[j].TeamID
	})
	ranks := competitionRanks(len(teams), func(i, j int) bool { return teams[i].Goals == teams[j].Goals })
	for i := range teams {
		teams[i].Rank = ranks[i]
	}
	n, page := cut(ranks, limit)
	return teams[:n], page
}
