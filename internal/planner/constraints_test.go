package planner

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
)

const testLeagueKey = "465.l.1001"

func ptr[T any](v T) *T { return &v }

// testSnapshot is a synthetic head-to-head category league with every rule
// the planner reads stated.
func testSnapshot() draft.RulesSnapshot {
	return draft.RulesSnapshot{
		Source: draft.SourceYahooAPI, Hash: "rules-hash",
		Rules: draft.Rules{
			LeagueKey: testLeagueKey, LeagueID: 1001, Season: 2026, ScoringType: "head",
			Categories: []draft.StatCategory{
				{StatID: 1, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: 2, Abbr: "A", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: 23, Abbr: "GAA", PositionTypes: []string{"G"}, Direction: draft.LowerIsBetter, Enabled: true},
				{StatID: 22, Abbr: "GA", PositionTypes: []string{"G"}, Direction: draft.LowerIsBetter, Enabled: true, DisplayOnly: true},
			},
			RosterSlots: []draft.RosterSlot{
				{Position: "C", Count: 2, Starting: true}, {Position: "LW", Count: 1, Starting: true},
				{Position: "RW", Count: 1, Starting: true}, {Position: "D", Count: 2, Starting: true},
				{Position: "Util", Count: 1, Starting: true}, {Position: "G", Count: 1, Starting: true},
				{Position: "BN", Count: 2}, {Position: "IR", Count: 1}, {Position: "IR+", Count: 1},
			},
			Settings: map[string]string{
				"waiver_time": "2", "waiver_type": "R", "waiver_rule": "continuous", "uses_faab": "0",
				"max_adds": "50", "max_weekly_adds": "4", "min_games_played": "3",
			},
		},
	}
}

func testConstraints(t *testing.T) Constraints {
	t.Helper()
	c := ConstraintsFor(testSnapshot())
	require.NoError(t, c.Err())
	return c
}

func TestConstraintsForNormalizesASupportedLeague(t *testing.T) {
	c := testConstraints(t)

	assert.Empty(t, c.Issues)
	assert.Equal(t, 2026, c.Season)
	assert.Equal(t, 1001, c.LeagueID)
	assert.Equal(t, testLeagueKey, c.LeagueKey)
	assert.Equal(t, "rules-hash", c.RulesHash)
	assert.Equal(t, draft.FormatCategories, c.Scoring.Format)
	assert.Equal(t, []int{1, 2, 23}, statIDs(c.Scoring.Stats))
	assert.Equal(t, []string{"C", "LW", "RW", "D", "Util", "G"}, slotPositions(c.StartingSlots))
	assert.Equal(t, 8, c.StartingSlotUnits())
	assert.Equal(t, 2, c.BenchSlots)
	assert.Equal(t, 10, c.ActiveRosterSize())
	assert.Equal(t, []string{"IR", "IR+"}, slotPositions(c.ReserveSlots))
	assert.Equal(t, LockAtGameStart, c.Lock)
	assert.Equal(t, "America/Los_Angeles", c.DayZone.String())
	assert.Equal(t, WaiverRules{Days: Limit{Value: 2, Stated: true}, Type: "R", Rule: "continuous", FAABStated: true}, c.Waivers)
	assert.Equal(t, AcquisitionLimits{Season: Limit{50, true}, Weekly: Limit{4, true}}, c.Acquisitions)
	assert.Equal(t, Limit{3, true}, c.MinGoalieGames)
	assert.Equal(t, platformAssumptions, c.Assumptions)
}

func TestConstraintsForReadsFAAB(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Rules.Settings["uses_faab"] = "1"
	snapshot.Rules.Settings["waiver_type"] = "FR"

	c := ConstraintsFor(snapshot)

	assert.True(t, c.Waivers.FAAB)
	assert.True(t, c.Waivers.FAABStated)
	assert.Equal(t, "FR", c.Waivers.Type)
}

func TestConstraintsForSeparatesMissingFromUnsupportedRules(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*draft.RulesSnapshot)
		want   RuleIssue
	}{
		{"stand-in rules", func(s *draft.RulesSnapshot) {
			s.Source, s.SourceLeagueKey = draft.SourceTemporaryStandIn, "453.l.1001"
		}, RuleIssue{RuleSource, IssueMissing, "rules are a temporary_stand_in copy of 453.l.1001, not the league's own settings", true}},
		{"points league", func(s *draft.RulesSnapshot) {
			s.Rules.ScoringType = "point"
			for i := range s.Rules.Categories {
				s.Rules.Categories[i].Weight = ptr(1.0)
			}
		}, RuleIssue{RuleScoringType, IssueUnsupported, "points scoring (point); the planner supports category leagues only", true}},
		{"no scoring type", func(s *draft.RulesSnapshot) {
			s.Rules.ScoringType = ""
		}, RuleIssue{RuleScoringType, IssueMissing, "not stated", true}},
		{"unknown scoring type", func(s *draft.RulesSnapshot) {
			s.Rules.ScoringType = "rotisserie"
		}, RuleIssue{RuleScoringType, IssueUnsupported, `unknown scoring type "rotisserie"`, true}},
		{"points league without weights", func(s *draft.RulesSnapshot) {
			s.Rules.ScoringType = "headpoint"
		}, RuleIssue{RuleScoringType, IssueUnsupported, "points scoring (headpoint); the planner supports category leagues only", true}},
		{"category without projection", func(s *draft.RulesSnapshot) {
			s.Rules.Categories = append(s.Rules.Categories, draft.StatCategory{StatID: 18, Abbr: "SHP", Direction: draft.HigherIsBetter, Enabled: true})
		}, RuleIssue{RuleCategories, IssueUnsupported, "no projection for stat 18 (SHP)", true}},
		{"category without direction", func(s *draft.RulesSnapshot) {
			s.Rules.Categories[0].Direction = draft.DirectionUnknown
		}, RuleIssue{RuleCategories, IssueMissing, "season 2026 league 465.l.1001: league rules are missing scoring inputs: stat 1 (G) has no sort direction", true}},
		{"no roster positions", func(s *draft.RulesSnapshot) {
			s.Rules.RosterSlots = nil
		}, RuleIssue{RuleRosterSlots, IssueMissing, "the rules list no roster positions", true}},
		{"unknown roster position", func(s *draft.RulesSnapshot) {
			s.Rules.RosterSlots = append(s.Rules.RosterSlots, draft.RosterSlot{Position: "SKT", Count: 1})
		}, RuleIssue{RuleRosterSlots, IssueUnsupported, `roster position "SKT"`, true}},
		{"no waiver period", func(s *draft.RulesSnapshot) {
			delete(s.Rules.Settings, "waiver_time")
		}, RuleIssue{RuleWaiverTime, IssueMissing, "not stated", true}},
		{"unreadable waiver period", func(s *draft.RulesSnapshot) {
			s.Rules.Settings["waiver_time"] = "-1"
		}, RuleIssue{RuleWaiverTime, IssueUnsupported, `value "-1" is not a non-negative integer`, true}},
		{"no weekly add limit", func(s *draft.RulesSnapshot) {
			delete(s.Rules.Settings, "max_weekly_adds")
		}, RuleIssue{RuleMaxWeeklyAdds, IssueMissing, "not stated", false}},
		{"unreadable season add limit", func(s *draft.RulesSnapshot) {
			s.Rules.Settings["max_adds"] = "lots"
		}, RuleIssue{RuleMaxAdds, IssueUnsupported, `value "lots" is not a non-negative integer`, false}},
		{"no goalie minimum", func(s *draft.RulesSnapshot) {
			delete(s.Rules.Settings, "min_games_played")
		}, RuleIssue{RuleMinGoalieGames, IssueMissing, "not stated", false}},
		{"unknown waiver type", func(s *draft.RulesSnapshot) {
			s.Rules.Settings["waiver_type"] = "X"
		}, RuleIssue{RuleWaiverType, IssueUnsupported, `value "X" (known: R, FR)`, false}},
		{"no waiver rule", func(s *draft.RulesSnapshot) {
			delete(s.Rules.Settings, "waiver_rule")
		}, RuleIssue{RuleWaiverRule, IssueMissing, "not stated", false}},
		{"no FAAB setting", func(s *draft.RulesSnapshot) {
			delete(s.Rules.Settings, "uses_faab")
		}, RuleIssue{RuleUsesFAAB, IssueMissing, "not stated", false}},
		{"unknown FAAB setting", func(s *draft.RulesSnapshot) {
			s.Rules.Settings["uses_faab"] = "maybe"
		}, RuleIssue{RuleUsesFAAB, IssueUnsupported, `value "maybe"`, false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := testSnapshot()
			tt.mutate(&snapshot)

			c := ConstraintsFor(snapshot)

			assert.Equal(t, []RuleIssue{tt.want}, c.Issues)
			if tt.want.Blocking {
				require.ErrorIs(t, c.Err(), ErrUnsupportedLeague)
				assert.Contains(t, c.Err().Error(), tt.want.String())
			} else {
				assert.NoError(t, c.Err())
			}
		})
	}
}

func TestConstraintsForLeavesUnusableRulesUnset(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Rules.ScoringType = "headpoint"
	snapshot.Rules.Settings = map[string]string{}

	c := ConstraintsFor(snapshot)

	assert.Empty(t, c.Scoring.Stats)
	assert.Contains(t, c.Issues, RuleIssue{RuleScoringType, IssueUnsupported,
		"points scoring (headpoint); the planner supports category leagues only", true})
	assert.Equal(t, WaiverRules{}, c.Waivers)
	assert.Equal(t, AcquisitionLimits{}, c.Acquisitions)
	assert.Equal(t, Limit{}, c.MinGoalieGames)
}

func TestConstraintsErrListsEveryBlockingIssue(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Rules.RosterSlots = []draft.RosterSlot{{Position: "BN", Count: 4}}
	delete(snapshot.Rules.Settings, "waiver_time")
	delete(snapshot.Rules.Settings, "max_adds")

	err := ConstraintsFor(snapshot).Err()

	require.ErrorIs(t, err, ErrUnsupportedLeague)
	assert.Equal(t, "season 2026 league 465.l.1001: league rules cannot be planned: "+
		"missing roster_slots: the rules list no starting positions; missing waiver_time: not stated", err.Error())
}

func TestFantasyDayUsesPacificCalendar(t *testing.T) {
	c := testConstraints(t)
	lateEastern := time.Date(2026, 12, 8, 4, 30, 0, 0, time.UTC) // 23:30 ET, 20:30 PT on Dec 7

	assert.Equal(t, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), c.FantasyDay(lateEastern))
	assert.Equal(t, time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), c.FantasyDay(time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)))
}

func statIDs(stats []draft.ScoringStat) []int {
	var ids []int
	for _, stat := range stats {
		ids = append(ids, stat.StatID)
	}
	return ids
}

func slotPositions(slots []draft.RosterSlot) []string {
	var positions []string
	for _, slot := range slots {
		positions = append(positions, slot.Position)
	}
	return positions
}

func TestPlatformAssumptionsStateLockAsPerPlayerPlatformRule(t *testing.T) {
	assert.Contains(t, platformAssumptions, "Yahoo platform behaviour, not a league rule or deadline: each player's lineup slot can be changed until his own game's scheduled start, then stays fixed for the rest of the fantasy day (Yahoo states no lock setting for hockey)")
}
