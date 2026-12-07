package forecast

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

func TestLineValue(t *testing.T) {
	var l Line
	l[lineGoals] = 3
	l[lineGamesStarted] = 5
	l[lineSaves] = 27

	tests := []struct {
		stat projection.Stat
		want int32
		ok   bool
	}{
		{projection.StatGoals, 3, true},
		{projection.StatGamesStarted, 5, true},
		{projection.StatSaves, 27, true},
		{projection.StatAssists, 0, true},
		{projection.StatSavePercentage, 0, false},
		{projection.StatGoalsAgainstAvg, 0, false},
		{projection.Stat("unknown"), 0, false},
	}
	for _, tt := range tests {
		got, ok := l.Value(tt.stat)
		require.Equal(t, tt.ok, ok, tt.stat)
		require.Equal(t, tt.want, got, tt.stat)
	}
}

func TestLineValueMapsEveryIndexToItsOwnStat(t *testing.T) {
	seen := map[projection.Stat]bool{}
	for i := range lineStatCount {
		var l Line
		l[i] = 9
		got, ok := l.Value(lineStats[i])
		require.True(t, ok)
		require.Equal(t, int32(9), got, "index %d", i)
		require.False(t, seen[lineStats[i]], "duplicate stat %s", lineStats[i])
		seen[lineStats[i]] = true
	}
}

func TestLineAdd(t *testing.T) {
	a := Line{lineGoals: 1, lineSaves: 4}
	a.add(Line{lineGoals: 2, lineHits: 3})
	require.Equal(t, Line{lineGoals: 3, lineSaves: 4, lineHits: 3}, a)
}

func TestLineSavePercentage(t *testing.T) {
	got, ok := Line{lineShotsAgainst: 30, lineSaves: 27}.SavePercentage()
	require.True(t, ok)
	require.InDelta(t, 0.9, got, 1e-12)

	got, ok = Line{lineSaves: 5}.SavePercentage()
	require.False(t, ok, "no shots against")
	require.Equal(t, 0.0, got)
}

func TestLineGoalsAgainstAverage(t *testing.T) {
	got, ok := Line{lineGoalsAgainst: 2, lineTOISeconds: 1800}.GoalsAgainstAverage()
	require.True(t, ok)
	require.InDelta(t, 4.0, got, 1e-12, "2 goals in half a game")

	got, ok = Line{lineGoalsAgainst: 3}.GoalsAgainstAverage()
	require.False(t, ok, "no time on ice")
	require.Equal(t, 0.0, got)

	got, ok = Line{lineTOISeconds: 3600}.GoalsAgainstAverage()
	require.True(t, ok, "time on ice and no goal against is defined")
	require.Equal(t, 0.0, got)
}

func TestLineValueReadsEachStatFromItsNamedIndex(t *testing.T) {
	var l Line
	for i := range lineStatCount {
		l[i] = int32(i) + 1
	}
	want := map[projection.Stat]lineStat{
		projection.StatGamesPlayed:     lineGamesPlayed,
		projection.StatTOISeconds:      lineTOISeconds,
		projection.StatGoals:           lineGoals,
		projection.StatAssists:         lineAssists,
		projection.StatPoints:          linePoints,
		projection.StatPlusMinus:       linePlusMinus,
		projection.StatPenaltyMinutes:  linePenaltyMinutes,
		projection.StatPowerPlayPoints: linePowerPlayPoints,
		projection.StatShotsOnGoal:     lineShotsOnGoal,
		projection.StatHits:            lineHits,
		projection.StatBlockedShots:    lineBlockedShots,
		projection.StatFaceoffsWon:     lineFaceoffsWon,
		projection.StatFaceoffsLost:    lineFaceoffsLost,
		projection.StatGamesStarted:    lineGamesStarted,
		projection.StatWins:            lineWins,
		projection.StatShutouts:        lineShutouts,
		projection.StatShotsAgainst:    lineShotsAgainst,
		projection.StatSaves:           lineSaves,
		projection.StatGoalsAgainst:    lineGoalsAgainst,
	}
	require.Len(t, want, int(lineStatCount))
	for stat, index := range want {
		got, ok := l.Value(stat)
		require.True(t, ok, stat)
		require.Equal(t, int32(index)+1, got, stat)
	}
}
