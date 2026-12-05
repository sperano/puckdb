package playerfeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSpanPerGame(t *testing.T) {
	got, ok := Span{GamesPlayed: 4}.PerGame(6)
	assert.True(t, ok)
	assert.InDelta(t, 1.5, got, 1e-12)

	_, ok = Span{}.PerGame(6)
	assert.False(t, ok, "no game, no rate")
}

func TestSkaterPer60(t *testing.T) {
	line := SkaterLine{TOISeconds: 3 * 1200}
	got, ok := line.Per60(2)
	assert.True(t, ok)
	assert.InDelta(t, 2.0, got, 1e-12)

	_, ok = SkaterLine{}.Per60(2)
	assert.False(t, ok, "no time on ice is an unknown rate, not zero")
}

func TestGoalieRates(t *testing.T) {
	line := GoalieLine{TOISeconds: 2 * fullGame, ShotsAgainst: 50, Saves: 46, GoalsAgainst: 4}
	sv, ok := line.SavePercentage()
	assert.True(t, ok)
	assert.InDelta(t, 0.92, sv, 1e-12)
	gaa, ok := line.GoalsAgainstAverage()
	assert.True(t, ok)
	assert.InDelta(t, 2.0, gaa, 1e-12)

	_, ok = GoalieLine{}.SavePercentage()
	assert.False(t, ok)
	_, ok = GoalieLine{}.GoalsAgainstAverage()
	assert.False(t, ok)
}
