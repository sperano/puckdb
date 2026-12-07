package forecast

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func fxDressed(assists, goals float64) dressedSkater {
	return dressedSkater{assists: assists, goals: goals}
}

func TestAssistSlotProbabilitySolvesExpectedAssistsPerGoal(t *testing.T) {
	tests := []struct {
		name    string
		dressed []dressedSkater
		perGoal float64 // expected assists per goal
		slot    float64
	}{
		{"no assist weight", []dressedSkater{fxDressed(0, 2), fxDressed(0, 1)}, 0, 0},
		{"no expected goals", []dressedSkater{fxDressed(3, 0)}, 0, 0},
		{"no skaters", nil, 0, 0},
		{"two assists per goal fill both slots", []dressedSkater{fxDressed(4, 1), fxDressed(4, 1)}, 2, 1},
		{"above two is capped", []dressedSkater{fxDressed(10, 1), fxDressed(5, 1)}, 2, 1},
		{"half an assist per goal", []dressedSkater{fxDressed(1, 1), fxDressed(0, 1)}, 0.5, (math.Sqrt(3) - 1) / 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			slot := assistSlotProbability(tc.dressed)
			require.InDelta(t, tc.slot, slot, 1e-12)
			require.InDelta(t, tc.perGoal, slot*(1+slot), 1e-12, "a goal's expected assists r(1+r)")
		})
	}
}

func TestPickAssisterNeverPicksTheScorerOrTheFirstAssister(t *testing.T) {
	dressed := []dressedSkater{fxDressed(1, 0), fxDressed(1, 0), fxDressed(1, 0)}
	s := newSampler(1, 0)
	seen := map[int]bool{}
	for range 200 {
		first := pickAssister(s, dressed, 1, 0, -1)
		require.Contains(t, []int{1, 2}, first)
		seen[first] = true
		second := pickAssister(s, dressed, 1, 0, first)
		require.NotEqual(t, 0, second)
		require.NotEqual(t, first, second)
		require.Equal(t, 3-first, second, "the only skater left")
	}
	require.Len(t, seen, 2, "equal weights reach both teammates")
}

func TestPickAssisterWeighsByAssistRate(t *testing.T) {
	dressed := []dressedSkater{fxDressed(1, 0), fxDressed(9, 0), fxDressed(1, 0)}
	s := newSampler(1, 0)
	heavy := 0
	const picks = 2000
	for range picks {
		if pickAssister(s, dressed, 1, 0, -1) == 1 {
			heavy++
		}
	}
	require.InDelta(t, 0.9, float64(heavy)/picks, 0.03)
}

func TestPickAssisterReturnsNoneWithoutAnEligibleTeammate(t *testing.T) {
	s := newSampler(1, 0)
	tests := []struct {
		name    string
		dressed []dressedSkater
		slot    float64
		scorer  int
		first   int
	}{
		{"scorer alone", []dressedSkater{fxDressed(1, 1)}, 1, 0, -1},
		{"scorer and first assister only", []dressedSkater{fxDressed(1, 1), fxDressed(1, 0)}, 1, 0, 1},
		{"teammates have no assist weight", []dressedSkater{fxDressed(1, 1), fxDressed(0, 0), fxDressed(0, 0)}, 1, 0, -1},
		{"the slot stays empty", []dressedSkater{fxDressed(1, 1), fxDressed(1, 0)}, 0, 0, -1},
		{"nobody dressed", nil, 1, 0, -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for range 20 {
				require.Equal(t, -1, pickAssister(s, tc.dressed, tc.slot, tc.scorer, tc.first))
			}
		})
	}
}
