package curiosity

import (
	"fmt"
	"sort"
	"time"
)

// MilestonesVersion versions the milestone definitions.
const MilestonesVersion = "milestones-v1"

// MilestoneStat is a career total a milestone counts.
type MilestoneStat string

const (
	// MilestoneGoals counts a skater's goals.
	MilestoneGoals MilestoneStat = "goals"
	// MilestoneAssists counts a skater's assists.
	MilestoneAssists MilestoneStat = "assists"
	// MilestonePoints counts a skater's points.
	MilestonePoints MilestoneStat = "points"
	// MilestoneGames counts a skater's games (box-score rows).
	MilestoneGames MilestoneStat = "games"
	// MilestoneGoalieWins counts a goalie's wins (decision W).
	MilestoneGoalieWins MilestoneStat = "goalie_wins"
	// MilestoneGoalieShutouts counts a goalie's shutouts (see shutoutSQL).
	MilestoneGoalieShutouts MilestoneStat = "goalie_shutouts"
	// MilestoneGoalieGames counts a goalie's appearances (time on ice > 0).
	MilestoneGoalieGames MilestoneStat = "goalie_games"
)

// milestoneDef is how one stat is counted, stepped and verified.
type milestoneDef struct {
	role Role
	// value is the stat of one box-score row s.
	value string
	// step: milestones are the positive multiples of it.
	step int
	// sourceColumn is the season total checked against (in
	// player_season_totals for skaters, club_goalie_stats for goalies).
	sourceColumn string
}

// Milestone steps.
const (
	skaterMilestoneStep  = 100
	goalieWinsStep       = 50
	goalieShutoutsStep   = 10
	goalieGamesStep      = 100
	maxMilestoneMultiple = 40
)

var milestoneDefs = map[MilestoneStat]milestoneDef{
	MilestoneGoals:          {RoleSkater, "s.goals", skaterMilestoneStep, "goals"},
	MilestoneAssists:        {RoleSkater, "s.assists", skaterMilestoneStep, "assists"},
	MilestonePoints:         {RoleSkater, "s.points", skaterMilestoneStep, "points"},
	MilestoneGames:          {RoleSkater, "1", skaterMilestoneStep, "games_played"},
	MilestoneGoalieWins:     {RoleGoalie, "(CASE WHEN s.decision = 'W' THEN 1 ELSE 0 END)", goalieWinsStep, "wins"},
	MilestoneGoalieShutouts: {RoleGoalie, shutoutSQL, goalieShutoutsStep, "shutouts"},
	MilestoneGoalieGames:    {RoleGoalie, "1", goalieGamesStep, "games_played"},
}

// MilestoneStep is the step of a stat's milestones (0 for an unknown stat).
func MilestoneStep(stat MilestoneStat) int { return milestoneDefs[stat].step }

// MilestoneOrder ranks the players who reached one milestone.
type MilestoneOrder string

const (
	// OrderEarliest: by the milestone game's date.
	OrderEarliest MilestoneOrder = "earliest"
	// OrderFastest: by the games played at the milestone, then date.
	OrderFastest MilestoneOrder = "fastest"
	// OrderYoungest: by age at the milestone game.
	OrderYoungest MilestoneOrder = "youngest"
	// OrderOldest: by age at the milestone game, oldest first.
	OrderOldest MilestoneOrder = "oldest"
)

// MilestoneQuery asks who reached a milestone, ranked.
type MilestoneQuery struct {
	GameType GameType
	Stat     MilestoneStat
	// Value is a positive multiple of the stat's step.
	Value int
	// Order defaults to OrderEarliest.
	Order MilestoneOrder
	Limit int
}

func (q MilestoneQuery) normalize() (MilestoneQuery, error) {
	if err := validMilestoneStat(q.GameType, q.Stat); err != nil {
		return q, err
	}
	step := MilestoneStep(q.Stat)
	if q.Value <= 0 || q.Value%step != 0 || q.Value > step*maxMilestoneMultiple {
		return q, fmt.Errorf("%w: %s milestones are multiples of %d up to %d, not %d", ErrInvalidQuery,
			q.Stat, step, step*maxMilestoneMultiple, q.Value)
	}
	switch q.Order {
	case "":
		q.Order = OrderEarliest
	case OrderEarliest, OrderFastest, OrderYoungest, OrderOldest:
	default:
		return q, fmt.Errorf("%w: order %q is not earliest, fastest, youngest or oldest", ErrInvalidQuery, q.Order)
	}
	var err error
	q.Limit, err = normalizeLimit(q.Limit)
	return q, err
}

// validMilestoneStat refuses an unknown game type or stat.
func validMilestoneStat(gameType GameType, stat MilestoneStat) error {
	if gameType != RegularSeason && gameType != Playoffs {
		return fmt.Errorf("%w: game type %q is not %q or %q", ErrInvalidQuery, gameType, RegularSeason, Playoffs)
	}
	if _, ok := milestoneDefs[stat]; !ok {
		return fmt.Errorf("%w: unknown milestone stat %q", ErrInvalidQuery, stat)
	}
	return nil
}

// Milestone is the game in which a player's career total first reached a
// value: the first whose running total is at least the value.
type Milestone struct {
	Rank       int
	PlayerID   int64
	Name       string
	Stat       MilestoneStat
	Value      int
	GameID     int64
	Date       time.Time
	Season     int
	TeamID     int64
	Team       string
	OpponentID int64
	Opponent   string
	// InGame is the stat in that game; Total the career total after it.
	InGame int
	Total  int
	// GamesPlayed is the player's career games in the game type up to and
	// including the milestone game.
	GamesPlayed int
	// AgeDays is the age in days at the game, -1 without a birth date;
	// AgeYears and AgeRemainderDays split it for display.
	AgeDays          int
	AgeYears         int
	AgeRemainderDays int
}

// Verification reasons.
const (
	// UnverifiableTotalsMissing: a season total of the stat is NULL.
	UnverifiableTotalsMissing = "totals_missing"
	// UnverifiableTotalsMismatch: a season's box-score sum differs from its
	// total, or one of the two is missing.
	UnverifiableTotalsMismatch = "totals_mismatch"
)

// Unverifiable is a player whose box scores do not reconcile with his
// season totals: listed, never ranked.
type Unverifiable struct {
	PlayerID int64
	Name     string
	Reason   string
	// Seasons are the seasons that fail.
	Seasons []int
}

// MilestoneAnswer ranks the verified players who reached a milestone.
type MilestoneAnswer struct {
	Version string
	// Cutoff is the latest final game date of the game type.
	Cutoff     time.Time
	Milestones []Milestone
	Page       Page
	// NoBirthDate counts the verified players left out of an age ranking.
	NoBirthDate int
	// Unverifiable lists at most the query's limit; UnverifiableTotal
	// counts them all.
	Unverifiable      []Unverifiable
	UnverifiableTotal int
}

// setAge fills the age fields from a birth date (zero: unknown).
func (m *Milestone) setAge(birth time.Time) {
	if birth.IsZero() {
		m.AgeDays = -1
		return
	}
	m.AgeDays = int(m.Date.Sub(birth).Hours() / hoursPerDay)
	years := m.Date.Year() - birth.Year()
	if !sameMonthDayOrLater(m.Date, birth) {
		years--
	}
	m.AgeYears = years
	m.AgeRemainderDays = int(m.Date.Sub(birth.AddDate(years, 0, 0)).Hours() / hoursPerDay)
}

// hoursPerDay converts durations between dates (UTC, no DST).
const hoursPerDay = 24

// sameMonthDayOrLater reports whether date's month and day are on or after
// birth's.
func sameMonthDayOrLater(date, birth time.Time) bool {
	if date.Month() != birth.Month() {
		return date.Month() > birth.Month()
	}
	return date.Day() >= birth.Day()
}

// rankMilestones orders and ranks the verified milestones.
func rankMilestones(q MilestoneQuery, ms []Milestone) ([]Milestone, Page, int) {
	noBirth := 0
	if q.Order == OrderYoungest || q.Order == OrderOldest {
		kept := ms[:0]
		for _, m := range ms {
			if m.AgeDays < 0 {
				noBirth++
				continue
			}
			kept = append(kept, m)
		}
		ms = kept
	}
	measure := func(m Milestone) int {
		switch q.Order {
		case OrderFastest:
			return m.GamesPlayed
		case OrderYoungest:
			return m.AgeDays
		case OrderOldest:
			return -m.AgeDays
		default:
			return int(m.Date.Unix() / secondsPerDay)
		}
	}
	sort.Slice(ms, func(i, j int) bool {
		a, b := ms[i], ms[j]
		if measure(a) != measure(b) {
			return measure(a) < measure(b)
		}
		if !a.Date.Equal(b.Date) {
			return a.Date.Before(b.Date)
		}
		return a.PlayerID < b.PlayerID
	})
	ranks := competitionRanks(len(ms), func(i, j int) bool { return measure(ms[i]) == measure(ms[j]) })
	for i := range ms {
		ms[i].Rank = ranks[i]
	}
	n, page := cut(ranks, q.Limit)
	return ms[:n], page, noBirth
}

// secondsPerDay turns a date into a day number.
const secondsPerDay = 24 * 60 * 60
