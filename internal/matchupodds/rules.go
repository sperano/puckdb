// Package matchupodds simulates the rest of one head-to-head category week
// between two Yahoo fantasy teams: each team's week-to-date totals plus, in
// each joint forecast draw (internal/forecast), the lines its starters
// produce in the games the daily lineups start them, compared category by
// category under the league's exact rules (direction, ratio categories as
// ratios of the summed components, ties at Yahoo's displayed precision, the
// minimum of goalie appearances). It gives each category's and the
// matchup's win, tie and loss probabilities, the distribution of categories
// won, and the categories still in play. It recommends nothing and submits
// nothing.
package matchupodds

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

// ErrUnsupportedFormat means the league is not scored by head-to-head
// categories (roto, points), so a week has no category matchup to simulate.
var ErrUnsupportedFormat = errors.New("league format has no head-to-head category matchup")

// RatioKind says how a category's value comes from its components.
type RatioKind string

// Ratio kinds: a counting total, saves over shots against, or goals against
// per 60 minutes of goalie time on ice.
const (
	RatioNone                RatioKind = ""
	RatioSavePercentage      RatioKind = "save_percentage"
	RatioGoalsAgainstAverage RatioKind = "goals_against_average"
)

// Displayed precision of Yahoo's ratio categories: a value is rounded to it
// before two teams are compared, so equal displayed values tie.
const (
	SavePercentageDecimals      = 3
	GoalsAgainstAverageDecimals = 2
)

// Category is one scoring category of the league.
type Category struct {
	StatID    int
	Abbr      string
	Kind      projection.PlayerKind
	Stat      projection.Stat
	Direction draft.Direction
	Ratio     RatioKind
	// Decimals is the precision teams are compared at; 0 for counts.
	Decimals int
}

// Goalie reports whether the category counts goalie statistics, so the
// minimum of goalie appearances decides who may win it.
func (c Category) Goalie() bool { return c.Kind == projection.PlayerKindGoalie }

// Rules are the league rules a matchup simulation applies.
type Rules struct {
	Season     int
	LeagueID   int
	LeagueKey  string
	RulesHash  string
	Categories []Category
	// MinGoalieGames is the league's weekly minimum of goalie appearances;
	// when it is not stated the goalie categories are compared without one
	// and flagged (CategoryOdds.MinimumUnknown).
	MinGoalieGames planner.Limit
	// Issues are the constraints' non-blocking rule issues.
	Issues []planner.RuleIssue
}

// HasGoalieCategory reports whether any category counts goalie statistics.
func (r Rules) HasGoalieCategory() bool {
	return slices.ContainsFunc(r.Categories, Category.Goalie)
}

// RulesFor reads the matchup rules from a league's planner constraints. A
// league that is not scored by head-to-head categories fails with
// ErrUnsupportedFormat; any other blocking issue with the planner's
// ErrUnsupportedLeague.
func RulesFor(c planner.Constraints) (Rules, error) {
	if err := c.Err(); err != nil {
		if slices.ContainsFunc(c.Issues, func(i planner.RuleIssue) bool {
			return i.Blocking && i.Rule == planner.RuleScoringType
		}) {
			return Rules{}, fmt.Errorf("%w: %w", ErrUnsupportedFormat, err)
		}
		return Rules{}, err
	}
	if c.Scoring.Objective != draft.ObjectiveHeadToHead {
		return Rules{}, fmt.Errorf("season %d league %s: %w: %s %s scoring",
			c.Season, c.LeagueKey, ErrUnsupportedFormat, c.Scoring.Objective, c.Scoring.Format)
	}
	rules := Rules{
		Season: c.Season, LeagueID: c.LeagueID, LeagueKey: c.LeagueKey, RulesHash: c.RulesHash,
		MinGoalieGames: c.MinGoalieGames,
	}
	for _, issue := range c.Issues {
		if !issue.Blocking {
			rules.Issues = append(rules.Issues, issue)
		}
	}
	var unknown []string
	if rules.Categories, unknown = CategoriesOf(c.Scoring.Stats); len(unknown) > 0 {
		return Rules{}, fmt.Errorf("season %d league %s: %w: no forecast for %s",
			c.Season, c.LeagueKey, planner.ErrUnsupportedLeague, strings.Join(unknown, ", "))
	}
	return rules, nil
}

// CategoriesOf reads the scoring stats a simulation can count, and lists
// the others ("stat <id> (<abbr>)").
func CategoriesOf(stats []draft.ScoringStat) ([]Category, []string) {
	var categories []Category
	var unknown []string
	for _, stat := range stats {
		category, ok := categoryOf(stat)
		if !ok {
			unknown = append(unknown, fmt.Sprintf("stat %d (%s)", stat.StatID, stat.Abbr))
			continue
		}
		categories = append(categories, category)
	}
	return categories, unknown
}

func categoryOf(stat draft.ScoringStat) (Category, bool) {
	kind, projected, ok := projection.YahooCategoryStat(stat.StatID)
	if !ok {
		return Category{}, false
	}
	category := Category{StatID: stat.StatID, Abbr: stat.Abbr, Kind: kind, Stat: projected, Direction: stat.Direction}
	switch projected {
	case projection.StatSavePercentage:
		category.Ratio, category.Decimals = RatioSavePercentage, SavePercentageDecimals
	case projection.StatGoalsAgainstAvg:
		category.Ratio, category.Decimals = RatioGoalsAgainstAverage, GoalsAgainstAverageDecimals
	default:
		if _, counted := componentOf(kind, projected); !counted {
			return Category{}, false
		}
	}
	return category, true
}
