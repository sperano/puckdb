package replay

import (
	"cmp"
	"fmt"
	"slices"
)

// Most players a club can have on the ice at once: six (five skaters and a
// goalie, or six skaters with the net empty).
const (
	maxPlayersOnIce = 6
	maxGoaliesOnIce = 1
)

// normalizeShifts keeps the usable shifts of the two clubs, clamped to
// their period, with each player's duplicates and overlaps merged, sorted
// by period, start, club, player.
func (b *builder) normalizeShifts() []Shift {
	type key struct {
		period         int32
		player, teamID int64
	}
	byPlayer := map[key][]Shift{}
	for _, raw := range b.in.Shifts {
		s, ok := b.usableShift(raw)
		if ok {
			k := key{s.Period, s.PlayerID, s.TeamID}
			byPlayer[k] = append(byPlayer[k], s)
		}
	}
	shifts := []Shift{}
	for _, list := range byPlayer {
		shifts = append(shifts, b.mergePlayerShifts(list)...)
	}
	slices.SortFunc(shifts, compareShifts)
	return shifts
}

func compareShifts(a, b Shift) int {
	return cmp.Or(cmp.Compare(a.Period, b.Period), cmp.Compare(a.Start, b.Start),
		cmp.Compare(a.TeamID, b.TeamID), cmp.Compare(a.PlayerID, b.PlayerID), cmp.Compare(a.End, b.End))
}

// usableShift validates one stored shift, reporting why it is dropped or
// cut.
func (b *builder) usableShift(raw RawShift) (Shift, bool) {
	base := Issue{Period: raw.Period, PlayerID: raw.PlayerID, TeamID: raw.TeamID}
	report := func(kind IssueKind, format string, args ...any) {
		i := base
		i.Kind, i.Detail = kind, fmt.Sprintf("shift %d: ", raw.ID)+fmt.Sprintf(format, args...)
		b.issue(i)
	}
	if raw.TeamID != b.in.Game.HomeTeamID && raw.TeamID != b.in.Game.AwayTeamID {
		report(IssueShiftForeignClub, "club %d did not play", raw.TeamID)
		return Shift{}, false
	}
	if raw.Role != RoleSkater && raw.Role != RoleGoalie {
		report(IssueShiftPlayerNotInBoxScore, "no box-score row on club %d", raw.TeamID)
		return Shift{}, false
	}
	p, ok := b.byNumber[raw.Period]
	if !ok || p.Type == PeriodShootout {
		report(IssueShiftOutsidePeriod, "period %d has no timed period", raw.Period)
		return Shift{}, false
	}
	start, okStart := parseClock(raw.Start)
	end, okEnd := parseClock(raw.End)
	if !okStart || !okEnd || start >= end {
		report(IssueShiftClockInvalid, "clocks %q-%q", raw.Start, raw.End)
		return Shift{}, false
	}
	if end > p.End {
		if start >= p.End {
			report(IssueShiftClamped, "starts at %d s, after the period's end at %d s; dropped", start, p.End)
			return Shift{}, false
		}
		report(IssueShiftClamped, "ends at %d s, after the period's end at %d s; cut", end, p.End)
		end = p.End
	}
	return Shift{PlayerID: raw.PlayerID, TeamID: raw.TeamID, Role: raw.Role, Period: raw.Period, Start: start, End: end}, true
}

// mergePlayerShifts merges one player's shifts in one period and club:
// an exact repeat counts once, overlapping shifts become their union.
// Shifts that only touch (one ends when the next starts) stay apart.
func (b *builder) mergePlayerShifts(list []Shift) []Shift {
	slices.SortFunc(list, func(x, y Shift) int { return cmp.Or(cmp.Compare(x.Start, y.Start), cmp.Compare(x.End, y.End)) })
	merged := []Shift{list[0]}
	for _, s := range list[1:] {
		cur := &merged[len(merged)-1]
		issue := Issue{Period: s.Period, PlayerID: s.PlayerID, TeamID: s.TeamID}
		switch {
		case s.Start == cur.Start && s.End == cur.End:
			issue.Kind, issue.Detail = IssueDuplicateShift, fmt.Sprintf("%d-%d s recorded twice", s.Start, s.End)
			b.issue(issue)
		case s.Start < cur.End:
			issue.Kind = IssueOverlappingShift
			issue.Detail = fmt.Sprintf("%d-%d s overlaps %d-%d s; merged", s.Start, s.End, cur.Start, cur.End)
			b.issue(issue)
			cur.End = max(cur.End, s.End)
		default:
			merged = append(merged, s)
		}
	}
	return merged
}

// buildSegments splits every timed period at each shift boundary and
// records who is on the ice in each piece, covering [0, End] of a period
// with shifts; it records the periods without shifts and the stretches
// where a club has nobody on the ice as gaps.
func (b *builder) buildSegments(shifts []Shift) []Segment {
	byPeriod := map[int32][]Shift{}
	for _, s := range shifts {
		byPeriod[s.Period] = append(byPeriod[s.Period], s)
	}
	segments := []Segment{}
	for i := range b.periods {
		p := &b.periods[i]
		if p.Type == PeriodShootout || p.End == 0 {
			continue
		}
		list := byPeriod[p.Number]
		p.ShiftChart = len(list) > 0
		if !p.ShiftChart {
			b.gaps = append(b.gaps, Gap{Kind: GapNoShiftChart, Period: p.Number, Start: 0, End: p.End})
			continue
		}
		periodSegments := b.periodSegments(*p, list)
		b.recordOffIce(periodSegments)
		b.recordCrowdedIce(periodSegments)
		segments = append(segments, periodSegments...)
	}
	return segments
}

// periodSegments returns one period's segments in order.
func (b *builder) periodSegments(p Period, shifts []Shift) []Segment {
	bounds := []int32{0, p.End}
	for _, s := range shifts {
		bounds = append(bounds, s.Start, s.End)
	}
	slices.Sort(bounds)
	bounds = slices.Compact(bounds)
	segments := make([]Segment, len(bounds)-1)
	for i := range segments {
		segments[i] = Segment{
			Period: p.Number, Start: bounds[i], End: bounds[i+1],
			Home: OnIce{Skaters: []int64{}, Goalies: []int64{}},
			Away: OnIce{Skaters: []int64{}, Goalies: []int64{}},
		}
	}
	for _, s := range shifts {
		first, _ := slices.BinarySearch(bounds, s.Start)
		last, _ := slices.BinarySearch(bounds, s.End)
		for i := first; i < last; i++ {
			b.club(&segments[i], s.TeamID).add(s)
		}
	}
	for i := range segments {
		segments[i].Home.sort()
		segments[i].Away.sort()
	}
	return segments
}

func (b *builder) club(s *Segment, teamID int64) *OnIce {
	if teamID == b.in.Game.HomeTeamID {
		return &s.Home
	}
	return &s.Away
}

func (o *OnIce) add(s Shift) {
	if s.Role == RoleGoalie {
		o.Goalies = append(o.Goalies, s.PlayerID)
	} else {
		o.Skaters = append(o.Skaters, s.PlayerID)
	}
}

func (o *OnIce) sort() {
	slices.Sort(o.Skaters)
	slices.Sort(o.Goalies)
}

func (o OnIce) empty() bool { return len(o.Skaters) == 0 && len(o.Goalies) == 0 }

func (o OnIce) crowded() bool {
	return len(o.Goalies) > maxGoaliesOnIce || len(o.Skaters)+len(o.Goalies) > maxPlayersOnIce
}

// clubs pairs each club with its side of a segment.
func (b *builder) clubs() []struct {
	teamID int64
	side   func(Segment) OnIce
} {
	return []struct {
		teamID int64
		side   func(Segment) OnIce
	}{
		{b.in.Game.HomeTeamID, func(s Segment) OnIce { return s.Home }},
		{b.in.Game.AwayTeamID, func(s Segment) OnIce { return s.Away }},
	}
}

// runs calls fn for each maximal run of consecutive segments matching.
func runs(segments []Segment, match func(Segment) bool, fn func(first, last Segment)) {
	for i := 0; i < len(segments); i++ {
		if !match(segments[i]) {
			continue
		}
		j := i
		for j+1 < len(segments) && match(segments[j+1]) {
			j++
		}
		fn(segments[i], segments[j])
		i = j
	}
}

// recordOffIce adds a gap for each stretch of one period where a club has
// nobody on the ice in the chart.
func (b *builder) recordOffIce(segments []Segment) {
	for _, c := range b.clubs() {
		runs(segments, func(s Segment) bool { return c.side(s).empty() }, func(first, last Segment) {
			team := c.teamID
			b.gaps = append(b.gaps, Gap{Kind: GapClubOffIce, Period: first.Period, Start: first.Start, End: last.End, TeamID: &team})
		})
	}
}

// recordCrowdedIce reports each stretch where a club has too many players
// on the ice, usually a line change recorded a second apart.
func (b *builder) recordCrowdedIce(segments []Segment) {
	for _, c := range b.clubs() {
		runs(segments, func(s Segment) bool { return c.side(s).crowded() }, func(first, last Segment) {
			b.issue(Issue{
				Kind: IssueCrowdedIce, Period: first.Period, TeamID: c.teamID,
				Detail: fmt.Sprintf("%d-%d s: more than %d players or %d goalie on the ice", first.Start, last.End, maxPlayersOnIce, maxGoaliesOnIce),
			})
		})
	}
}
