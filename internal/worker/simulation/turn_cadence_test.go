package simulation

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseTurnCadence(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]TurnCadence{"": TurnCadenceDaily, "daily": TurnCadenceDaily, "weekly": TurnCadenceWeekly} {
		got, err := ParseTurnCadence(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	_, err := ParseTurnCadence("Weekly")
	require.EqualError(t, err, `invalid turnCadence "Weekly": must be one of daily|weekly`)
}

func TestValidateTurnCadence(t *testing.T) {
	t.Parallel()
	require.NoError(t, ValidateTurnCadence(TurnCadenceWeekly, LineupModeAutopilot))
	require.NoError(t, ValidateTurnCadence(TurnCadenceDaily, LineupModeAgent))
	require.NoError(t, ValidateTurnCadence(TurnCadenceDaily, LineupModeAutopilot))
	require.EqualError(t, ValidateTurnCadence(TurnCadenceWeekly, LineupModeAgent),
		"turnCadence weekly requires lineupMode autopilot (got lineupMode agent)")
}

// A weekly window starting on a Saturday turns on Saturdays: the window
// start and every 7th day after it, also past the Continue-As-New
// threshold (day 30 is no turn day, day 35 is), since days count from
// the window start and not from the run's DayCount.
func TestIsTurnDayWeekly(t *testing.T) {
	t.Parallel()
	cfg := PoolConfig{TurnCadence: TurnCadenceWeekly}
	start := pgDate(t, "2024-10-12") // a Saturday
	var turns []int
	for day := 0; day <= 2*ContinueAsNewDayThreshold; day++ {
		if cfg.IsTurnDay(start, addDays(start, day)) {
			turns = append(turns, day)
		}
	}
	assert.Equal(t, []int{0, 7, 14, 21, 28, 35, 42, 49, 56}, turns)
	next, ok := cfg.NextTurnDate(start, pgtype.Date{})
	assert.True(t, ok)
	assert.Equal(t, pgDate(t, "2024-10-19"), next)
	assert.Equal(t, WeeklyTurnIntervalDays, cfg.TurnIntervalDays())
}

func TestIsTurnDayDaily(t *testing.T) {
	t.Parallel()
	start := pgDate(t, "2024-10-12")
	for _, cfg := range []PoolConfig{{TurnCadence: TurnCadenceDaily}, {}} {
		for day := range WeeklyTurnIntervalDays + 1 {
			assert.True(t, cfg.IsTurnDay(start, addDays(start, day)), "day %d", day)
		}
		next, ok := cfg.NextTurnDate(start, pgtype.Date{})
		assert.True(t, ok)
		assert.Equal(t, pgDate(t, "2024-10-13"), next)
		assert.Equal(t, 1, cfg.TurnIntervalDays())
	}
}

// The next turn is named while it falls on or before the window's last
// day, and not past it: the last turn of a pool has no next one.
func TestNextTurnDateStopsAtLastDay(t *testing.T) {
	t.Parallel()
	cfg := PoolConfig{TurnCadence: TurnCadenceWeekly}
	start := pgDate(t, "2024-10-12")
	next, ok := cfg.NextTurnDate(start, pgDate(t, "2024-10-19"))
	assert.True(t, ok)
	assert.Equal(t, pgDate(t, "2024-10-19"), next)
	next, ok = cfg.NextTurnDate(start, pgDate(t, "2024-10-18"))
	assert.False(t, ok)
	assert.Equal(t, pgtype.Date{}, next)
}

// The window's last day is its end date, or the MaxSeasonDays-th day
// when that comes first; neither bound leaves it invalid.
func TestLastWindowDay(t *testing.T) {
	t.Parallel()
	start := pgDate(t, "2024-10-12")
	end := pgDate(t, "2024-10-31")
	for name, tc := range map[string]struct {
		maxDays int
		end     pgtype.Date
		want    pgtype.Date
	}{
		"end date only":         {0, end, end},
		"cap before end date":   {7, end, pgDate(t, "2024-10-18")},
		"cap after end date":    {60, end, end},
		"cap without end date":  {7, pgtype.Date{}, pgDate(t, "2024-10-18")},
		"neither bounds window": {0, pgtype.Date{}, pgtype.Date{}},
	} {
		cfg := PoolConfig{MaxSeasonDays: tc.maxDays}
		assert.Equal(t, tc.want, cfg.LastWindowDay(start, tc.end), name)
	}
}
