package rotoodds

import (
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

func TestRulesForReadsARotoLeague(t *testing.T) {
	snapshot := testSnapshot("roto")
	snapshot.Rules.Settings[MaxGamesSetting] = "82"

	rules, err := RulesFor(planner.ConstraintsFor(snapshot), snapshot.Rules.Settings, nil)

	require.NoError(t, err)
	assert.Equal(t, testLeagueID, rules.LeagueID)
	assert.Equal(t, "rules-hash", rules.RulesHash)
	assert.Equal(t, GamesLimit{PerSlot: 82, Source: LimitLeague}, rules.GamesLimit)
	assert.Equal(t, []string{"C", "Util", "G"}, rules.Starting)
	assert.Equal(t, map[string]int64{"C": 164, "Util": 82, "G": 82}, rules.Limits, "per slot times the position's slots")
	assert.True(t, rules.IsStarting("Util"))
	assert.False(t, rules.IsStarting("BN"))
	assert.Equal(t, []matchupodds.Category{
		{StatID: statGoals, Abbr: "G", Kind: projection.PlayerKindSkater, Stat: projection.StatGoals, Direction: draft.HigherIsBetter},
		{StatID: statWins, Abbr: "W", Kind: projection.PlayerKindGoalie, Stat: projection.StatWins, Direction: draft.HigherIsBetter},
		{StatID: statGAA, Abbr: "GAA", Kind: projection.PlayerKindGoalie, Stat: projection.StatGoalsAgainstAvg, Direction: draft.LowerIsBetter,
			Ratio: matchupodds.RatioGoalsAgainstAverage, Decimals: matchupodds.GoalsAgainstAverageDecimals},
		{StatID: statSavePct, Abbr: "SV%", Kind: projection.PlayerKindGoalie, Stat: projection.StatSavePercentage, Direction: draft.HigherIsBetter,
			Ratio: matchupodds.RatioSavePercentage, Decimals: matchupodds.SavePercentageDecimals},
	}, rules.Categories)
}

func TestRulesForGamesLimitSources(t *testing.T) {
	none, fifty := 0, 50
	tests := []struct {
		name      string
		setting   string
		requested *int
		want      GamesLimit
		limits    map[string]int64
	}{
		{"unstated", "", nil, GamesLimit{Source: LimitUnstated}, nil},
		{"requested over the league's", "82", &fifty, GamesLimit{PerSlot: 50, Source: LimitRequested}, map[string]int64{"C": 100, "Util": 50, "G": 50}},
		{"requested none", "82", &none, GamesLimit{Source: LimitRequested}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := testSnapshot("roto")
			if tt.setting != "" {
				snapshot.Rules.Settings[MaxGamesSetting] = tt.setting
			}
			rules, err := RulesFor(planner.ConstraintsFor(snapshot), snapshot.Rules.Settings, tt.requested)
			require.NoError(t, err)
			assert.Equal(t, tt.want, rules.GamesLimit)
			assert.Equal(t, tt.limits, rules.Limits)
		})
	}
}

func TestRulesForRefusesInvalidGamesLimits(t *testing.T) {
	negative, huge := -1, math.MaxInt64
	for name, tt := range map[string]struct {
		setting   string
		requested *int
	}{
		"not a number": {setting: "lots"}, "zero": {setting: "0"}, "negative request": {requested: &negative},
		"overflowing request": {requested: &huge}, // times the two C slots
		"overflowing setting": {setting: strconv.Itoa(math.MaxInt64)},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := testSnapshot("roto")
			if tt.setting != "" {
				snapshot.Rules.Settings[MaxGamesSetting] = tt.setting
			}
			_, err := RulesFor(planner.ConstraintsFor(snapshot), snapshot.Rules.Settings, tt.requested)
			require.ErrorIs(t, err, ErrInvalidGamesLimit)
		})
	}
}

// The fixture's widest starting position has two slots (C), so MaxInt64/2
// per slot is the largest limit that fits and one more overflows.
func TestRulesForGamesLimitOverflowBoundary(t *testing.T) {
	const widestSlots = 2
	largest := math.MaxInt64 / widestSlots
	tooLarge := largest + 1
	snapshot := testSnapshot("roto")
	constraints := planner.ConstraintsFor(snapshot)

	rules, err := RulesFor(constraints, snapshot.Rules.Settings, &largest)
	require.NoError(t, err)
	require.Equal(t, int64(math.MaxInt64-1), rules.Limits["C"])

	_, err = RulesFor(constraints, snapshot.Rules.Settings, &tooLarge)
	require.ErrorIs(t, err, ErrInvalidGamesLimit)
}

func TestRulesForRefusesLeaguesNotScoredByRotoCategories(t *testing.T) {
	for _, scoringType := range []string{"head", "headone", "point", "headpoint", "unknown-format", ""} {
		t.Run(scoringType, func(t *testing.T) {
			snapshot := testSnapshot(scoringType)
			_, err := RulesFor(planner.ConstraintsFor(snapshot), snapshot.Rules.Settings, nil)
			require.ErrorIs(t, err, ErrUnsupportedFormat)
		})
	}
}

func TestRulesForRefusesOtherBlockingRulesAsUnsupportedLeagues(t *testing.T) {
	snapshot := testSnapshot("roto")
	snapshot.Source = draft.SourceTemporaryStandIn
	snapshot.SourceLeagueKey = "477.l.1"

	_, err := RulesFor(planner.ConstraintsFor(snapshot), snapshot.Rules.Settings, nil)

	require.ErrorIs(t, err, planner.ErrUnsupportedLeague)
	require.NotErrorIs(t, err, ErrUnsupportedFormat)
}
