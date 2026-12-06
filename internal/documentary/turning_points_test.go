package documentary

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	categoryGoals   int32 = 1
	categorySavePct int32 = 2
)

func TestAnalyzeReportsOfficialTiedRankSwingsWithoutBreakingTie(t *testing.T) {
	report, err := Analyze(TurningPointInput{
		Through: date("2026-10-03"),
		Standings: []Standing{
			{Date: date("2026-10-01"), TeamID: 1, Rank: 3, SourceKey: "standings:2026-10-01/1"},
			{Date: date("2026-10-01"), TeamID: 2, Rank: 1},
			{Date: date("2026-10-02"), TeamID: 1, Rank: 1, SourceKey: "standings:2026-10-02/1"},
			{Date: date("2026-10-02"), TeamID: 2, Rank: 1},
			{Date: date("2026-10-03"), TeamID: 1, Rank: 2},
		},
	})
	require.NoError(t, err)

	require.Len(t, report.StandingsSwings, 2)
	assert.Equal(t, StandingSwing{
		Date: "2026-10-02", PreviousDate: "2026-10-01", TeamID: 1,
		PreviousRank: 3, Rank: 1, Places: 2, Tied: true, Perspective: PerspectiveKnownAtTime,
		SourceKeys: []string{"standings:2026-10-01/1", "standings:2026-10-02/1"},
	}, report.StandingsSwings[0])
	assert.Equal(t, int32(-1), report.StandingsSwings[1].Places)
	assert.True(t, report.StandingsSwings[1].Tied, "the prior tied rank remains explicit")
}

func TestAnalyzeReportsUntiedRankSwing(t *testing.T) {
	report, err := Analyze(TurningPointInput{
		Through: date("2026-10-02"),
		Standings: []Standing{
			{Date: date("2026-10-01"), TeamID: 1, Rank: 2},
			{Date: date("2026-10-01"), TeamID: 2, Rank: 1},
			{Date: date("2026-10-02"), TeamID: 1, Rank: 1},
			{Date: date("2026-10-02"), TeamID: 2, Rank: 2},
		},
	})
	require.NoError(t, err)
	require.Len(t, report.StandingsSwings, 2)
	assert.False(t, report.StandingsSwings[0].Tied)
	assert.False(t, report.StandingsSwings[1].Tied)
}

func TestAnalyzeEncodesEmptyReportSectionsAsArrays(t *testing.T) {
	report, err := Analyze(TurningPointInput{Through: date("2026-10-01")})
	require.NoError(t, err)

	encoded, err := json.Marshal(report)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"through":"2026-10-01",
		"standings_swings":[],
		"move_production":[],
		"bench_production":[],
		"roster_ambiguities":[]
	}`, string(encoded))
}

func TestAnalyzeAggregatesRatioComponentsBeforeDividing(t *testing.T) {
	report := analyzeProduction(t, []DailyProduction{
		production("2026-10-02", 7, 11, true, "G", map[string]float64{"saves": 9, "shots": 10}),
		production("2026-10-03", 7, 11, true, "G", map[string]float64{"saves": 1, "shots": 2}),
	})

	require.Len(t, report.MoveProduction, 1)
	totals := report.MoveProduction[0].Categories
	require.Len(t, totals, 2)
	assert.Equal(t, float64(0), *totals[0].Value)
	require.NotNil(t, totals[1].Value)
	assert.InDelta(t, 10.0/12.0, *totals[1].Value, 1e-12)
	assert.Equal(t, 10.0, totals[1].Numerator)
	assert.Equal(t, 12.0, totals[1].Denominator)
}

func TestAnalyzeSeparatesMoveAndBenchProduction(t *testing.T) {
	report := analyzeProduction(t, []DailyProduction{
		production("2026-10-02", 7, 11, true, "C", map[string]float64{"goals": 2}),
		production("2026-10-03", 7, 11, false, "BN", map[string]float64{"goals": 3}),
	})

	require.Len(t, report.MoveProduction, 1)
	require.Len(t, report.BenchProduction, 1)
	assert.Equal(t, 2.0, *report.MoveProduction[0].Categories[0].Value)
	assert.Equal(t, 3.0, *report.BenchProduction[0].Categories[0].Value)
	assert.Equal(t, PerspectiveHindsight, report.MoveProduction[0].Perspective)
	assert.Equal(t, PerspectiveHindsight, report.BenchProduction[0].Perspective)
	assert.Equal(t, []string{"game:2026-10-02/11"}, report.MoveProduction[0].SourceKeys)
}

func TestAnalyzeAttributesEachDayToOnlyLatestMove(t *testing.T) {
	report, err := Analyze(TurningPointInput{
		Through:    date("2026-10-04"),
		Categories: testCategories(),
		Moves: []Move{
			{Key: "first", Type: "add", At: instant("2026-10-01T17:00:00Z"), PlayerID: 11, TeamID: 7},
			{Key: "second", Type: "trade", At: instant("2026-10-03T17:00:00Z"), PlayerID: 11, TeamID: 7},
		},
		Production: []DailyProduction{
			production("2026-10-02", 7, 11, true, "C", map[string]float64{"goals": 2}),
			production("2026-10-04", 7, 11, true, "C", map[string]float64{"goals": 3}),
		},
	})
	require.NoError(t, err)

	require.Len(t, report.MoveProduction, 2)
	assert.Equal(t, "first", report.MoveProduction[0].MoveKey)
	assert.Equal(t, 2.0, *report.MoveProduction[0].Categories[0].Value)
	assert.Equal(t, "second", report.MoveProduction[1].MoveKey)
	assert.Equal(t, 3.0, *report.MoveProduction[1].Categories[0].Value)
	assert.Equal(t, 2, report.MoveProduction[0].Days+report.MoveProduction[1].Days)
}

func TestAnalyzeUsesFantasyDateInsteadOfUTCTransactionDate(t *testing.T) {
	report, err := Analyze(TurningPointInput{
		Through: date("2026-10-02"), Categories: testCategories(),
		Moves: []Move{{Key: "move", Type: "add", At: instant("2026-10-02T02:30:00Z"),
			Date: date("2026-10-01"), PlayerID: 11, TeamID: 7}},
		Production: []DailyProduction{
			production("2026-10-01", 7, 11, true, "C", map[string]float64{"goals": 1}),
		},
	})
	require.NoError(t, err)
	require.Len(t, report.MoveProduction, 1)
	assert.Equal(t, "2026-10-01", report.MoveProduction[0].DecisionDate)
}

func TestAnalyzeExcludesAndReportsAmbiguousRosterDays(t *testing.T) {
	first := production("2026-10-02", 7, 11, true, "C", map[string]float64{"goals": 2})
	second := production("2026-10-02", 8, 11, false, "BN", map[string]float64{"goals": 2})
	report := analyzeProduction(t, []DailyProduction{first, second})

	assert.Empty(t, report.MoveProduction)
	assert.Empty(t, report.BenchProduction)
	require.Len(t, report.RosterAmbiguities, 1)
	assert.Equal(t, RosterAmbiguity{
		Date: "2026-10-02", PlayerID: 11, TeamIDs: []int32{7, 8}, Slots: []string{"BN", "C"},
		SourceKeys: []string{"game:2026-10-02/11"},
	}, report.RosterAmbiguities[0])
}

func TestAnalyzeHonorsCutoffAndLeavesZeroDenominatorUnknown(t *testing.T) {
	report := analyzeProduction(t, []DailyProduction{
		production("2026-10-02", 7, 11, true, "G", map[string]float64{"saves": 2}),
		production("2026-10-04", 7, 11, true, "G", map[string]float64{"goals": 99, "shots": 100}),
	})

	require.Len(t, report.MoveProduction, 1)
	assert.Equal(t, "2026-10-03", report.Through)
	assert.Nil(t, report.MoveProduction[0].Categories[1].Value)
	assert.Equal(t, 2.0, report.MoveProduction[0].Categories[1].Numerator)
	assert.Zero(t, report.MoveProduction[0].Categories[1].Denominator)
}

func TestAnalyzeValidatesCutoffAndCategories(t *testing.T) {
	_, err := Analyze(TurningPointInput{})
	require.EqualError(t, err, "turning-point cutoff is required")
	_, err = Analyze(TurningPointInput{Through: date("2026-10-01"), Categories: []Category{{ID: 1}}})
	require.EqualError(t, err, "category 1 requires a component")
	_, err = Analyze(TurningPointInput{Through: date("2026-10-01"), Categories: []Category{
		{ID: 1, Component: "goals"}, {ID: 1, Component: "assists"},
	}})
	require.EqualError(t, err, "category 1 is duplicated")
}

func analyzeProduction(t *testing.T, rows []DailyProduction) TurningPoints {
	t.Helper()
	report, err := Analyze(TurningPointInput{
		Through: date("2026-10-03"), Categories: testCategories(),
		Moves:      []Move{{Key: "move", Type: "add", At: instant("2026-10-01T17:00:00Z"), PlayerID: 11, TeamID: 7}},
		Production: rows,
	})
	require.NoError(t, err)
	return report
}

func testCategories() []Category {
	return []Category{
		{ID: categoryGoals, Label: "G", Direction: "higher", Component: "goals"},
		{ID: categorySavePct, Label: "SV%", Direction: "higher", Numerator: "saves", Denominator: "shots", Scale: 1},
	}
}

func production(value string, teamID, playerID int32, active bool, slot string, components map[string]float64) DailyProduction {
	return DailyProduction{Date: mustTurningDate(value), TeamID: teamID, PlayerID: playerID, Active: active,
		Slot: slot, Components: components, SourceKeys: []string{"game:" + value + "/11"}}
}

func mustTurningDate(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}
