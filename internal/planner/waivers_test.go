package planner

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func day(month time.Month, d int) time.Time {
	return time.Date(2026, month, d, 0, 0, 0, 0, time.UTC)
}

func TestClaimProcessDateCountsFromTheFantasyDay(t *testing.T) {
	tests := []struct {
		name      string
		onWaivers time.Time
		want      time.Time
	}{
		{"afternoon UTC is the same Pacific day", time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC), day(12, 9)},
		{"20:00 PST is the previous UTC day's fantasy day", time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"midnight UTC is the previous fantasy day", day(12, 30), day(12, 31)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := testConstraints(t)

			got, err := c.ClaimProcessDate(tt.onWaivers)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestClaimProcessDateWithZeroDayWaivers(t *testing.T) {
	c := testConstraints(t)
	c.Waivers.Days = Limit{Value: 0, Stated: true}

	got, err := c.ClaimProcessDate(time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)) // 22:00 PST Dec 7

	require.NoError(t, err)
	assert.Equal(t, day(12, 7), got)
}

func TestClaimProcessDateNeedsAStatedPeriod(t *testing.T) {
	c := testConstraints(t)
	c.Waivers.Days = Limit{}

	_, err := c.ClaimProcessDate(day(12, 7))

	require.ErrorIs(t, err, ErrRuleNotStated)
	assert.Equal(t, "league rule not stated: waiver_time", err.Error())
}

func TestRemainingAdds(t *testing.T) {
	tests := []struct {
		name                 string
		season, weekly       Limit
		seasonUsed, weekUsed int
		want                 AddBudget
	}{
		{"weekly limit binds", Limit{50, true}, Limit{4, true}, 10, 1, AddBudget{Remaining: 3, Limited: true}},
		{"season limit binds", Limit{50, true}, Limit{4, true}, 49, 0, AddBudget{Remaining: 1, Limited: true}},
		{"exceeded limit leaves zero", Limit{50, true}, Limit{4, true}, 52, 0, AddBudget{Remaining: 0, Limited: true}},
		{"zero-add limit", Limit{50, true}, Limit{0, true}, 0, 0, AddBudget{Remaining: 0, Limited: true}},
		{"unstated weekly limit is an upper bound", Limit{50, true}, Limit{}, 45, 3,
			AddBudget{Remaining: 5, Limited: true, Unstated: []string{RuleMaxWeeklyAdds}}},
		{"no limit stated", Limit{}, Limit{}, 45, 3,
			AddBudget{Unstated: []string{RuleMaxAdds, RuleMaxWeeklyAdds}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := testConstraints(t)
			c.Acquisitions = AcquisitionLimits{Season: tt.season, Weekly: tt.weekly}

			assert.Equal(t, tt.want, c.RemainingAdds(tt.seasonUsed, tt.weekUsed))
		})
	}
}

func TestAvailabilityFromYahoo(t *testing.T) {
	tests := []struct {
		status    string
		known     bool
		want      Availability
		canPlay   bool
		uncertain bool
	}{
		{"", true, AvailableHealthy, true, false},
		{"DTD", true, AvailableDayToDay, true, true},
		{"O", true, AvailableOut, false, false},
		{"IR", true, AvailableInjuredReserve, false, false},
		{"IR-LT", true, AvailableInjuredReserve, false, false},
		{"IR-NR", true, AvailableInjuredReserve, false, false},
		{"NA", true, AvailableNotActive, false, false},
		{"SUSP", true, AvailableSuspended, false, false},
		{"GTD", true, AvailableUnknown, true, true},
		{"", false, AvailableUnknown, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.status+"/"+string(tt.want), func(t *testing.T) {
			got := AvailabilityFromYahoo(tt.status, tt.known)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.canPlay, got.CanPlay())
			assert.Equal(t, tt.uncertain, got.Uncertain())
		})
	}
}

func TestWeekStartIsTheMondayOnOrBefore(t *testing.T) {
	assert.Equal(t, day(12, 7), weekStart(day(12, 7)))  // Monday
	assert.Equal(t, day(12, 7), weekStart(day(12, 13))) // Sunday
	assert.Equal(t, day(11, 30), weekStart(day(12, 6))) // Sunday before
}
