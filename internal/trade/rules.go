package trade

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
)

// Yahoo trade settings read from the rules snapshot (RuleIssue.Rule).
const (
	RuleTradeEndDate    = "trade_end_date"
	RuleTradeRatifyType = "trade_ratify_type"
	RuleTradeRejectTime = "trade_reject_time"
	RuleCantCutList     = "cant_cut_list"
)

// Review is how an accepted trade is reviewed before it processes (Yahoo
// trade_ratify_type).
type Review string

const (
	// ReviewNone processes an accepted trade at once.
	ReviewNone Review = "none"
	// ReviewCommissioner lets the commissioner veto it during the review
	// period.
	ReviewCommissioner Review = "commish"
	// ReviewVote lets the league vote it down during the review period.
	ReviewVote Review = "vote"
)

var knownReviews = []string{string(ReviewNone), string(ReviewCommissioner), string(ReviewVote)}

// CantCutNone is the cant_cut_list value of a league whose managers may drop
// any player; any other list (Yahoo's own) is not imported.
const CantCutNone = "none"

// Rules are the league's trade settings. Like planner.Constraints, a setting
// that is not stated or not understood is a RuleIssue and never a default.
type Rules struct {
	// Deadline is the last fantasy day a trade may be made; meaningful only
	// when DeadlineStated.
	Deadline       time.Time
	DeadlineStated bool
	// Review is empty when missing or unsupported.
	Review Review
	// ReviewDays is the review period (Yahoo trade_reject_time).
	ReviewDays planner.Limit
	// CantCut is the cant_cut_list value; empty when missing.
	CantCut string
	Issues  []planner.RuleIssue
}

// RulesFor reads the trade settings of a rules snapshot. Every issue is
// non-blocking: an unusable setting makes a scenario unknown, not the league
// unplannable.
func RulesFor(snapshot draft.RulesSnapshot) Rules {
	settings := snapshot.Rules.Settings
	var r Rules
	if value, ok := r.setting(settings, RuleTradeEndDate); ok {
		deadline, err := time.Parse(time.DateOnly, value)
		if err != nil {
			r.addIssue(RuleTradeEndDate, planner.IssueUnsupported, fmt.Sprintf("value %q is not a YYYY-MM-DD date", value))
		} else {
			r.Deadline, r.DeadlineStated = deadline, true
		}
	}
	if value, ok := r.setting(settings, RuleTradeRatifyType); ok {
		if slices.Contains(knownReviews, value) {
			r.Review = Review(value)
		} else {
			r.addIssue(RuleTradeRatifyType, planner.IssueUnsupported,
				fmt.Sprintf("value %q (known: %s)", value, strings.Join(knownReviews, ", ")))
		}
	}
	r.readReviewDays(settings)
	if value, ok := r.setting(settings, RuleCantCutList); ok {
		r.CantCut = value
	}
	return r
}

// readReviewDays reads trade_reject_time, which only a reviewed trade needs:
// the rules omit a zero period, so its absence is an issue only when the
// review is not none.
func (r *Rules) readReviewDays(settings map[string]string) {
	value, ok := settings[RuleTradeRejectTime]
	if !ok {
		if r.Review != ReviewNone {
			r.addIssue(RuleTradeRejectTime, planner.IssueMissing, "not stated")
		}
		return
	}
	days, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || days < 0 {
		r.addIssue(RuleTradeRejectTime, planner.IssueUnsupported, fmt.Sprintf("value %q is not a non-negative integer", value))
		return
	}
	r.ReviewDays = planner.Limit{Value: days, Stated: true}
}

func (r *Rules) setting(settings map[string]string, name string) (string, bool) {
	value, ok := settings[name]
	if !ok {
		r.addIssue(name, planner.IssueMissing, "not stated")
	}
	return value, ok
}

func (r *Rules) addIssue(rule string, kind planner.IssueKind, detail string) {
	r.Issues = append(r.Issues, planner.RuleIssue{Rule: rule, Kind: kind, Detail: detail})
}

// ProcessDay is the fantasy day a trade accepted on today processes, so the
// first day its players play for their new team: today without review, else
// the day the review period ends. ok is false when the review or its period
// is not known.
func (r Rules) ProcessDay(today time.Time) (time.Time, bool) {
	switch {
	case r.Review == ReviewNone:
		return today, true
	case r.Review == "" || !r.ReviewDays.Stated:
		return time.Time{}, false
	default:
		return today.AddDate(0, 0, r.ReviewDays.Value), true
	}
}

// CantCutVerifiable reports whether a drop can be checked against the
// league's can't-cut list: only a league stating it has none.
func (r Rules) CantCutVerifiable() bool {
	return r.CantCut == CantCutNone
}
