package trade

import (
	"time"

	"github.com/sperano/puckdb/internal/planner"
)

// gameIndex holds each club's playable game days, one per game.
type gameIndex map[int64][]time.Time

func indexGames(games []planner.Game) gameIndex {
	index := gameIndex{}
	seen := map[int64]bool{}
	for _, game := range games {
		if !game.Playable || seen[game.ID] {
			continue
		}
		seen[game.ID] = true
		day := truncateDay(game.Day)
		index[game.HomeTeamID] = append(index[game.HomeTeamID], day)
		index[game.AwayTeamID] = append(index[game.AwayTeamID], day)
	}
	return index
}

// count is the club's playable games from from to to; 0 for an unknown club
// (0) or an empty range.
func (g gameIndex) count(club int64, from, to time.Time) int {
	if club == 0 {
		return 0
	}
	n := 0
	for _, day := range g[club] {
		if !day.Before(from) && !day.After(to) {
			n++
		}
	}
	return n
}

// horizon sizes the horizon and flags the days past the imported schedule.
func (b *builder) horizon() Horizon {
	h := Horizon{From: truncateDay(b.in.From), To: truncateDay(b.in.To)}
	h.Days = dayCount(h.From, h.To)
	end := b.scheduleEnd()
	switch {
	case end.IsZero():
		h.UnscheduledDays = h.Days
	case end.Before(h.To):
		h.UnscheduledDays = dayCount(laterDay(end.AddDate(0, 0, 1), h.From), h.To)
	}
	if h.UnscheduledDays > 0 {
		b.unknown(ProblemScheduleUnknown, 0, 0, "the imported schedule ends %s; the games of %d of the horizon's %d days are unknown",
			scheduleEndText(end), h.UnscheduledDays, h.Days)
	}
	return h
}

// gamesOn counts the club's games from from to to within the imported
// schedule: none when no schedule is imported.
func (b *builder) gamesOn(club int64, from, to time.Time) int {
	end := b.scheduleEnd()
	if end.IsZero() {
		return 0
	}
	return b.games.count(club, from, earlierDay(to, end))
}

func (b *builder) scheduleEnd() time.Time {
	if b.in.ScheduledThrough.IsZero() {
		return time.Time{}
	}
	return truncateDay(b.in.ScheduledThrough)
}

func scheduleEndText(end time.Time) string {
	if end.IsZero() {
		return "before the horizon (none imported)"
	}
	return "on " + end.Format(time.DateOnly)
}

// truncateDay drops the time of a date held at midnight UTC.
func truncateDay(t time.Time) time.Time {
	year, month, day := t.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func laterDay(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlierDay(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
