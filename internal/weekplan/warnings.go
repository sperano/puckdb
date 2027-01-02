package weekplan

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/draftrank"
)

// Warning codes.
const (
	WarnRosterStale     = "roster_stale"
	WarnPoolStale       = "pool_stale"
	WarnProjectionStale = "projection_stale"
	WarnRankingIssue    = "ranking_issue"
	WarnScheduleMissing = "schedule_missing"
	WarnScheduleStale   = "schedule_stale"
	WarnUnprojected     = "unprojected_roster"
	WarnUncertainStarts = "uncertain_starts"
	WarnBudgetUnstated  = "budget_unstated"
	WarnNoCandidates    = "no_candidates"
)

// Ages past which an input reads as stale.
const (
	// ProjectionStaleAfter is how old the projection's last game may be.
	ProjectionStaleAfter = 14 * 24 * time.Hour
	// ScheduleStaleAfter is how old the oldest club schedule fetch may be.
	ScheduleStaleAfter = 48 * time.Hour
	// PoolStaleAfter is how old the league pool's latest fetch (player
	// statuses) may be.
	PoolStaleAfter = 48 * time.Hour
)

// MaxWarningRunes bounds a warning's quoted message: a failed refresh's
// message lists every player it missed.
const MaxWarningRunes = 300

// rankingOnlyIssues are the draft ranking issues that concern the ranking
// and not the projection the plans read: the plans take the rules, the
// pool and the scenario from elsewhere (the latest rules, the current pool,
// the baseline projection).
var rankingOnlyIssues = map[draftrank.IssueCode]bool{
	draftrank.IssueProvisionalRules:   true,
	draftrank.IssueRulesChanged:       true,
	draftrank.IssueRosterSlotsChanged: true,
	draftrank.IssueScoringChanged:     true,
	draftrank.IssueScenarioFallback:   true,
	draftrank.IssueScenarioMissing:    true,
	draftrank.IssueStalePool:          true,
}

// truncate cuts a message to MaxWarningRunes, marking the cut.
func truncate(message string) string {
	runes := []rune(message)
	if len(runes) <= MaxWarningRunes {
		return message
	}
	return string(runes[:MaxWarningRunes]) + "… (truncated)"
}

// warnings lists every reason to doubt the report's plans.
func (in inputs) warnings(r *Report) []Warning {
	var out []Warning
	add := func(code, format string, args ...any) {
		out = append(out, Warning{Code: code, Message: fmt.Sprintf(format, args...)})
	}
	today := in.week.Constraints.FantasyDay(r.Now)
	if r.RosterDate.Before(today) {
		add(WarnRosterStale, "the team's latest imported roster is from %s, before today %s: moves and lineup changes since are not seen",
			dateText(r.RosterDate), dateText(today))
	}
	if in.poolFetchedAt.IsZero() || r.Now.Sub(in.poolFetchedAt) > PoolStaleAfter {
		add(WarnPoolStale, "the league's player pool (statuses, who is unrostered) was last fetched %s", instant(in.poolFetchedAt))
	}
	if through := projectionThrough(r.Projection); r.Now.Sub(through) > ProjectionStaleAfter {
		add(WarnProjectionStale, "the projection (%s) reads games through %s only: this season's form since is not in it",
			r.Projection.ModelVersion, dateText(through))
	}
	for _, issue := range in.read.Issues {
		if !rankingOnlyIssues[issue.Code] {
			add(WarnRankingIssue, "%s: %s", issue.Code, truncate(issue.Message))
		}
	}
	r.scheduleWarnings(add)
	if len(r.Unprojected) > 0 {
		add(WarnUnprojected, "no usable projection, valued at nothing (started only when his game has already begun): %s", r.names(r.Unprojected))
	}
	if uncertain := r.uncertainStarters(); len(uncertain) > 0 {
		add(WarnUncertainStarts, "day-to-day or unknown status, counted as playing: %s", r.names(uncertain))
	}
	if len(r.Budget.Unstated) > 0 {
		add(WarnBudgetUnstated, "the league does not state %s: the add budget may be smaller than assumed",
			strings.Join(r.Budget.Unstated, ", "))
	}
	if r.Candidates == 0 {
		add(WarnNoCandidates, "no unrostered player with a projection, an NHL club and a playing status: only the baseline is possible")
	}
	return out
}

// scheduleWarnings flags games the window may miss or misplace.
func (r *Report) scheduleWarnings(add func(code, format string, args ...any)) {
	switch n := len(r.Schedule.MissingClubs); {
	case n == 0:
	case r.ScheduledThrough.IsZero():
		add(WarnScheduleMissing, "%d NHL clubs have no cached schedule and no regular-season game is imported for the season: their games are missing", n)
	case r.To.After(r.ScheduledThrough):
		add(WarnScheduleMissing, "%d NHL clubs have no cached schedule: their games after %s (the last imported game day) are missing",
			n, dateText(r.ScheduledThrough))
	}
	if !r.Schedule.FetchedAt.IsZero() && r.Now.Sub(r.Schedule.FetchedAt) > ScheduleStaleAfter {
		add(WarnScheduleStale, "the oldest club schedule was fetched %s: a game moved since is not seen", instant(r.Schedule.FetchedAt))
	}
}

// uncertainStarters are the players with a day-to-day or unknown status
// whom the best plan (the baseline when no plan beats it) starts.
func (r *Report) uncertainStarters() []int {
	plan := r.Baseline
	if len(r.Plans) > 0 {
		plan = r.Plans[0].Plan
	}
	var ids []int
	for _, d := range plan.Days {
		for _, id := range d.Started {
			if r.Players[id].Availability.Uncertain() && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	return ids
}

// names lists players by name, Yahoo ID when the report has none.
func (r *Report) names(ids []int) string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.Name(id))
	}
	return strings.Join(out, ", ")
}

// Name is a player's name, or "Yahoo <id>" when the pool has none.
func (r *Report) Name(id int) string {
	if name := r.Players[id].Name; name != "" {
		return name
	}
	return fmt.Sprintf("Yahoo %d", id)
}

// projectionThrough is the last game date the projection read, its as-of
// time when it does not say.
func projectionThrough(p draftrank.ProjectionInfo) time.Time {
	if !p.DataThrough.IsZero() {
		return p.DataThrough
	}
	return p.AsOf
}

func dateText(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Format(time.DateOnly)
}

func instant(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.UTC().Format(time.RFC3339)
}
