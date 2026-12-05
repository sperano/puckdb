package planner

import (
	"errors"
	"fmt"
	"time"
)

// ErrRuleNotStated means a computation needs a rule the league does not
// state in a form the planner reads.
var ErrRuleNotStated = errors.New("league rule not stated")

const hoursPerDay = 24

// FantasyDay returns the fantasy day of an instant, at midnight UTC like
// every other daily date in puckdb.
func (c Constraints) FantasyDay(t time.Time) time.Time {
	year, month, day := t.In(c.DayZone).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// ClaimProcessDate is the fantasy day a waiver claim on a player who went on
// waivers at the instant onWaivers processes, the first day the claimed
// player can start: the waiver period counts from the fantasy day of
// onWaivers. It fails when the league states no waiver period.
func (c Constraints) ClaimProcessDate(onWaivers time.Time) (time.Time, error) {
	if !c.Waivers.Days.Stated {
		return time.Time{}, fmt.Errorf("%w: %s", ErrRuleNotStated, RuleWaiverTime)
	}
	return c.FantasyDay(onWaivers).Add(time.Duration(c.Waivers.Days.Value) * hoursPerDay * time.Hour), nil
}

// AddBudget is how many more players a team may add.
type AddBudget struct {
	// Remaining is the smallest remaining count over the stated limits;
	// meaningful only when Limited.
	Remaining int
	// Limited is true when at least one limit is stated.
	Limited bool
	// Unstated names the limits the league does not state; while it is not
	// empty, Remaining is an upper bound, not the exact budget.
	Unstated []string
}

// RemainingAdds returns the add budget of a team that used seasonAdds adds
// this season and weekAdds this fantasy week. A limit already exceeded
// leaves zero, never a negative count.
func (c Constraints) RemainingAdds(seasonAdds, weekAdds int) AddBudget {
	var budget AddBudget
	for _, limit := range []struct {
		name  string
		limit Limit
		used  int
	}{
		{RuleMaxAdds, c.Acquisitions.Season, seasonAdds},
		{RuleMaxWeeklyAdds, c.Acquisitions.Weekly, weekAdds},
	} {
		if !limit.limit.Stated {
			budget.Unstated = append(budget.Unstated, limit.name)
			continue
		}
		remaining := max(limit.limit.Value-limit.used, 0)
		if !budget.Limited || remaining < budget.Remaining {
			budget.Remaining = remaining
		}
		budget.Limited = true
	}
	return budget
}

// truncateDay drops the time of a date held at midnight UTC.
func truncateDay(t time.Time) time.Time {
	year, month, day := t.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
