package curiosity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestMilestoneAgeBeforeAndOnTheBirthday(t *testing.T) {
	birth := time.Date(2000, time.March, 10, 0, 0, 0, 0, time.UTC)
	before := Milestone{Date: time.Date(2020, time.March, 9, 0, 0, 0, 0, time.UTC)}
	before.setAge(birth)
	on := Milestone{Date: time.Date(2020, time.March, 10, 0, 0, 0, 0, time.UTC)}
	on.setAge(birth)

	assert.Equal(t, []int{19, 365}, []int{before.AgeYears, before.AgeRemainderDays}, "2019-03-10 to 2020-03-09: leap year")
	assert.Equal(t, []int{20, 0}, []int{on.AgeYears, on.AgeRemainderDays})
	assert.Equal(t, before.AgeDays+1, on.AgeDays)
}

func TestRankMilestonesByOrder(t *testing.T) {
	ms := func() []Milestone {
		return []Milestone{
			{PlayerID: 1, Date: day(5), GamesPlayed: 10, AgeDays: 9000},
			{PlayerID: 2, Date: day(1), GamesPlayed: 12, AgeDays: 8000},
			{PlayerID: 3, Date: day(3), GamesPlayed: 10, AgeDays: 9500},
		}
	}
	ids := func(list []Milestone) []int64 {
		var out []int64
		for _, m := range list {
			out = append(out, m.PlayerID)
		}
		return out
	}
	for order, want := range map[MilestoneOrder][]int64{
		OrderEarliest: {2, 3, 1}, OrderFastest: {3, 1, 2}, OrderYoungest: {2, 1, 3}, OrderOldest: {3, 1, 2},
	} {
		got, _, _ := rankMilestones(MilestoneQuery{Order: order, Limit: DefaultLimit}, ms())
		assert.Equal(t, want, ids(got), order)
	}
	fastest, _, _ := rankMilestones(MilestoneQuery{Order: OrderFastest, Limit: DefaultLimit}, ms())
	assert.Equal(t, []int{1, 1, 3}, []int{fastest[0].Rank, fastest[1].Rank, fastest[2].Rank})
}
