package curiosity

import (
	"fmt"
	"sort"
	"time"
)

// ComebacksVersion versions the comeback definitions.
const ComebacksVersion = "comebacks-v1"

// Comeback query bounds.
const (
	// MaxComebackDeficit is the largest deficit a query may ask for.
	MaxComebackDeficit = 10
	// minEnteringPeriod is the first period a deficit can be entered with
	// (the score after the first).
	minEnteringPeriod = 2
	// maxEnteringPeriod is the last: entering the first overtime.
	maxEnteringPeriod = 4
)

// ComebackOutcome is the result a comeback must end with.
type ComebackOutcome string

const (
	// ComebackWin: any win, its decision reported.
	ComebackWin ComebackOutcome = "win"
	// ComebackPoint: a win, a tie, or an overtime or shootout loss in a
	// season awarding a point for it.
	ComebackPoint ComebackOutcome = "point"
)

// ComebackQuery asks for the games a team won (or took a point from) after
// trailing.
type ComebackQuery struct {
	Scope
	// MinDeficit is the smallest deficit overcome, 1..MaxComebackDeficit.
	MinDeficit int
	// EnteringPeriod, when set (2..4), measures the deficit entering that
	// period (the score at the end of the one before) instead of the
	// largest deficit of the game.
	EnteringPeriod int
	// Outcome defaults to ComebackWin.
	Outcome ComebackOutcome
	// TeamID, when set, keeps only that team's comebacks.
	TeamID int64
	Limit  int
}

// normalize applies the defaults and validates the query.
func (q ComebackQuery) normalize() (ComebackQuery, error) {
	if err := q.Scope.Validate(); err != nil {
		return q, err
	}
	if q.MinDeficit < 1 || q.MinDeficit > MaxComebackDeficit {
		return q, fmt.Errorf("%w: deficit %d is outside 1-%d", ErrInvalidQuery, q.MinDeficit, MaxComebackDeficit)
	}
	if q.EnteringPeriod != 0 && (q.EnteringPeriod < minEnteringPeriod || q.EnteringPeriod > maxEnteringPeriod) {
		return q, fmt.Errorf("%w: entering period %d is outside %d-%d", ErrInvalidQuery,
			q.EnteringPeriod, minEnteringPeriod, maxEnteringPeriod)
	}
	switch q.Outcome {
	case "":
		q.Outcome = ComebackWin
	case ComebackWin, ComebackPoint:
	default:
		return q, fmt.Errorf("%w: outcome %q is not %q or %q", ErrInvalidQuery, q.Outcome, ComebackWin, ComebackPoint)
	}
	var err error
	q.Limit, err = normalizeLimit(q.Limit)
	return q, err
}

// Comeback is one team's comeback in one game.
type Comeback struct {
	Rank       int
	GameID     int64
	Date       time.Time
	Season     int
	TeamID     int64
	Team       string
	OpponentID int64
	Opponent   string
	// Deficit is the deficit overcome; DeficitPeriod and DeficitClock
	// (MM:SS into the period) locate the goal that first made it. For a
	// deficit entering a period, DeficitPeriod is the period that ended
	// with it and DeficitClock is empty.
	Deficit       int
	DeficitPeriod int
	DeficitClock  string
	Result        Result
	Decision      Decision
	TeamScore     int
	OpponentScore int
	// deficitSeconds orders deficits of one period: earlier = more time
	// remaining.
	deficitSeconds int
}

// ComebackAnswer lists the comebacks of a query, ranked.
type ComebackAnswer struct {
	Version   string
	Coverage  Coverage
	Comebacks []Comeback
	Page      Page
}

// comebackSide is one team of a comeback game.
type comebackSide struct {
	TeamID int64
	Abbrev string
	Score  int
}

// comebackGame is one final game with its timed goal events.
type comebackGame struct {
	ID            int64
	Season        int
	Date          time.Time
	Decision      Decision
	Home, Away    comebackSide
	HasPlayByPlay bool
	Goals         []goalEvent
}

// goalEvent is one timed (not shootout) goal of the play by play.
type goalEvent struct {
	Period    int
	Clock     string
	SortOrder int
	EventID   int64
	// TeamID is the scoring team; 0 when the event names none.
	TeamID  int64
	seconds int
}

// findComebacks ranks the comebacks of games and counts their coverage.
func findComebacks(q ComebackQuery, games []comebackGame) ComebackAnswer {
	counter := newCoverageCounter()
	var found []Comeback
	for _, g := range games {
		goals, reason := checkGoals(g)
		counter.add(g.Season, g.Date, reason)
		if reason != "" {
			continue
		}
		for _, side := range []bool{true, false} {
			if c, ok := sideComeback(q, g, goals, side); ok {
				found = append(found, c)
			}
		}
	}
	sortComebacks(found)
	ranks := competitionRanks(len(found), func(i, j int) bool { return sameDeficit(found[i], found[j]) })
	for i := range found {
		found[i].Rank = ranks[i]
	}
	n, page := cut(ranks, q.Limit)
	return ComebackAnswer{Version: ComebacksVersion, Coverage: counter.coverage(), Comebacks: found[:n], Page: page}
}

// checkGoals returns the game's goals in event order, or why it cannot be
// read: no play by play, a clock that is not MM:SS, or goals that do not
// add up to the final score per team (the shootout winner's added goal
// left out).
func checkGoals(g comebackGame) ([]goalEvent, ExclusionReason) {
	if !g.HasPlayByPlay {
		return nil, ExcludedNoPlayByPlay
	}
	goals := make([]goalEvent, len(g.Goals))
	var home, away int
	for i, e := range g.Goals {
		secs, err := parseClock(e.Clock)
		if err != nil {
			return nil, ExcludedClockInvalid
		}
		e.seconds = secs
		goals[i] = e
		switch e.TeamID {
		case g.Home.TeamID:
			home++
		case g.Away.TeamID:
			away++
		default:
			return nil, ExcludedGoalsIncomplete
		}
	}
	wantHome, wantAway := g.Home.Score, g.Away.Score
	if g.Decision == DecisionShootout {
		if wantHome > wantAway {
			wantHome--
		} else {
			wantAway--
		}
	}
	if home != wantHome || away != wantAway {
		return nil, ExcludedGoalsIncomplete
	}
	sort.Slice(goals, func(i, j int) bool { return eventBefore(goals[i], goals[j]) })
	return goals, ""
}

// eventBefore is the total event order: period, clock, sort order, event ID.
func eventBefore(a, b goalEvent) bool {
	if a.Period != b.Period {
		return a.Period < b.Period
	}
	if a.seconds != b.seconds {
		return a.seconds < b.seconds
	}
	if a.SortOrder != b.SortOrder {
		return a.SortOrder < b.SortOrder
	}
	return a.EventID < b.EventID
}

// sideComeback measures one team's deficit and returns its comeback when
// the query's deficit and outcome are met.
func sideComeback(q ComebackQuery, g comebackGame, goals []goalEvent, home bool) (Comeback, bool) {
	own, opp := g.Home, g.Away
	if !home {
		own, opp = g.Away, g.Home
	}
	if q.TeamID != 0 && q.TeamID != own.TeamID {
		return Comeback{}, false
	}
	c := Comeback{
		GameID: g.ID, Date: g.Date, Season: g.Season, TeamID: own.TeamID, Team: own.Abbrev,
		OpponentID: opp.TeamID, Opponent: opp.Abbrev, Decision: g.Decision,
		TeamScore: own.Score, OpponentScore: opp.Score, Result: teamResult(own.Score, opp.Score),
	}
	if q.EnteringPeriod != 0 {
		c.Deficit, c.DeficitPeriod = deficitEntering(goals, own.TeamID, q.EnteringPeriod), q.EnteringPeriod-1
	} else {
		maxDeficit(&c, goals, own.TeamID)
	}
	if c.Deficit < q.MinDeficit {
		return Comeback{}, false
	}
	if q.Outcome == ComebackWin && c.Result != ResultWin {
		return Comeback{}, false
	}
	if q.Outcome == ComebackPoint && !earnsPoint(q.GameType, g.Season, c.Result, g.Decision) {
		return Comeback{}, false
	}
	return c, true
}

// maxDeficit sets the largest deficit after any goal and the goal that
// first reached it.
func maxDeficit(c *Comeback, goals []goalEvent, teamID int64) {
	diff := 0
	for _, e := range goals {
		if e.TeamID == teamID {
			diff--
		} else {
			diff++
		}
		if diff > c.Deficit {
			c.Deficit, c.DeficitPeriod, c.deficitSeconds = diff, e.Period, e.seconds
			c.DeficitClock = formatClock(e.seconds)
		}
	}
}

// deficitEntering is the team's deficit at the end of period-1 (0 when it
// did not trail).
func deficitEntering(goals []goalEvent, teamID int64, period int) int {
	diff := 0
	for _, e := range goals {
		if e.Period >= period {
			break
		}
		if e.TeamID == teamID {
			diff--
		} else {
			diff++
		}
	}
	return max(diff, 0)
}

// sortComebacks orders by deficit overcome, then the earlier deficit
// (period, then clock), then the earlier date, then the smaller team ID.
func sortComebacks(cs []Comeback) {
	sort.SliceStable(cs, func(i, j int) bool {
		a, b := cs[i], cs[j]
		if !sameDeficit(a, b) {
			if a.Deficit != b.Deficit {
				return a.Deficit > b.Deficit
			}
			if a.DeficitPeriod != b.DeficitPeriod {
				return a.DeficitPeriod < b.DeficitPeriod
			}
			return a.deficitSeconds < b.deficitSeconds
		}
		if !a.Date.Equal(b.Date) {
			return a.Date.Before(b.Date)
		}
		if a.TeamID != b.TeamID {
			return a.TeamID < b.TeamID
		}
		return a.GameID < b.GameID
	})
}

// sameDeficit reports whether two comebacks share a rank.
func sameDeficit(a, b Comeback) bool {
	return a.Deficit == b.Deficit && a.DeficitPeriod == b.DeficitPeriod && a.deficitSeconds == b.deficitSeconds
}
