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

// goalieDays are the club games a goalie's windows read (games[kept[k]])
// and, for each, the length of the absence (a run of at least
// cfg.AbsenceGames games not dressed) just before it, else 0 (missed[k]).
type goalieDays struct {
	kept, missed []int
}

// goalieKeptGames leaves out every run of at least cfg.AbsenceGames
// consecutive club games the goalie was not dressed for (injury, an
// assignment): missing games is not a role, so they are no zero starts.
// A shorter run stays: a goalie healthy but not dressed did not start.
// A game whose club box score lists no goalie (not imported) is no game
// missed: it is kept, with its inputs uncovered, and ends a run.
func goalieKeptGames(games []usagefeature.GoalieClubGame, cfg Config) goalieDays {
	var d goalieDays
	keep := func(i, missed int) {
		d.kept, d.missed = append(d.kept, i), append(d.missed, missed)
	}
	missed := 0
	for i := 0; i < len(games); {
		j := i // games[i:j] are not dressed, games[j] (if any) is
		for j < len(games) && games[j].Lineup && !games[j].Dressed {
			j++
		}
		if j-i >= cfg.AbsenceGames {
			missed, i = j-i, j
			continue
		}
		for ; i < j; i++ {
			keep(i, 0)
		}
		if j < len(games) {
			keep(j, missed)
			missed, i = 0, j+1
		}
	}
	return d
}

// goalieSplit splits the kept club games as skaterSplit does a skater's
// games played: the last cfg.RecentGames as the recent window, starting
// after the latest absence inside it, and up to cfg.BaselineGames before
// it as the baseline (a goalie's games are one club's, so no club change).
func goalieSplit(g usagefeature.GoalieSeries, d goalieDays, cfg Config) split {
	n := len(d.kept)
	sp := split{mid: max(n-cfg.RecentGames, 0)}
	for k := n - 1; k >= max(sp.mid, 1); k-- {
		if d.missed[k] >= cfg.AbsenceGames {
			first := g.Games[d.kept[k]]
			sp.mid = k
			sp.brk = &Break{
				Kind: BreakAbsence, FirstGameID: first.GameID, FirstGameDate: first.Date,
				MissedGames: d.missed[k], FromTeamID: g.TeamID, ToTeamID: g.TeamID,
			}
			break
		}
	}
	sp.lo = max(sp.mid-cfg.BaselineGames, 0)
	return sp
}
