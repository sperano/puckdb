package simulation

import (
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
)

// TurnCadence is the value stored in sim_pools.turn_cadence (wiki
// puckdb/simulation.md > "Turn cadence").
type TurnCadence string

const (
	// TurnCadenceDaily — every agent gets a ManageRoster turn every
	// calendar day of the window. Default.
	TurnCadenceDaily TurnCadence = "daily"
	// TurnCadenceWeekly — agents get a turn on the window's first day
	// and every WeeklyTurnIntervalDays-th day after it; waivers, the
	// lineup autopilot, stats and standings still run every day.
	// Requires LineupModeAutopilot: nobody would set the lineups
	// between turns otherwise.
	TurnCadenceWeekly TurnCadence = "weekly"
)

// WeeklyTurnIntervalDays is the number of calendar days between two
// turns of a TurnCadenceWeekly pool.
const WeeklyTurnIntervalDays = 7

// dailyTurnIntervalDays is the number of calendar days between two turns
// of a TurnCadenceDaily pool.
const dailyTurnIntervalDays = 1

// ParseTurnCadence accepts the stored and GraphQL/YAML labels. Empty
// input (an omitted field) is TurnCadenceDaily.
func ParseTurnCadence(s string) (TurnCadence, error) {
	switch TurnCadence(s) {
	case "", TurnCadenceDaily:
		return TurnCadenceDaily, nil
	case TurnCadenceWeekly:
		return TurnCadenceWeekly, nil
	default:
		return TurnCadenceDaily, fmt.Errorf("invalid turnCadence %q: must be one of %s|%s",
			s, TurnCadenceDaily, TurnCadenceWeekly)
	}
}

// ValidateTurnCadence rejects a cadence the lineup mode cannot support:
// a weekly pool needs the lineup autopilot, since its agents are not
// there to set the lineups between their turns.
func ValidateTurnCadence(cadence TurnCadence, mode LineupMode) error {
	if cadence == TurnCadenceWeekly && mode != LineupModeAutopilot {
		return fmt.Errorf("turnCadence %s requires lineupMode %s (got lineupMode %s)",
			TurnCadenceWeekly, LineupModeAutopilot, mode)
	}
	return nil
}

// Weekly reports whether the pool's agents get a turn once a week
// rather than every day.
func (c PoolConfig) Weekly() bool {
	return c.TurnCadence == TurnCadenceWeekly
}

// TurnIntervalDays is the number of calendar days between two of the
// pool's agent turns.
func (c PoolConfig) TurnIntervalDays() int {
	if c.Weekly() {
		return WeeklyTurnIntervalDays
	}
	return dailyTurnIntervalDays
}

// IsTurnDay reports whether the agents get a ManageRoster turn on
// simDate. Days are counted from windowStart, the window's first day
// (not SimPoolWorkflowInput.DayCount, which resets at Continue-As-New),
// so a weekly pool's turns fall on the window's first day and every
// WeeklyTurnIntervalDays-th day after it whatever the weekday.
func (c PoolConfig) IsTurnDay(windowStart, simDate pgtype.Date) bool {
	return daysElapsed(windowStart, simDate)%c.TurnIntervalDays() == 0
}

// LastWindowDay is the last day the day loop runs: windowEnd, or the
// window's MaxSeasonDays-th day when that comes first. Invalid when
// neither bounds the window.
func (c PoolConfig) LastWindowDay(windowStart, windowEnd pgtype.Date) pgtype.Date {
	last := windowEnd
	if c.MaxSeasonDays > 0 && windowStart.Valid {
		capped := addDays(windowStart, c.MaxSeasonDays-1)
		if !last.Valid || capped.Time.Before(last.Time) {
			last = capped
		}
	}
	return last
}

// NextTurnDate is the date of the pool's turn after the one on simDate.
// ok is false when that date is after lastDay (the window's last day,
// LastWindowDay; an invalid one bounds nothing): the turn on simDate is
// then the pool's last.
func (c PoolConfig) NextTurnDate(simDate, lastDay pgtype.Date) (next pgtype.Date, ok bool) {
	next = addDays(simDate, c.TurnIntervalDays())
	if lastDay.Valid && next.Time.After(lastDay.Time) {
		return pgtype.Date{}, false
	}
	return next, true
}
