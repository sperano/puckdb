package planner

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
)

// Stat IDs of the categories the optimizer tests score.
const (
	statGoals   = 1
	statAssists = 2
	statGAA     = 23
	statSavePct = 26
)

// smallConstraints is a goals-and-assists league with a C, an LW and one
// bench seat (an active roster of three) and one IR seat.
func smallConstraints(t *testing.T) Constraints {
	t.Helper()
	snapshot := testSnapshot()
	snapshot.Rules.Categories = []draft.StatCategory{
		{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
		{StatID: statAssists, Abbr: "A", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
	}
	snapshot.Rules.RosterSlots = []draft.RosterSlot{
		{Position: "C", Count: 1, Starting: true}, {Position: "LW", Count: 1, Starting: true},
		{Position: "BN", Count: 1}, {Position: "IR", Count: 1},
	}
	c := ConstraintsFor(snapshot)
	require.NoError(t, c.Err())
	return c
}

// goalieConstraints adds a G seat and the two ratio categories.
func goalieConstraints(t *testing.T) Constraints {
	t.Helper()
	snapshot := testSnapshot()
	snapshot.Rules.Categories = []draft.StatCategory{
		{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
		{StatID: statGAA, Abbr: "GAA", PositionTypes: []string{"G"}, Direction: draft.LowerIsBetter, Enabled: true},
		{StatID: statSavePct, Abbr: "SV%", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
	}
	snapshot.Rules.RosterSlots = []draft.RosterSlot{
		{Position: "C", Count: 1, Starting: true}, {Position: "G", Count: 1, Starting: true}, {Position: "BN", Count: 1},
	}
	c := ConstraintsFor(snapshot)
	require.NoError(t, c.Err())
	return c
}

// testSeasonGames is the club games the test projections spread their
// season totals over; not 82, so a divisor hard-coded anywhere shows.
const testSeasonGames = 84

var unitWeights = map[int]float64{statGoals: 1, statAssists: 1}

// skaterProjection projects goals and assists per season; a season total
// of testSeasonGames is one per club game.
func skaterProjection(goals, assists float64) projection.PlayerProjection {
	return projection.PlayerProjection{Kind: projection.PlayerKindSkater, Source: projection.SourceInternal,
		Values: map[projection.Stat]projection.Estimate{
			projection.StatGoals: {Mean: goals}, projection.StatAssists: {Mean: assists},
		}}
}

// goalieProjection projects a season's saves, shots against, goals against
// and minutes.
func goalieProjection(saves, shots, goalsAgainst, minutes float64) projection.PlayerProjection {
	return projection.PlayerProjection{Kind: projection.PlayerKindGoalie, Source: projection.SourceInternal,
		Values: map[projection.Stat]projection.Estimate{
			projection.StatSaves: {Mean: saves}, projection.StatShotsAgainst: {Mean: shots},
			projection.StatGoalsAgainst: {Mean: goalsAgainst}, projection.StatTOISeconds: {Mean: minutes * 60},
		}}
}

// perGame is a season total worth n per club game.
func perGame(n float64) float64 { return n * testSeasonGames }

// eveningGames gives every listed club a game at 17:00 PT on each day.
func eveningGames(days []time.Time, teams ...int) []Game {
	var games []Game
	for _, d := range days {
		games = append(games, gamesFor(d, eveningUTCHour, teams...)...)
	}
	return games
}

func freeAgent(id int, from time.Time, positions ...string) Candidate {
	return Candidate{Player: skater(id, "", positions...), AvailableFrom: from}
}

func unlimited() AddBudget {
	return AddBudget{Unstated: []string{RuleMaxAdds, RuleMaxWeeklyAdds}}
}

func optimizeInput(roster []RosterPlayer, games []Game, candidates []Candidate, projections map[int]projection.PlayerProjection) OptimizeInput {
	return OptimizeInput{
		Starts: StartsInput{From: day(12, 7), To: day(12, 10), Now: morning, Roster: roster, Games: games},
		Budget: unlimited(), MaxAdds: 2, Candidates: candidates, Projections: projections, Weights: unitWeights,
		SeasonGames: testSeasonGames,
	}
}

func deltaOf(t *testing.T, deltas []CategoryDelta, statID int) CategoryDelta {
	t.Helper()
	for _, d := range deltas {
		if d.StatID == statID {
			return d
		}
	}
	t.Fatalf("no delta for stat %d", statID)
	return CategoryDelta{}
}

func totalOf(t *testing.T, totals []CategoryTotal, statID int) CategoryTotal {
	t.Helper()
	for _, total := range totals {
		if total.StatID == statID {
			return total
		}
	}
	t.Fatalf("no total for stat %d", statID)
	return CategoryTotal{}
}
