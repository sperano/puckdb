package forecast

import (
	"time"

	"github.com/sperano/puckdb/internal/projection"
)

// Input is the forecast input at cutoff over [from, through]: the games and
// lines before cutoff, and the season's games of the window as schedule.
func (d SeasonData) Input(prior projection.Snapshot, cutoff, from, through time.Time) Input {
	input := Input{Season: d.Season, Cutoff: cutoff, From: from, Through: through, Prior: prior}
	for _, g := range d.Games {
		switch {
		case g.Date.Before(cutoff):
			input.Played = append(input.Played, g)
		case !g.Date.Before(from) && !g.Date.After(through):
			input.Schedule = append(input.Schedule, g)
		}
	}
	for _, g := range d.Skaters {
		if g.Date.Before(cutoff) {
			input.Skaters = append(input.Skaters, g)
		}
	}
	for _, g := range d.Goalies {
		if g.Date.Before(cutoff) {
			input.Goalies = append(input.Goalies, g)
		}
	}
	return input
}

// Holdout is the temporal holdout at cutoff: the forecast of the windowDays
// days from cutoff on, scored by those days' lines.
func (d SeasonData) Holdout(prior projection.Snapshot, cutoff time.Time, windowDays int) HoldoutCase {
	through := cutoff.AddDate(0, 0, windowDays-1)
	c := HoldoutCase{Input: d.Input(prior, cutoff, cutoff, through)}
	inWindow := func(date time.Time) bool { return !date.Before(cutoff) && !date.After(through) }
	for _, g := range d.Skaters {
		if inWindow(g.Date) {
			c.Skaters = append(c.Skaters, g)
		}
	}
	for _, g := range d.Goalies {
		if inWindow(g.Date) {
			c.Goalies = append(c.Goalies, g)
		}
	}
	return c
}

// Cutoffs returns the dates from first through last, every stepDays days.
func Cutoffs(first, last time.Time, stepDays int) []time.Time {
	var cutoffs []time.Time
	if stepDays <= 0 {
		return nil
	}
	for date := first; !date.After(last); date = date.AddDate(0, 0, stepDays) {
		cutoffs = append(cutoffs, date)
	}
	return cutoffs
}
