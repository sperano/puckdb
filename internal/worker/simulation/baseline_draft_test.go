package simulation

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// baselineDraftFixture is a small prior-season pool of four skaters and
// two goalies, ranked as the workflow ranks them.
func baselineDraftFixture(need map[string]int, taken ...int64) DraftPickInput {
	return DraftPickInput{
		DraftPrompt: DraftPromptInput{SlotsRemaining: need},
		RankedSkaters: RankSkaters([]SkaterDraftCandidate{
			{PlayerID: 1, Position: "C", PriorG: 50, PriorA: 60},
			{PlayerID: 2, Position: "D", PriorG: 20, PriorA: 60},
			{PlayerID: 3, Position: "LW", PriorG: 30, PriorA: 30},
			{PlayerID: 4, Position: "D", PriorG: 10, PriorA: 30},
		}),
		RankedGoalies: RankGoalies([]GoalieDraftCandidate{
			{PlayerID: 10, Position: "G", PriorW: 40, PriorGA: 150},
			{PlayerID: 11, Position: "G", PriorW: 30, PriorGA: 120},
		}),
		Taken: taken,
	}
}

func TestBaselineDraftPickTakesTheBestPlayerAtTheGreatestNeed(t *testing.T) {
	in := baselineDraftFixture(map[string]int{"C": 0, "LW": 1, "RW": 0, "D": 2, "G": 1})
	assert.Equal(t, int64(2), BaselineDraftPick(BaselineBestAvailable, in), "D has the greatest need; 2 is the best D")
	assert.Equal(t, int64(2), BaselineDraftPick(BaselineStreamer, in))
}

func TestBaselineDraftPickTakesAGoalieWhenGoalieIsTheGreatestNeed(t *testing.T) {
	in := baselineDraftFixture(map[string]int{"C": 0, "LW": 0, "RW": 0, "D": 0, "G": 2})
	assert.Equal(t, int64(10), BaselineDraftPick(BaselineBestAvailable, in))
}

func TestPuntGoaliesNeverDraftsAGoalie(t *testing.T) {
	in := baselineDraftFixture(map[string]int{"C": 0, "LW": 0, "RW": 0, "D": 1, "G": 2})
	assert.Equal(t, int64(2), BaselineDraftPick(BaselinePuntGoalies, in), "skips the goalie need for the D")

	// No skater need left: the best available skater, never a goalie.
	in = baselineDraftFixture(map[string]int{"G": 2}, 1)
	assert.Equal(t, int64(2), BaselineDraftPick(BaselinePuntGoalies, in))
	assert.Equal(t, int64(10), BaselineDraftPick(BaselineBestAvailable, in))
}

func TestPuntGoaliesDraftsNothingOnceEverySkaterIsTaken(t *testing.T) {
	in := baselineDraftFixture(map[string]int{"G": 2}, 1, 2, 3, 4)
	assert.Equal(t, int64(0), BaselineDraftPick(BaselinePuntGoalies, in))
}

// The pick depends only on the input: the same input picks the same
// player however often it is asked, and the input is left unchanged.
func TestBaselineDraftPickIsRepeatable(t *testing.T) {
	need := map[string]int{"C": 1, "LW": 1, "RW": 0, "D": 1, "G": 1}
	in := baselineDraftFixture(need, 1)
	first := BaselineDraftPick(BaselinePuntGoalies, in)
	for range 10 {
		assert.Equal(t, first, BaselineDraftPick(BaselinePuntGoalies, in))
	}
	assert.Equal(t, map[string]int{"C": 1, "LW": 1, "RW": 0, "D": 1, "G": 1}, need)
}

// A whole snake draft of the fixture pool between a best-available and
// a punt-goalies team, alternating picks, has a known result.
func TestBaselineSnakeDraftOfASmallPool(t *testing.T) {
	cfg := PoolConfig{RosterPositions: map[RosterSlot]int{SlotC: 1, SlotLW: 1, SlotD: 1, SlotG: 1}}
	fixture := baselineDraftFixture(nil)
	lookup := map[int64]DraftablePlayer{}
	for _, s := range fixture.RankedSkaters {
		lookup[s.PlayerID] = s.draftable()
	}
	for _, g := range fixture.RankedGoalies {
		lookup[g.PlayerID] = g.draftable()
	}
	policies := []BaselinePolicy{BaselineBestAvailable, BaselinePuntGoalies}
	picks := [][]int64{nil, nil}
	var taken []int64
	for _, team := range SnakeDraftOrder([]int32{0, 1}, 3) {
		in := fixture
		in.DraftPrompt.SlotsRemaining = computeSlotsRemaining(cfg, picks[team], lookup)
		in.Taken = taken
		pick := BaselineDraftPick(policies[team], in)
		picks[team] = append(picks[team], pick)
		taken = append(taken, pick)
	}
	assert.Equal(t, []int64{1, 4, 10}, picks[0], "C (a four-way need tie goes to C), the last D (no LW left), then G")
	assert.Equal(t, []int64{3, 2, 0}, picks[1], "LW, then D, then nothing: only goalies are left")
}
