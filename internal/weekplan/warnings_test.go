package weekplan

import (
	"strings"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/stretchr/testify/assert"
)

// warningNow is Wednesday 2026-12-09, noon Pacific.
var warningNow = time.Date(2026, 12, 9, 12, 0, 0, 0, pacific)

// freshInputs have nothing to warn about at warningNow.
func freshInputs(t *testing.T) (inputs, *Report) {
	in := inputs{
		week:          planner.TeamWeek{Constraints: testConstraints(t)},
		poolFetchedAt: warningNow.Add(-time.Hour),
	}
	r := &Report{
		Now: warningNow, From: day(12, 9), To: day(12, 13), RosterDate: day(12, 9),
		Projection:       draftrank.ProjectionInfo{ModelVersion: "v7", DataThrough: day(12, 8)},
		Schedule:         planner.ScheduleCoverage{FetchedAt: warningNow.Add(-time.Hour)},
		ScheduledThrough: day(12, 8), Candidates: 1, Budget: planner.AddBudget{Remaining: 2, Limited: true},
		Players:  map[int]Player{keeperID: {Name: "Keeper", Availability: planner.AvailableHealthy}},
		Baseline: planner.Plan{Days: []planner.PlanDay{{Date: day(12, 9), Started: []int{keeperID}}}},
	}
	return in, r
}

func TestWarningsOfFreshInputs(t *testing.T) {
	in, r := freshInputs(t)

	assert.Empty(t, in.warnings(r))
}

func TestWarningsNameEveryStaleOrMissingInput(t *testing.T) {
	in, r := freshInputs(t)
	r.RosterDate = day(12, 7)
	in.poolFetchedAt = warningNow.Add(-PoolStaleAfter - time.Hour)
	r.Projection.DataThrough = day(4, 16)
	in.read.Issues = []draftrank.Issue{
		{Code: draftrank.IssueNewsSourceStale, Message: "news source nhl-injury was stale"},
		{Code: draftrank.IssueScoringChanged, Message: "scoring changed; recommendations are withheld"},
	}
	r.Schedule = planner.ScheduleCoverage{MissingClubs: []int64{10, 20}, FetchedAt: time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)}
	r.Unprojected = []int{halfID}
	r.Players[halfID] = Player{Name: "Half"}
	r.Players[quarterID] = Player{Availability: planner.AvailableDayToDay}
	r.Plans = []RankedPlan{{Plan: planner.Plan{Days: []planner.PlanDay{{Date: day(12, 9), Started: []int{keeperID, quarterID}}}}}}
	r.Budget.Unstated = []string{planner.RuleMaxWeeklyAdds}
	r.Candidates = 0

	assert.Equal(t, []Warning{
		{WarnRosterStale, "the team's latest imported roster is from 2026-12-07, before today 2026-12-09: moves and lineup changes since are not seen"},
		{WarnPoolStale, "the league's player pool (statuses, who is unrostered) was last fetched 2026-12-07T19:00:00Z"},
		{WarnProjectionStale, "the projection (v7) reads games through 2026-04-16 only: this season's form since is not in it"},
		{WarnRankingIssue, "NEWS_SOURCE_STALE: news source nhl-injury was stale"},
		{WarnScheduleMissing, "2 NHL clubs have no cached schedule: their games after 2026-12-08 (the last imported game day) are missing"},
		{WarnScheduleStale, "the oldest club schedule was fetched 2026-12-06T09:00:00Z: a game moved since is not seen"},
		{WarnUnprojected, "no usable projection, valued at nothing (started only when his game has already begun): Half"},
		{WarnUncertainStarts, "day-to-day or unknown status, counted as playing: Yahoo 202"},
		{WarnBudgetUnstated, "the league does not state max_weekly_adds: the add budget may be smaller than assumed"},
		{WarnNoCandidates, "no unrostered player with a projection, an NHL club and a playing status: only the baseline is possible"},
	}, in.warnings(r))
}

func TestWarningsUseTheBaselineWhenNoPlanBeatsIt(t *testing.T) {
	in, r := freshInputs(t)
	r.Players[keeperID] = Player{Name: "Keeper", Availability: planner.AvailableUnknown}

	assert.Equal(t, []Warning{{WarnUncertainStarts, "day-to-day or unknown status, counted as playing: Keeper"}}, in.warnings(r))
}

func TestWarningsFlagANeverFetchedPoolAndAProjectionWithoutDataThrough(t *testing.T) {
	in, r := freshInputs(t)
	in.poolFetchedAt = time.Time{}
	r.Projection = draftrank.ProjectionInfo{ModelVersion: "v7", AsOf: warningNow.Add(-ProjectionStaleAfter - time.Hour)}

	assert.Equal(t, []Warning{
		{WarnPoolStale, "the league's player pool (statuses, who is unrostered) was last fetched never"},
		{WarnProjectionStale, "the projection (v7) reads games through 2026-11-25 only: this season's form since is not in it"},
	}, in.warnings(r))
}

func TestMissingSchedulesNeedNoWarningWithinTheImportedDays(t *testing.T) {
	in, r := freshInputs(t)
	r.Schedule.MissingClubs = []int64{10}
	r.ScheduledThrough = r.To

	assert.Empty(t, in.warnings(r))
}

func TestMissingSchedulesWithNoImportedGameSayNoGameIsImported(t *testing.T) {
	in, r := freshInputs(t)
	r.Schedule.MissingClubs = []int64{10, 20}
	r.ScheduledThrough = time.Time{}

	assert.Equal(t, []Warning{
		{WarnScheduleMissing, "2 NHL clubs have no cached schedule and no regular-season game is imported for the season: their games are missing"},
	}, in.warnings(r))
}

func TestTruncateCutsLongMessages(t *testing.T) {
	long := strings.Repeat("é", MaxWarningRunes+1)

	assert.Equal(t, strings.Repeat("é", MaxWarningRunes)+"… (truncated)", truncate(long))
	assert.Equal(t, "short", truncate("short"))
}
