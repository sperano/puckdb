package simulation

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSeededOrderIsAFunctionOfSeedAndDay(t *testing.T) {
	order := func(seed int64, day int) []int32 {
		ids := []int32{11, 12, 13, 14, 15, 16}
		seededOrder(ids, seed, day)
		return ids
	}
	assert.Equal(t, order(42, 3), order(42, 3))
	assert.ElementsMatch(t, []int32{11, 12, 13, 14, 15, 16}, order(42, 3))

	days := map[[6]int32]bool{}
	for day := range 10 {
		days[[6]int32(order(42, day))] = true
	}
	assert.Greater(t, len(days), 1, "the order changes from day to day")
	assert.NotEqual(t, order(42, 0), order(43, 0), "the seed changes the order")
}

// TestSeededOrderGolden pins the mixing: changing it changes every
// seeded pool's daily order, which needs an ExperimentSpecVersion bump.
func TestSeededOrderGolden(t *testing.T) {
	// splitmix64's published first output for state 0 (day 0 adds one
	// increment, which is the generator's first step).
	assert.Equal(t, uint64(0xe220a8397b1dcdaf), daySeed(0, 0))
	ids := []int32{1, 2, 3, 4}
	seededOrder(ids, 7, 2)
	assert.Equal(t, []int32{2, 4, 1, 3}, ids)
}
