package curiosity

import (
	"sort"
	"time"
)

// ExclusionReason names why a game (or player) in scope was left out.
type ExclusionReason string

const (
	// ExcludedNoPlayByPlay: the game has no play-by-play event at all.
	ExcludedNoPlayByPlay ExclusionReason = "no_play_by_play"
	// ExcludedGoalsIncomplete: the game's timed goal events do not add up
	// to its final score per team, or one has no team.
	ExcludedGoalsIncomplete ExclusionReason = "goals_incomplete"
	// ExcludedShotsIncomplete: a team's play-by-play shots on goal differ
	// from its shots on goal in the game header, or the header has none.
	ExcludedShotsIncomplete ExclusionReason = "shots_incomplete"
	// ExcludedClockInvalid: an event the family reads has a clock that is
	// not MM:SS.
	ExcludedClockInvalid ExclusionReason = "clock_invalid"
	// ExcludedNoBoxScore: the game has no box-score row.
	ExcludedNoBoxScore ExclusionReason = "no_box_score"
)

// Exclusion counts the games left out for one reason.
type Exclusion struct {
	Reason ExclusionReason
	Games  int
}

// Coverage describes what an answer read.
type Coverage struct {
	// Cutoff is the date of the latest final game in scope; zero when the
	// scope has none.
	Cutoff time.Time
	// FinalGames is the number of final games in scope.
	FinalGames int
	// EligibleGames is the number of those the family could read.
	EligibleGames int
	// Excluded counts the other final games by reason, sorted by reason.
	Excluded []Exclusion
	// UnsupportedSeasons are the seasons of the scope with final games but
	// none eligible, or (stat lines) whose stats were not recorded.
	UnsupportedSeasons []int
}

// coverageCounter accumulates a Coverage per season.
type coverageCounter struct {
	cutoff   time.Time
	final    int
	eligible int
	excluded map[ExclusionReason]int
	// seasonFinal and seasonEligible count per season, for the
	// unsupported seasons.
	seasonFinal    map[int]int
	seasonEligible map[int]int
}

func newCoverageCounter() *coverageCounter {
	return &coverageCounter{
		excluded: map[ExclusionReason]int{}, seasonFinal: map[int]int{}, seasonEligible: map[int]int{},
	}
}

// add counts one final game: eligible when reason is empty.
func (c *coverageCounter) add(season int, date time.Time, reason ExclusionReason) {
	c.final++
	c.seasonFinal[season]++
	if date.After(c.cutoff) {
		c.cutoff = date
	}
	if reason != "" {
		c.excluded[reason]++
		return
	}
	c.eligible++
	c.seasonEligible[season]++
}

// coverage returns the totals, the exclusions sorted by reason and the
// seasons with final games but none eligible.
func (c *coverageCounter) coverage() Coverage {
	cov := Coverage{Cutoff: c.cutoff, FinalGames: c.final, EligibleGames: c.eligible}
	for reason, games := range c.excluded {
		cov.Excluded = append(cov.Excluded, Exclusion{Reason: reason, Games: games})
	}
	sort.Slice(cov.Excluded, func(i, j int) bool { return cov.Excluded[i].Reason < cov.Excluded[j].Reason })
	for season, final := range c.seasonFinal {
		if final > 0 && c.seasonEligible[season] == 0 {
			cov.UnsupportedSeasons = append(cov.UnsupportedSeasons, season)
		}
	}
	sort.Ints(cov.UnsupportedSeasons)
	return cov
}

// Page tells how a ranked list was cut.
type Page struct {
	// Total is the number of results before the limit.
	Total int
	// MoreAtLastRank is how many unlisted results share the last listed
	// rank: a limit never cuts inside a tie silently.
	MoreAtLastRank int
}

// competitionRanks gives n results, already sorted, their competition
// ranks (1, 2, 2, 4): result i shares the rank of result i-1 when
// tied(i-1, i).
func competitionRanks(n int, tied func(i, j int) bool) []int {
	ranks := make([]int, n)
	for i := range ranks {
		if i > 0 && tied(i-1, i) {
			ranks[i] = ranks[i-1]
			continue
		}
		ranks[i] = i + 1
	}
	return ranks
}

// cut returns how many of the ranked results a limit lists and the Page:
// the unlisted results sharing the last listed rank are counted.
func cut(ranks []int, limit int) (int, Page) {
	page := Page{Total: len(ranks)}
	if len(ranks) <= limit {
		return len(ranks), page
	}
	last := ranks[limit-1]
	for _, r := range ranks[limit:] {
		if r != last {
			break
		}
		page.MoreAtLastRank++
	}
	return limit, page
}
