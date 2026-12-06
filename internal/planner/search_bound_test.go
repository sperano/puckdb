package planner

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCarryBoundCountsOptionalDropsOfNegativeValuePlayers(t *testing.T) {
	tests := []struct {
		name      string
		values    []float64
		remaining int
		open      int
		cheapest  float64
		want      float64
	}{
		// With an open seat, adding a value-1 player and dropping a value
		// -2 one raises the carry by 3.
		{"open seat, negative drop", []float64{1}, 1, 1, -2, 3},
		{"open seat, positive cheapest stays optional", []float64{1}, 1, 1, 0.5, 1},
		{"full roster, the drop is required", []float64{1}, 1, 0, 0.5, 0.5},
		{"full roster, negative drop", []float64{1}, 1, 0, -2, 3},
		{"second add past the open seat", []float64{2, 1}, 2, 1, -1, 3 + 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.InDelta(t, tt.want, carryBound(tt.values, tt.remaining, tt.open, tt.cheapest), valueEpsilon)
		})
	}
}
