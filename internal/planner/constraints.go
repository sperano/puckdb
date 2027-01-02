// Package planner models what a weekly roster and streaming planner may do in
// one imported Yahoo league: the league's constraints normalized from its
// rules snapshot (daily slots, roster locks, fantasy-day time zone, waiver
// delays, acquisition limits, the scoring categories the planner supports)
// and, for one team's roster over a window of days, how many games its
// players can actually start each day. Optimize compares the no-move
// baseline with bounded add/drop sequences over the window, valuing each
// start with the player's projected per-game line. It recommends, and
// submits nothing.
//
// A rule the snapshot does not state is a missing rule; a rule it states in a
// form the planner does not model is an unsupported rule. Both are reported
// as RuleIssue values and neither is replaced by a default.
package planner

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/resource"
)

// IssueKind says why the planner cannot use a rule as it is.
type IssueKind string

const (
	// IssueMissing means the league's rules do not state the rule.
	IssueMissing IssueKind = "missing"
	// IssueUnsupported means the rules state it in a form the planner does
	// not model.
	IssueUnsupported IssueKind = "unsupported"
)

// Rule names used in RuleIssue.Rule. The Yahoo settings names are kept for
// the rules read from Settings.
const (
	RuleSource         = "rules_source"
	RuleScoringType    = "scoring_type"
	RuleCategories     = "categories"
	RuleRosterSlots    = "roster_slots"
	RuleWaiverTime     = "waiver_time"
	RuleWaiverType     = "waiver_type"
	RuleWaiverRule     = "waiver_rule"
	RuleUsesFAAB       = "uses_faab"
	RuleMaxAdds        = "max_adds"
	RuleMaxWeeklyAdds  = "max_weekly_adds"
	RuleMinGoalieGames = "min_games_played"
)

// RuleIssue is one rule the planner cannot use as the league states it.
type RuleIssue struct {
	Rule   string
	Kind   IssueKind
	Detail string
	// Blocking issues stop planning: no start count or plan is computed
	// while one is present.
	Blocking bool
}

func (i RuleIssue) String() string {
	return fmt.Sprintf("%s %s: %s", i.Kind, i.Rule, i.Detail)
}

// ErrUnsupportedLeague wraps the blocking issues of a league's constraints.
var ErrUnsupportedLeague = errors.New("league rules cannot be planned")

// LockPolicy is when a player's roster slot stops being editable for a day.
type LockPolicy string

// LockAtGameStart locks each player at his own game's scheduled start, for
// the rest of the fantasy day. Yahoo's league settings resource carries no
// lock setting for hockey, so this is the platform rule the planner assumes
// (see Constraints.Assumptions).
const LockAtGameStart LockPolicy = "game_start"

// Limit is a count the league may or may not state.
type Limit struct {
	Value int
	// Stated is false when the rules do not give the value.
	Stated bool
}

// WaiverRules are the league's waiver settings.
type WaiverRules struct {
	// Days is how long a player stays on waivers (Yahoo waiver_time).
	Days Limit
	// Type is Yahoo's waiver_type: R (rolling priority) or FR (FAAB with
	// rolling priority as tiebreak); empty when missing or unsupported.
	Type string
	// Rule is Yahoo's waiver_rule: all or continuous; empty when missing or
	// unsupported.
	Rule string
	// FAAB is true when the league uses a free agent acquisition budget;
	// meaningful only when FAABStated.
	FAAB       bool
	FAABStated bool
}

// AcquisitionLimits are the league's add limits. A limit that is not stated
// is reported as a non-blocking missing rule: the planner never assumes
// either a limit or the absence of one.
type AcquisitionLimits struct {
	Season Limit
	Weekly Limit
}

// Constraints is everything the planner needs from a league's rules.
type Constraints struct {
	Season    int
	LeagueID  int
	LeagueKey string
	RulesHash string
	// Scoring holds the league's scoring stats; it is set only when every
	// scoring stat is one the planner supports.
	Scoring draft.Scoring
	// StartingSlots are the daily slots whose players score.
	StartingSlots []draft.RosterSlot
	// BenchSlots counts the ordinary bench seats.
	BenchSlots int
	// ReserveSlots are the IR, IR+ and NA slots.
	ReserveSlots []draft.RosterSlot
	Lock         LockPolicy
	// DayZone is the time zone whose calendar date is a fantasy day.
	DayZone        *time.Location
	Waivers        WaiverRules
	Acquisitions   AcquisitionLimits
	MinGoalieGames Limit
	Issues         []RuleIssue
	// Assumptions lists the platform rules the planner applies without the
	// league stating them.
	Assumptions []string
}

// Yahoo setting values the planner models.
var (
	supportedWaiverTypes = []string{"R", "FR"}
	supportedWaiverRules = []string{"all", "continuous"}
)

const (
	yahooFalse = "0"
	yahooTrue  = "1"
)

// Assumptions every Constraints value carries.
var platformAssumptions = []string{
	"Yahoo platform behaviour, not a league rule or deadline: each player's lineup slot can be changed until his own game's scheduled start, then stays fixed for the rest of the fantasy day (Yahoo states no lock setting for hockey)",
	"a fantasy day is a calendar day in " + resource.YahooFantasyDayZone,
	"a waiver claim processes, and its player can start, on the day his waiver period ends",
	"a player in an IR, IR+ or NA slot stays there: he is never counted as a start",
	"weekly add limits count the fantasy week from Monday",
}

var dayZone = mustLoadLocation(resource.YahooFantasyDayZone)

func mustLoadLocation(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return location
}

// ConstraintsFor normalizes a rules snapshot. It never fails: every rule it
// cannot use is in Issues, and Err reports the blocking ones.
func ConstraintsFor(snapshot draft.RulesSnapshot) Constraints {
	rules := snapshot.Rules
	c := Constraints{
		Season: rules.Season, LeagueID: rules.LeagueID, LeagueKey: rules.LeagueKey, RulesHash: snapshot.Hash,
		Lock: LockAtGameStart, DayZone: dayZone, Assumptions: slices.Clone(platformAssumptions),
	}
	if snapshot.Source != draft.SourceYahooAPI {
		c.addIssue(RuleSource, IssueMissing, true,
			fmt.Sprintf("rules are a %s copy of %s, not the league's own settings", snapshot.Source, snapshot.SourceLeagueKey))
	}
	c.readScoring(snapshot)
	c.readSlots(rules.RosterSlots)
	c.readWaivers(rules.Settings)
	c.Acquisitions.Season = c.readCount(rules.Settings, RuleMaxAdds, false)
	c.Acquisitions.Weekly = c.readCount(rules.Settings, RuleMaxWeeklyAdds, false)
	c.MinGoalieGames = c.readCount(rules.Settings, RuleMinGoalieGames, false)
	return c
}

// Err returns an error wrapping ErrUnsupportedLeague that lists every
// blocking issue, or nil when none blocks planning.
func (c Constraints) Err() error {
	var blocking []string
	for _, issue := range c.Issues {
		if issue.Blocking {
			blocking = append(blocking, issue.String())
		}
	}
	if len(blocking) == 0 {
		return nil
	}
	return fmt.Errorf("season %d league %s: %w: %s", c.Season, c.LeagueKey, ErrUnsupportedLeague, strings.Join(blocking, "; "))
}

// StartingSlotUnits counts the seats of the starting slots.
func (c Constraints) StartingSlotUnits() int {
	units := 0
	for _, slot := range c.StartingSlots {
		units += slot.Count
	}
	return units
}

// ActiveRosterSize counts the starting and bench seats: the players a team
// may hold outside reserve slots.
func (c Constraints) ActiveRosterSize() int {
	return c.StartingSlotUnits() + c.BenchSlots
}

func (c *Constraints) addIssue(rule string, kind IssueKind, blocking bool, detail string) {
	c.Issues = append(c.Issues, RuleIssue{Rule: rule, Kind: kind, Detail: detail, Blocking: blocking})
}

// readScoring keeps the league's scoring only for category leagues whose
// every scoring stat has a projection.
func (c *Constraints) readScoring(snapshot draft.RulesSnapshot) {
	scoringType := snapshot.Rules.ScoringType
	format, known := draft.ScoringFormatOf(scoringType)
	switch {
	case scoringType == "":
		c.addIssue(RuleScoringType, IssueMissing, true, "not stated")
		return
	case !known:
		c.addIssue(RuleScoringType, IssueUnsupported, true, fmt.Sprintf("unknown scoring type %q", scoringType))
		return
	case format != draft.FormatCategories:
		c.addIssue(RuleScoringType, IssueUnsupported, true,
			fmt.Sprintf("%s scoring (%s); the planner supports category leagues only", format, scoringType))
		return
	}
	scoring, err := draft.ScoringFor(snapshot)
	if err != nil {
		c.addIssue(RuleCategories, IssueMissing, true, err.Error())
		return
	}
	var unsupported []string
	for _, stat := range scoring.Stats {
		if _, _, ok := projection.YahooCategoryStat(stat.StatID); !ok {
			unsupported = append(unsupported, fmt.Sprintf("stat %d (%s)", stat.StatID, stat.Abbr))
		}
	}
	if len(unsupported) > 0 {
		c.addIssue(RuleCategories, IssueUnsupported, true, "no projection for "+strings.Join(unsupported, ", "))
		return
	}
	c.Scoring = scoring
}

func (c *Constraints) readSlots(slots []draft.RosterSlot) {
	if len(slots) == 0 {
		c.addIssue(RuleRosterSlots, IssueMissing, true, "the rules list no roster positions")
		return
	}
	for _, slot := range slots {
		switch slot.Kind() {
		case draft.SlotKindStarting:
			c.StartingSlots = append(c.StartingSlots, slot)
		case draft.SlotKindBench:
			c.BenchSlots += slot.Count
		case draft.SlotKindReserve:
			c.ReserveSlots = append(c.ReserveSlots, slot)
		default:
			c.addIssue(RuleRosterSlots, IssueUnsupported, true, fmt.Sprintf("roster position %q", slot.Position))
		}
	}
	if len(c.StartingSlots) == 0 {
		c.addIssue(RuleRosterSlots, IssueMissing, true, "the rules list no starting positions")
	}
}

func (c *Constraints) readWaivers(settings map[string]string) {
	c.Waivers.Days = c.readCount(settings, RuleWaiverTime, true)
	c.Waivers.Type = c.readChoice(settings, RuleWaiverType, supportedWaiverTypes)
	c.Waivers.Rule = c.readChoice(settings, RuleWaiverRule, supportedWaiverRules)
	switch value, ok := settings[RuleUsesFAAB]; {
	case !ok:
		c.addIssue(RuleUsesFAAB, IssueMissing, false, "not stated")
	case value == yahooTrue, value == yahooFalse:
		c.Waivers.FAAB, c.Waivers.FAABStated = value == yahooTrue, true
	default:
		c.addIssue(RuleUsesFAAB, IssueUnsupported, false, fmt.Sprintf("value %q", value))
	}
}

// readCount reads a non-negative integer setting.
func (c *Constraints) readCount(settings map[string]string, name string, blocking bool) Limit {
	value, ok := settings[name]
	if !ok {
		c.addIssue(name, IssueMissing, blocking, "not stated")
		return Limit{}
	}
	count, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || count < 0 {
		c.addIssue(name, IssueUnsupported, blocking, fmt.Sprintf("value %q is not a non-negative integer", value))
		return Limit{}
	}
	return Limit{Value: count, Stated: true}
}

// readChoice reads a setting the planner knows only some values of; neither
// a missing nor an unknown value blocks planning, since it decides claim
// order, not when a player can start.
func (c *Constraints) readChoice(settings map[string]string, name string, known []string) string {
	value, ok := settings[name]
	if !ok {
		c.addIssue(name, IssueMissing, false, "not stated")
		return ""
	}
	if !slices.Contains(known, value) {
		c.addIssue(name, IssueUnsupported, false, fmt.Sprintf("value %q (known: %s)", value, strings.Join(known, ", ")))
		return ""
	}
	return value
}
