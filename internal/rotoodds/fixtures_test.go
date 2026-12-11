package rotoodds

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

// Yahoo stat IDs of the test league's categories, and its identity.
const (
	statGoals    = 1
	statWins     = 19
	statGAA      = 23
	statSavePct  = 26
	testLeagueID = 29249
	testSeason   = 2026
	testPerSlot  = 82
	probDelta    = 1e-9
)

// testSnapshot is a roto league of goals, wins, GAA and SV%, with two C
// slots, one Util and one G.
func testSnapshot(scoringType string) draft.RulesSnapshot {
	return draft.RulesSnapshot{
		Source: draft.SourceYahooAPI, Hash: "rules-hash",
		Rules: draft.Rules{
			LeagueKey: "477.l.29249", LeagueID: testLeagueID, Season: testSeason, ScoringType: scoringType,
			Categories: []draft.StatCategory{
				{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: statWins, Abbr: "W", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: statGAA, Abbr: "GAA", PositionTypes: []string{"G"}, Direction: draft.LowerIsBetter, Enabled: true},
				{StatID: statSavePct, Abbr: "SV%", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
			},
			RosterSlots: []draft.RosterSlot{
				{Position: "C", Count: 2, Starting: true}, {Position: "Util", Count: 1, Starting: true},
				{Position: "G", Count: 1, Starting: true}, {Position: "BN", Count: 2}, {Position: "IR", Count: 1},
			},
			Settings: map[string]string{"waiver_time": "2", "waiver_type": "R", "waiver_rule": "all", "uses_faab": "0"},
		},
	}
}

func testRules(t *testing.T, perSlot int) Rules {
	t.Helper()
	snapshot := testSnapshot("roto")
	rules, err := RulesFor(planner.ConstraintsFor(snapshot), snapshot.Rules.Settings, &perSlot)
	require.NoError(t, err)
	return rules
}

func category(t *testing.T, rules Rules, statID int) (int, matchupodds.Category) {
	t.Helper()
	for k, c := range rules.Categories {
		if c.StatID == statID {
			return k, c
		}
	}
	require.Failf(t, "no category", "stat %d", statID)
	return 0, matchupodds.Category{}
}

func goals(n int64) matchupodds.Totals {
	var t matchupodds.Totals
	t[matchupodds.Goals] = n
	return t
}

func goalie(appearances, wins, saves, shots, against, toi int64) matchupodds.Totals {
	var t matchupodds.Totals
	t[matchupodds.GoalieAppearances], t[matchupodds.Wins] = appearances, wins
	t[matchupodds.Saves], t[matchupodds.ShotsAgainst], t[matchupodds.GoalsAgainst], t[matchupodds.GoalieTOISeconds] = saves, shots, against, toi
	return t
}

func plus(a, b matchupodds.Totals) matchupodds.Totals {
	a.Add(b)
	return a
}

func line(t *testing.T, values map[projection.Stat]int32) forecast.Line {
	t.Helper()
	var l forecast.Line
	for stat, v := range values {
		require.True(t, l.Set(stat, v), "%s", stat)
	}
	return l
}

// skaterLine is a dressed skater's game with g goals.
func skaterLine(t *testing.T, g int32) forecast.Line {
	return line(t, map[projection.Stat]int32{projection.StatGamesPlayed: 1, projection.StatGoals: g})
}

func day(month time.Month, d int) time.Time { return time.Date(2027, month, d, 0, 0, 0, 0, time.UTC) }
