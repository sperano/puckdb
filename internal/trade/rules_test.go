package trade

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
)

func snapshotWith(settings map[string]string) draft.RulesSnapshot {
	return draft.RulesSnapshot{Rules: draft.Rules{Settings: settings}}
}

func TestRulesForReadsTheTradeSettings(t *testing.T) {
	r := RulesFor(testSnapshot())

	assert.Equal(t, Rules{Deadline: day(3, 3).AddDate(1, 0, 0), DeadlineStated: true, Review: ReviewVote,
		ReviewDays: planner.Limit{Value: 2, Stated: true}, CantCut: CantCutNone}, r)
	assert.True(t, r.CantCutVerifiable())
}

func TestRulesForReadsACommissionerReview(t *testing.T) {
	r := RulesFor(snapshotWith(map[string]string{
		RuleTradeEndDate: "2027-03-03", RuleTradeRatifyType: "commish", RuleTradeRejectTime: "1", RuleCantCutList: "none",
	}))

	assert.Equal(t, ReviewCommissioner, r.Review)
	assert.Equal(t, planner.Limit{Value: 1, Stated: true}, r.ReviewDays)
	assert.Empty(t, r.Issues)
}

func TestRulesForSeparatesMissingFromUnsupportedSettings(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]string
		issues   []planner.RuleIssue
	}{
		{"nothing stated", map[string]string{}, []planner.RuleIssue{
			{Rule: RuleTradeEndDate, Kind: planner.IssueMissing, Detail: "not stated"},
			{Rule: RuleTradeRatifyType, Kind: planner.IssueMissing, Detail: "not stated"},
			{Rule: RuleTradeRejectTime, Kind: planner.IssueMissing, Detail: "not stated"},
			{Rule: RuleCantCutList, Kind: planner.IssueMissing, Detail: "not stated"},
		}},
		{"unreadable values", map[string]string{
			RuleTradeEndDate: "March 3", RuleTradeRatifyType: "owners", RuleTradeRejectTime: "-1", RuleCantCutList: "yahoo",
		}, []planner.RuleIssue{
			{Rule: RuleTradeEndDate, Kind: planner.IssueUnsupported, Detail: `value "March 3" is not a YYYY-MM-DD date`},
			{Rule: RuleTradeRatifyType, Kind: planner.IssueUnsupported, Detail: `value "owners" (known: none, commish, vote)`},
			{Rule: RuleTradeRejectTime, Kind: planner.IssueUnsupported, Detail: `value "-1" is not a non-negative integer`},
		}},
		{"no review needs no period", map[string]string{
			RuleTradeEndDate: "2027-03-03", RuleTradeRatifyType: "none", RuleCantCutList: "none",
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.issues, RulesFor(snapshotWith(tc.settings)).Issues)
		})
	}
}

func TestRulesProcessDay(t *testing.T) {
	today := day(12, 7)
	cases := []struct {
		name  string
		rules Rules
		want  int // days after today; -1 when unknown
	}{
		{"no review", Rules{Review: ReviewNone}, 0},
		{"league vote", Rules{Review: ReviewVote, ReviewDays: planner.Limit{Value: 2, Stated: true}}, 2},
		{"commissioner", Rules{Review: ReviewCommissioner, ReviewDays: planner.Limit{Value: 1, Stated: true}}, 1},
		{"review without a period", Rules{Review: ReviewVote}, -1},
		{"unknown review", Rules{ReviewDays: planner.Limit{Value: 2, Stated: true}}, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.rules.ProcessDay(today)
			if tc.want < 0 {
				assert.False(t, ok)
				assert.True(t, got.IsZero())
				return
			}
			assert.True(t, ok)
			assert.Equal(t, today.AddDate(0, 0, tc.want), got)
		})
	}
}

func TestRulesCantCutVerifiableOnlyWithoutAList(t *testing.T) {
	assert.False(t, Rules{CantCut: "yahoo"}.CantCutVerifiable())
	assert.False(t, Rules{}.CantCutVerifiable())
}
