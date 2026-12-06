package replay

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Bounds on one game's rows. The longest recorded games (five or six
// overtimes) stay far below them; a game above any is refused, never cut.
const (
	MaxEvents     = 4000
	MaxShifts     = 6000
	MaxHighlights = 200
	MaxAttempts   = 200
)

// Period lengths in seconds.
const (
	regulationSeconds      = 20 * secondsPerMinute
	regularSeasonOTSeconds = 5 * secondsPerMinute
	playoffOTSeconds       = 20 * secondsPerMinute
	// defaultRegulationPeriods applies when the game row stores none.
	defaultRegulationPeriods = 3

	secondsPerMinute = 60
	decimalBase      = 10
)

// ErrTooLarge is returned for a game with more rows than the bounds allow.
var ErrTooLarge = errors.New("game exceeds the replay timeline bounds")

// clockPattern accepts the "MM:SS" clock the shift chart and play by play
// store.
var clockPattern = regexp.MustCompile(`^[0-9]{1,2}:[0-5][0-9]$`)

// parseClock converts an "MM:SS" clock to seconds.
func parseClock(clock string) (int32, bool) {
	if !clockPattern.MatchString(clock) {
		return 0, false
	}
	minutes, seconds, _ := strings.Cut(clock, ":")
	m, _ := strconv.ParseInt(minutes, decimalBase, 32)
	s, _ := strconv.ParseInt(seconds, decimalBase, 32)
	return int32(m*secondsPerMinute + s), true
}

// checkBounds refuses an input above the row bounds.
func checkBounds(in Input) error {
	for _, b := range []struct {
		what     string
		n, limit int
	}{
		{"events", len(in.Events), MaxEvents},
		{"shifts", len(in.Shifts), MaxShifts},
		{"highlights", len(in.Highlights), MaxHighlights},
		{"shootout attempts", len(in.Shootout), MaxAttempts},
	} {
		if b.n > b.limit {
			return fmt.Errorf("%w: %d %s, at most %d", ErrTooLarge, b.n, b.what, b.limit)
		}
	}
	return nil
}

// Build normalizes one game's rows into its timeline.
func Build(in Input) (Timeline, error) {
	if err := checkBounds(in); err != nil {
		return Timeline{}, err
	}
	b := &builder{in: in}
	b.periods = buildPeriods(in, &b.issues)
	b.byNumber = map[int32]*Period{}
	for i := range b.periods {
		b.byNumber[b.periods[i].Number] = &b.periods[i]
	}
	shifts := b.normalizeShifts()
	segments := b.buildSegments(shifts)
	events := b.normalizeEvents(segments)
	final := b.finalScore(events)
	t := Timeline{
		Game:     in.Game,
		Periods:  b.periods,
		Duration: duration(b.periods),
		Events:   events,
		Shifts:   shifts,
		Segments: segments,
		Shootout: slices.Clone(in.Shootout),
		Final:    final,
		Gaps:     b.gaps,
		Issues:   b.issues,
	}
	if t.Shootout == nil {
		t.Shootout = []Attempt{}
	}
	if t.Gaps == nil {
		t.Gaps = []Gap{}
	}
	if t.Issues == nil {
		t.Issues = []Issue{}
	}
	sortIssues(t.Issues)
	t.Coverage = coverage(t)
	return t, nil
}

// builder carries the state shared by Build's steps.
type builder struct {
	in       Input
	periods  []Period
	byNumber map[int32]*Period
	gaps     []Gap
	issues   []Issue
}

func (b *builder) issue(i Issue) { b.issues = append(b.issues, i) }

// periodFacts is what the rows say about one period.
type periodFacts struct {
	eventType  PeriodType // the period type its events carry, "" without one
	periodEnd  *int32     // the period-end event's clock
	lastClock  int32      // the latest valid event clock
	lastShift  int32      // the latest valid shift end
	shiftCount int
}

// buildPeriods lists every period the rows or a final game's header name,
// in order, with its type, length, end and game-second offset.
func buildPeriods(in Input, issues *[]Issue) []Period {
	facts := collectPeriodFacts(in)
	numbers := slices.Sorted(maps.Keys(facts))
	periods := make([]Period, 0, len(numbers))
	var offset int32
	for i, n := range numbers {
		f := facts[n]
		p := Period{Number: n, Type: periodType(in.Game, n, f), Start: offset, ShiftChart: f.shiftCount > 0}
		p.Length = periodLength(in.Game, p.Type)
		p.End = periodEnd(in, p, f, i == len(numbers)-1, issues)
		offset += p.End
		periods = append(periods, p)
	}
	return periods
}

func collectPeriodFacts(in Input) map[int32]*periodFacts {
	facts := map[int32]*periodFacts{}
	get := func(n int32) *periodFacts {
		if facts[n] == nil {
			facts[n] = &periodFacts{}
		}
		return facts[n]
	}
	if in.Game.IsFinal() {
		for n := int32(1); n <= in.Game.LastPeriod; n++ {
			get(n)
		}
	}
	for _, e := range in.Events {
		if e.Period < 1 {
			continue
		}
		f := get(e.Period)
		if f.eventType == "" {
			f.eventType = e.PeriodType
		}
		clock, ok := parseClock(e.Clock)
		if !ok {
			continue
		}
		f.lastClock = max(f.lastClock, clock)
		if e.Type == "period-end" {
			f.periodEnd = &clock
		}
	}
	// A final game's header and play by play name every period it had; a
	// shift outside them is reported, not a period. A game in progress may
	// have shifts in a period its feed has not reached yet.
	for _, s := range in.Shifts {
		if s.Period < 1 {
			continue
		}
		f, ok := facts[s.Period]
		if !ok && in.Game.IsFinal() {
			continue
		}
		if !ok {
			f = get(s.Period)
		}
		f.shiftCount++
		if end, okEnd := parseClock(s.End); okEnd {
			f.lastShift = max(f.lastShift, end)
		}
	}
	return facts
}

// periodType takes the type the period's events carry; without events, a
// period up to the regulation count is regulation, the final game's last
// period is what the header says, and anything else is overtime.
func periodType(g Game, n int32, f *periodFacts) PeriodType {
	if f.eventType != "" {
		return f.eventType
	}
	regulation := g.MaxRegulationPeriods
	if regulation <= 0 {
		regulation = defaultRegulationPeriods
	}
	switch {
	case n <= regulation:
		return PeriodRegulation
	case n == g.LastPeriod && g.LastPeriodType == PeriodShootout:
		return PeriodShootout
	default:
		return PeriodOvertime
	}
}

func periodLength(g Game, t PeriodType) int32 {
	switch t {
	case PeriodShootout:
		return 0
	case PeriodOvertime:
		if g.IsPlayoff() {
			return playoffOTSeconds
		}
		return regularSeasonOTSeconds
	default:
		return regulationSeconds
	}
}

// periodEnd is the period-end event's clock (at most the nominal length).
// Without one, the last period of a game in progress ends at its latest
// event or shift end, a final game's last overtime (decided by a goal the
// feed may not close) at its last event, and any other timed period at its
// nominal length; the missing period end is reported only when the game has
// play by play (without any, the whole feed is a gap, not an issue).
func periodEnd(in Input, p Period, f *periodFacts, last bool, issues *[]Issue) int32 {
	if p.Type == PeriodShootout {
		return 0
	}
	if f.periodEnd != nil {
		return min(*f.periodEnd, p.Length)
	}
	if last && !in.Game.IsFinal() {
		return min(max(f.lastClock, f.lastShift), p.Length)
	}
	if len(in.Events) == 0 {
		return p.Length // the whole play by play is missing: a gap, not an issue
	}
	end := p.Length
	if last && p.Type == PeriodOvertime && f.lastClock > 0 {
		end = min(f.lastClock, p.Length)
	}
	*issues = append(*issues, Issue{
		Kind: IssuePeriodEndMissing, Period: p.Number,
		Detail: fmt.Sprintf("no period-end event; period ends at %d s", end),
	})
	return end
}

// sortIssues orders issues by period (game-wide ones first), event,
// player, club, kind and detail, so the same rows always give the same list.
func sortIssues(issues []Issue) {
	slices.SortStableFunc(issues, func(a, b Issue) int {
		return cmp.Or(cmp.Compare(a.Period, b.Period), cmp.Compare(a.EventID, b.EventID),
			cmp.Compare(a.PlayerID, b.PlayerID), cmp.Compare(a.TeamID, b.TeamID),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Detail, b.Detail))
	})
}

func duration(periods []Period) int32 {
	var d int32
	for _, p := range periods {
		d += p.End
	}
	return d
}

func coverage(t Timeline) Coverage {
	c := Coverage{Events: len(t.Events), Shifts: len(t.Shifts), TimedSeconds: t.Duration}
	for _, e := range t.Events {
		if locatedTypes[e.Type] {
			c.LocatableEvents++
		}
		if e.Location != nil {
			c.LocatedEvents++
		}
		if e.Type == "goal" {
			c.Goals++
			if e.Highlight == HighlightAvailable {
				c.GoalHighlights++
			}
		}
	}
	for _, s := range t.Segments {
		if !s.Home.empty() && !s.Away.empty() {
			c.OnIceSeconds += s.End - s.Start
		}
	}
	return c
}
