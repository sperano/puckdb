package matchupodds

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

// Yahoo stat IDs of the test league's categories.
const (
	statGoals    = 1
	statPIM      = 5
	statWins     = 19
	statGA       = 22
	statGAA      = 23
	statSavePct  = 26
	testMinimum  = 2
	teamHome     = 3
	teamAway     = 7
	testLeagueID = 5621
)

func testSnapshot(scoringType string) draft.RulesSnapshot {
	return draft.RulesSnapshot{
		Source: draft.SourceYahooAPI, Hash: "rules-hash",
		Rules: draft.Rules{
			LeagueKey: "465.l.5621", LeagueID: testLeagueID, Season: 2026, ScoringType: scoringType,
			Categories: []draft.StatCategory{
				{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: statPIM, Abbr: "PIM", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: statWins, Abbr: "W", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: statGA, Abbr: "GA", PositionTypes: []string{"G"}, Direction: draft.LowerIsBetter, Enabled: true},
				{StatID: statGAA, Abbr: "GAA", PositionTypes: []string{"G"}, Direction: draft.LowerIsBetter, Enabled: true},
				{StatID: statSavePct, Abbr: "SV%", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
			},
			RosterSlots: []draft.RosterSlot{
				{Position: "C", Count: 2, Starting: true}, {Position: "G", Count: 2, Starting: true}, {Position: "BN", Count: 2},
			},
			Settings: map[string]string{
				"waiver_time": "2", "waiver_type": "R", "waiver_rule": "continuous", "uses_faab": "0",
				"max_adds": "50", "max_weekly_adds": "4", "min_games_played": "2",
			},
		},
	}
}

func testRules(t *testing.T) Rules {
	t.Helper()
	rules, err := RulesFor(planner.ConstraintsFor(testSnapshot("head")))
	require.NoError(t, err)
	return rules
}

func categoryByID(t *testing.T, rules Rules, statID int) Category {
	t.Helper()
	for _, c := range rules.Categories {
		if c.StatID == statID {
			return c
		}
	}
	require.Failf(t, "no category", "stat %d", statID)
	return Category{}
}

func oddsOf(t *testing.T, odds Odds, statID int) CategoryOdds {
	t.Helper()
	for _, c := range odds.Categories {
		if c.Category.StatID == statID {
			return c
		}
	}
	require.Failf(t, "no category odds", "stat %d", statID)
	return CategoryOdds{}
}

// goalieTotals are a goalie staff's components.
func goalieTotals(appearances, saves, shots, goalsAgainst, toiSeconds int64) Totals {
	var t Totals
	t[GoalieAppearances], t[Saves], t[ShotsAgainst], t[GoalsAgainst], t[GoalieTOISeconds] = appearances, saves, shots, goalsAgainst, toiSeconds
	return t
}

func line(t *testing.T, values map[projection.Stat]int32) forecast.Line {
	t.Helper()
	var l forecast.Line
	for stat, v := range values {
		require.True(t, l.Set(stat, v), "stat %s", stat)
	}
	return l
}

var testDay = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

// drawsOf is one player's single game with the given line per draw.
func drawsOf(gameID int64, lines ...forecast.Line) forecast.PlayerGameDraws {
	return forecast.PlayerGameDraws{GameIDs: []int64{gameID}, Lines: [][]forecast.Line{lines}}
}

func skaterStart(nhlID, gameID int64) Start {
	return Start{Date: testDay, YahooPlayerID: int(nhlID), NHLPlayerID: nhlID, Kind: projection.PlayerKindSkater, GameID: gameID}
}

func goalieStart(nhlID, gameID int64) Start {
	return Start{Date: testDay, YahooPlayerID: int(nhlID), NHLPlayerID: nhlID, Kind: projection.PlayerKindGoalie, GameID: gameID}
}
