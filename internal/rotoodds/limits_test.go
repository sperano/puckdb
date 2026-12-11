package rotoodds

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLimitDayCountsTheWholeDayTheLimitIsReached(t *testing.T) {
	limits := []int64{10, noLimit}
	used := []int64{9, 400}
	open := make([]bool, 2)
	var counted []int

	lost := limitDay(limits, used, open, []int{0, 0, 1}, []int64{1, 1, 1}, func(i int) { counted = append(counted, i) })

	assert.Equal(t, []int{0, 1, 2}, counted, "9 of 10 used at the start of the day: both starts count, past the limit")
	assert.Equal(t, []int64{11, 401}, used)
	assert.Zero(t, lost)
}

func TestLimitDayDropsStartsOfAnExhaustedPosition(t *testing.T) {
	limits := []int64{10, 5}
	used := []int64{11, 4}
	open := make([]bool, 2)
	var counted []int

	lost := limitDay(limits, used, open, []int{0, 1, 0}, []int64{1, 1, 0}, func(i int) { counted = append(counted, i) })

	assert.Equal(t, []int{1}, counted, "the exhausted position counts nothing")
	assert.Equal(t, []int64{11, 5}, used)
	assert.Equal(t, int64(1), lost, "a start of a player who did not play loses no game")
}

func TestRulesPositionAndUsage(t *testing.T) {
	rules := testRules(t, testPerSlot)

	p, ok := rules.position("Util")
	assert.True(t, ok)
	assert.Equal(t, 1, p)
	_, ok = rules.position("BN")
	assert.False(t, ok)
	assert.Equal(t, []int64{164, 82, 82}, rules.positionLimits())
	assert.Equal(t, map[string]int64{"C": 3, "Util": 2, "G": 1}, rules.usageOf([]int64{3, 2, 1}))

	none := testRules(t, 0)
	assert.Equal(t, []int64{noLimit, noLimit, noLimit}, none.positionLimits())
}
