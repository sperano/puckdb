package usagechange

import (
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/usagefeature"
)

// clubSchedule lists each club's final game dates, in order.
type clubSchedule map[int64][]time.Time

func newClubSchedule(games []usagefeature.Game) clubSchedule {
	c := clubSchedule{}
	for _, g := range games {
		c[g.HomeTeamID] = append(c[g.HomeTeamID], g.Date)
		c[g.AwayTeamID] = append(c[g.AwayTeamID], g.Date)
	}
	for _, dates := range c {
		slices.SortFunc(dates, time.Time.Compare)
	}
	return c
}

// gamesBetween counts the club's games strictly between two dates.
func (c clubSchedule) gamesBetween(club int64, after, before time.Time) int {
	dates := c[club]
	lo, _ := slices.BinarySearchFunc(dates, after, func(d, t time.Time) int {
		if !d.After(t) {
			return -1
		}
		return 1
	})
	hi, _ := slices.BinarySearchFunc(dates, before, func(d, t time.Time) int {
		if d.Before(t) {
			return -1
		}
		return 1
	})
	return max(hi-lo, 0)
}

// split is a player's windows: baseline games[lo:mid], recent games[mid:].
type split struct {
	lo, mid int
	brk     *Break
}

// skaterBreak returns the break before games[i] (i >= 1), if any: a club
// change, or at least cfg.AbsenceGames club games missed.
func skaterBreak(games []usagefeature.SkaterGameUsage, i int, sched clubSchedule, cfg Config) *Break {
	prev, cur := games[i-1], games[i]
	missed := sched.gamesBetween(cur.TeamID, prev.Date, cur.Date)
	b := &Break{
		FirstGameID: cur.GameID, FirstGameDate: cur.Date, MissedGames: missed,
		FromTeamID: prev.TeamID, ToTeamID: cur.TeamID,
	}
	switch {
	case prev.TeamID != cur.TeamID:
		b.Kind = BreakClubChange
	case missed >= cfg.AbsenceGames:
		b.Kind = BreakAbsence
	default:
		return nil
	}
	return b
}

// skaterSplit takes the last cfg.RecentGames games played as the recent
// window, starting it after the latest break inside it (the games since a
// return or a trade are the new regime), and up to cfg.BaselineGames games
// before it as the baseline, starting after the latest club change inside
// it (an absence does not cut the baseline: missing games is not a role).
func skaterSplit(games []usagefeature.SkaterGameUsage, sched clubSchedule, cfg Config) split {
	n := len(games)
	sp := split{mid: max(n-cfg.RecentGames, 0)}
	for i := n - 1; i >= max(sp.mid, 1); i-- {
		if b := skaterBreak(games, i, sched, cfg); b != nil {
			sp.mid, sp.brk = i, b
			break
		}
	}
	sp.lo = max(sp.mid-cfg.BaselineGames, 0)
	for i := sp.mid - 1; i > sp.lo; i-- {
		if games[i].TeamID != games[i-1].TeamID {
			sp.lo = i
			break
		}
	}
	return sp
}

// goalieSplit takes the club's last cfg.RecentGames games as the recent
// window and up to cfg.BaselineGames before it as the baseline.
func goalieSplit(n int, cfg Config) split {
	mid := max(n-cfg.RecentGames, 0)
	return split{lo: max(mid-cfg.BaselineGames, 0), mid: mid}
}
