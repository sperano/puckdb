package replay

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
)

// Rink bounds of a recorded coordinate, in feet from center ice.
const (
	rinkHalfLength = 100
	rinkHalfWidth  = 42
)

// Digit places of a situation code ([away goalie][away skaters][home
// skaters][home goalie]), counted from the right.
const (
	homeGoalieDigit  = 0
	homeSkatersDigit = 1
	awaySkatersDigit = 2
	awayGoalieDigit  = 3
)

// locatedTypes are the event types the play by play gives a coordinate.
var locatedTypes = map[string]bool{
	"faceoff": true, "hit": true, "giveaway": true, "takeaway": true, "goal": true,
	"shot-on-goal": true, "missed-shot": true, "blocked-shot": true, "penalty": true,
}

// shootoutShotTypes are the play-by-play types of a shootout attempt.
var shootoutShotTypes = map[string]bool{
	"goal": true, "shot-on-goal": true, "missed-shot": true, "failed-shot-attempt": true,
}

// boundaryAfterChange are the event types that happen on the ice of the
// segment starting at their clock (play resumes after the change); every
// other event belongs to the segment ending at its clock.
var boundaryAfterChange = map[string]bool{"faceoff": true, "period-start": true}

// placedEvent is a raw event with its parsed clock.
type placedEvent struct {
	raw   RawEvent
	clock int32
}

// normalizeEvents places every usable event on the timeline in its total
// order, with its location, running score, highlight and segment.
func (b *builder) normalizeEvents(segments []Segment) []Event {
	if len(b.in.Events) == 0 {
		for _, p := range b.periods {
			if p.Type != PeriodShootout {
				b.gaps = append(b.gaps, Gap{Kind: GapNoPlayByPlay, Period: p.Number, Start: 0, End: p.End})
			}
		}
		return []Event{}
	}
	placed := b.placeEvents()
	b.checkSortOrder(placed)
	highlights := b.highlightsByEvent(placed)
	locate := newSegmentIndex(segments)
	events := make([]Event, len(placed))
	var score Score
	for i, pe := range placed {
		e := b.event(pe)
		e.Seq = i
		score = b.advanceScore(score, pe.raw, e.PeriodType)
		e.Score = score
		b.attachHighlight(&e, pe.raw, highlights[e.EventID])
		e.Segment = locate.segmentFor(e)
		events[i] = e
	}
	return events
}

// placeEvents parses each event's clock, drops those it cannot place and
// sorts the rest: period, clock, the feed's sort order, then event ID.
func (b *builder) placeEvents() []placedEvent {
	placed := make([]placedEvent, 0, len(b.in.Events))
	for _, raw := range b.in.Events {
		p, ok := b.byNumber[raw.Period]
		clock, okClock := parseClock(raw.Clock)
		switch {
		case !ok:
			b.issue(Issue{Kind: IssueEventPeriodUnknown, Period: raw.Period, EventID: raw.EventID,
				Detail: fmt.Sprintf("%s in period %d, not in the game; dropped", raw.Type, raw.Period)})
			continue
		case !okClock:
			b.issue(Issue{Kind: IssueEventClockInvalid, Period: raw.Period, EventID: raw.EventID,
				Detail: fmt.Sprintf("%s at %q; dropped", raw.Type, raw.Clock)})
			continue
		case p.Type == PeriodShootout:
			clock = 0 // untimed: the feed stores 00:00 throughout
		case clock > p.End:
			b.issue(Issue{Kind: IssueEventOutsidePeriod, Period: raw.Period, EventID: raw.EventID,
				Detail: fmt.Sprintf("%s at %d s, after the period's end at %d s; dropped", raw.Type, clock, p.End)})
			continue
		}
		placed = append(placed, placedEvent{raw: raw, clock: clock})
	}
	slices.SortFunc(placed, func(x, y placedEvent) int {
		return cmp.Or(cmp.Compare(x.raw.Period, y.raw.Period), cmp.Compare(x.clock, y.clock),
			cmp.Compare(x.raw.SortOrder, y.raw.SortOrder), cmp.Compare(x.raw.EventID, y.raw.EventID))
	})
	return placed
}

// checkSortOrder reports each event the feed sorted before the event
// placed just before it in the same period (clocked earlier, since equal
// clocks are ordered by sort order); only adjacent events are compared.
func (b *builder) checkSortOrder(placed []placedEvent) {
	for i := 1; i < len(placed); i++ {
		prev, cur := placed[i-1].raw, placed[i].raw
		if prev.Period == cur.Period && cur.SortOrder < prev.SortOrder {
			b.issue(Issue{Kind: IssueSortOrderConflict, Period: cur.Period, EventID: cur.EventID,
				Detail: fmt.Sprintf("sort order %d below the %d of event %d, clocked earlier; clock order kept", cur.SortOrder, prev.SortOrder, prev.EventID)})
		}
	}
}

// event converts one placed event, without score, highlight or segment.
func (b *builder) event(pe placedEvent) Event {
	raw, p := pe.raw, b.byNumber[pe.raw.Period]
	e := Event{
		EventID: raw.EventID, SortOrder: raw.SortOrder, Period: raw.Period, PeriodType: p.Type,
		Clock: pe.clock, GameSecond: p.Start + pe.clock, Type: raw.Type, TeamID: raw.OwnerTeamID,
		Players: slices.Clone(raw.Players), ShotType: raw.ShotType, Reason: raw.Reason,
		Highlight: HighlightNotApplicable,
	}
	if e.Players == nil {
		e.Players = []Player{}
	}
	if raw.Situation != nil {
		e.Situation = decodeSituation(*raw.Situation)
	}
	if raw.Type == "penalty" {
		e.Penalty = &Penalty{TypeCode: raw.PenaltyTypeCode, DescKey: raw.PenaltyDescKey}
		if raw.PenaltyMinutes != nil {
			e.Penalty.Minutes = *raw.PenaltyMinutes
		}
	}
	e.Location = b.location(raw)
	return e
}

// location keeps a recorded coordinate inside the rink; an expected one
// that is missing or off the rink is reported.
func (b *builder) location(raw RawEvent) *Location {
	if raw.X == nil || raw.Y == nil {
		if locatedTypes[raw.Type] {
			b.issue(Issue{Kind: IssueMissingCoordinates, Period: raw.Period, EventID: raw.EventID,
				Detail: raw.Type + " without coordinates; shown without a location"})
		}
		return nil
	}
	x, y := *raw.X, *raw.Y
	if x < -rinkHalfLength || x > rinkHalfLength || y < -rinkHalfWidth || y > rinkHalfWidth {
		b.issue(Issue{Kind: IssueCoordinatesOffRink, Period: raw.Period, EventID: raw.EventID,
			Detail: fmt.Sprintf("%s at (%d, %d), off the rink; shown without a location", raw.Type, x, y)})
		return nil
	}
	return &Location{X: x, Y: y, Zone: raw.Zone}
}

func decodeSituation(code int32) *Situation {
	digit := func(place int) int32 {
		c := code
		for range place {
			c /= decimalBase
		}
		return c % decimalBase
	}
	return &Situation{
		Code: code, AwayGoalie: digit(awayGoalieDigit), AwaySkaters: digit(awaySkatersDigit),
		HomeSkaters: digit(homeSkatersDigit), HomeGoalie: digit(homeGoalieDigit),
	}
}

// advanceScore counts a timed goal for its owner club and checks the
// feed's running score on it against the count.
func (b *builder) advanceScore(score Score, raw RawEvent, pt PeriodType) Score {
	if raw.Type != "goal" || pt == PeriodShootout {
		return score
	}
	switch {
	case raw.OwnerTeamID != nil && *raw.OwnerTeamID == b.in.Game.HomeTeamID:
		score.Home++
	case raw.OwnerTeamID != nil && *raw.OwnerTeamID == b.in.Game.AwayTeamID:
		score.Away++
	default:
		b.issue(Issue{Kind: IssueGoalWithoutTeam, Period: raw.Period, EventID: raw.EventID,
			Detail: "goal without one of the two clubs as owner; not counted"})
		return score
	}
	if raw.HomeScore != nil && raw.AwayScore != nil && (*raw.HomeScore != score.Home || *raw.AwayScore != score.Away) {
		b.issue(Issue{Kind: IssueEventScoreMismatch, Period: raw.Period, EventID: raw.EventID,
			Detail: fmt.Sprintf("feed says %d-%d (home-away), goal events count %d-%d", *raw.HomeScore, *raw.AwayScore, score.Home, score.Away)})
	}
	return score
}

// highlightsByEvent indexes goal_highlights by event, reporting rows whose
// event is not a placed goal, and naming a goal event Build dropped.
func (b *builder) highlightsByEvent(placed []placedEvent) map[int64]RawHighlight {
	goals := map[int64]bool{}
	for _, pe := range placed {
		if pe.raw.Type == "goal" {
			goals[pe.raw.EventID] = true
		}
	}
	stored := map[int64]bool{}
	for _, raw := range b.in.Events {
		if raw.Type == "goal" {
			stored[raw.EventID] = true
		}
	}
	byEvent := map[int64]RawHighlight{}
	for _, h := range b.in.Highlights {
		if !goals[h.EventID] {
			detail := "goal highlight row without a goal event; ignored"
			if stored[h.EventID] {
				detail = "goal highlight row of a goal event dropped from the timeline; ignored"
			}
			b.issue(Issue{Kind: IssueHighlightWithoutGoal, Period: h.Period, EventID: h.EventID, PlayerID: h.PlayerID,
				Detail: detail})
			continue
		}
		byEvent[h.EventID] = h
	}
	return byEvent
}

// attachHighlight gives a goal its clip: the play by play's when it has a
// URL, else the goal_highlights row's.
func (b *builder) attachHighlight(e *Event, raw RawEvent, h RawHighlight) {
	if e.Type != "goal" {
		return
	}
	kept := "neither has a URL, no clip kept"
	switch {
	case raw.HighlightURL != "":
		e.HighlightURL, e.HighlightClipID = raw.HighlightURL, raw.HighlightClipID
		kept = "play by play kept"
	case h.URL != "":
		e.HighlightURL, e.HighlightClipID = h.URL, h.ClipID
		kept = "goal highlight kept, the play by play has no URL"
	}
	if raw.HighlightClipID != nil && h.ClipID != nil && *raw.HighlightClipID != *h.ClipID {
		b.issue(Issue{Kind: IssueHighlightConflict, Period: e.Period, EventID: e.EventID,
			Detail: fmt.Sprintf("play by play clip %d, goal highlight clip %d; %s", *raw.HighlightClipID, *h.ClipID, kept)})
	}
	e.Highlight = HighlightUnavailable
	if e.HighlightURL != "" {
		e.Highlight = HighlightAvailable
	}
}

// segmentIndex finds the segment of an event.
type segmentIndex struct {
	byPeriod map[int32][]int // indexes into the segments, in order
	segments []Segment
}

func newSegmentIndex(segments []Segment) segmentIndex {
	idx := segmentIndex{byPeriod: map[int32][]int{}, segments: segments}
	for i, s := range segments {
		idx.byPeriod[s.Period] = append(idx.byPeriod[s.Period], i)
	}
	return idx
}

// segmentFor returns the index of the segment an event happened in, or -1.
// At a line change (a segment boundary at the event's clock), a faceoff or
// period start belongs to the segment starting there and every other event
// to the segment ending there, so a goal is credited to the players on ice
// when it went in, not to the line that came out after it.
func (idx segmentIndex) segmentFor(e Event) int {
	list := idx.byPeriod[e.Period]
	if len(list) == 0 || e.PeriodType == PeriodShootout {
		return -1
	}
	if boundaryAfterChange[e.Type] {
		// First segment ending after the clock; the last one at the period's end.
		k := sort.Search(len(list), func(k int) bool { return idx.segments[list[k]].End > e.Clock })
		return list[min(k, len(list)-1)]
	}
	// First segment ending at or after the clock (the first one at 0).
	k := sort.Search(len(list), func(k int) bool { return idx.segments[list[k]].End >= e.Clock })
	return list[min(k, len(list)-1)]
}
