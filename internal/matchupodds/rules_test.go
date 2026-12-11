package matchupodds

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

func TestRulesForReadsAHeadToHeadCategoryLeague(t *testing.T) {
	for _, scoringType := range []string{"head", "headone"} {
		t.Run(scoringType, func(t *testing.T) {
			rules, err := RulesFor(planner.ConstraintsFor(testSnapshot(scoringType)))
			require.NoError(t, err)

			assert.Equal(t, testLeagueID, rules.LeagueID)
			assert.Equal(t, "rules-hash", rules.RulesHash)
			assert.Equal(t, planner.Limit{Value: testMinimum, Stated: true}, rules.MinGoalieGames)
			assert.True(t, rules.HasGoalieCategory())
			assert.Equal(t, []Category{
				{StatID: statGoals, Abbr: "G", Kind: projection.PlayerKindSkater, Stat: projection.StatGoals, Direction: draft.HigherIsBetter},
				{StatID: statPIM, Abbr: "PIM", Kind: projection.PlayerKindSkater, Stat: projection.StatPenaltyMinutes, Direction: draft.HigherIsBetter},
				{StatID: statWins, Abbr: "W", Kind: projection.PlayerKindGoalie, Stat: projection.StatWins, Direction: draft.HigherIsBetter},
				{StatID: statGA, Abbr: "GA", Kind: projection.PlayerKindGoalie, Stat: projection.StatGoalsAgainst, Direction: draft.LowerIsBetter},
				{StatID: statGAA, Abbr: "GAA", Kind: projection.PlayerKindGoalie, Stat: projection.StatGoalsAgainstAvg,
					Direction: draft.LowerIsBetter, Ratio: RatioGoalsAgainstAverage, Decimals: GoalsAgainstAverageDecimals},
				{StatID: statSavePct, Abbr: "SV%", Kind: projection.PlayerKindGoalie, Stat: projection.StatSavePercentage,
					Direction: draft.HigherIsBetter, Ratio: RatioSavePercentage, Decimals: SavePercentageDecimals},
			}, rules.Categories)
		})
	}
}

func TestRulesForRefusesFormatsWithoutACategoryMatchup(t *testing.T) {
	for _, scoringType := range []string{"roto", "point", "headpoint", "unknown-format", ""} {
		t.Run(scoringType, func(t *testing.T) {
			_, err := RulesFor(planner.ConstraintsFor(testSnapshot(scoringType)))
			require.ErrorIs(t, err, ErrUnsupportedFormat)
		})
	}
}

func TestRulesForRefusesOtherBlockingRulesAsUnsupportedLeagues(t *testing.T) {
	snapshot := testSnapshot("head")
	snapshot.Source = draft.SourceTemporaryStandIn
	snapshot.SourceLeagueKey = "465.l.1"

	_, err := RulesFor(planner.ConstraintsFor(snapshot))

	require.ErrorIs(t, err, planner.ErrUnsupportedLeague)
	require.NotErrorIs(t, err, ErrUnsupportedFormat)
}

func TestRulesForKeepsAnUnstatedGoalieMinimumAsAnIssue(t *testing.T) {
	snapshot := testSnapshot("head")
	delete(snapshot.Rules.Settings, planner.RuleMinGoalieGames)

	rules, err := RulesFor(planner.ConstraintsFor(snapshot))

	require.NoError(t, err)
	assert.False(t, rules.MinGoalieGames.Stated)
	assert.Contains(t, rules.Issues, planner.RuleIssue{Rule: planner.RuleMinGoalieGames, Kind: planner.IssueMissing, Detail: "not stated"})
}

func TestCategoriesOfListsTheStatsItCannotCount(t *testing.T) {
	const unknownStat = 999
	categories, unknown := CategoriesOf([]draft.ScoringStat{
		{StatID: statGoals, Abbr: "G", Direction: draft.HigherIsBetter},
		{StatID: unknownStat, Abbr: "XX", Direction: draft.HigherIsBetter},
	})

	assert.Equal(t, []Category{
		{StatID: statGoals, Abbr: "G", Kind: projection.PlayerKindSkater, Stat: projection.StatGoals, Direction: draft.HigherIsBetter},
	}, categories)
	assert.Equal(t, []string{"stat 999 (XX)"}, unknown)
}
