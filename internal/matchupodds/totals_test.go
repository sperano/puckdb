package matchupodds

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
)

func TestTotalsOfReadsEveryComponentOfItsKind(t *testing.T) {
	for _, tt := range []struct {
		kind       projection.PlayerKind
		components map[projection.Stat]Component
	}{
		{projection.PlayerKindSkater, skaterComponents},
		{projection.PlayerKindGoalie, goalieComponents},
	} {
		var line forecast.Line
		want := Totals{}
		value := int32(1)
		for stat, c := range tt.components {
			require.True(t, line.Set(stat, value), "%s is a Line statistic", stat)
			want[c] = int64(value)
			value++
		}
		assert.Equal(t, want, TotalsOf(tt.kind, line), tt.kind)

		got := want
		got.AddLine(tt.kind, line)
		for c := range got {
			assert.Equal(t, 2*want[c], got[c], "%s component %d accumulates", tt.kind, c)
		}
	}
}

func TestTotalsOfIgnoresTheOtherKindsStatistics(t *testing.T) {
	var line forecast.Line
	require.True(t, line.Set(projection.StatGoals, 2))
	require.True(t, line.Set(projection.StatSaves, 30))

	skater := TotalsOf(projection.PlayerKindSkater, line)
	goalie := TotalsOf(projection.PlayerKindGoalie, line)

	assert.Equal(t, int64(2), skater[Goals])
	assert.Zero(t, skater[Saves])
	assert.Equal(t, int64(30), goalie[Saves])
	assert.Zero(t, goalie[Goals])
}
