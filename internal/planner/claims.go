package planner

import (
	"fmt"
	"slices"
	"time"
)

// applicableClaims returns the pending claims that can process, in process
// date order, and why each other claim was left out: no process date, a
// player already on the roster or claimed twice, a drop that is not on the
// roster, or an add that would overfill the active roster (starting and
// bench seats) once the claims before it processed.
func (c Constraints) applicableClaims(roster []RosterPlayer, claims []PendingClaim) ([]PendingClaim, []string) {
	ordered := slices.Clone(claims)
	slices.SortStableFunc(ordered, func(a, b PendingClaim) int { return a.ProcessDate.Compare(b.ProcessDate) })
	onRoster := make(map[int]bool, len(roster))
	active := 0
	for _, player := range roster {
		onRoster[player.YahooPlayerID] = true
		if !isReserve(player.Slot) {
			active++
		}
	}
	slotOf := rosterSlots(roster)
	var applicable []PendingClaim
	var issues []string
	for _, claim := range ordered {
		if reason := c.claimProblem(claim, onRoster, slotOf, active); reason != "" {
			issues = append(issues, fmt.Sprintf("claim for %s (Yahoo %d) not applied: %s", claim.Add.Name, claim.Add.YahooPlayerID, reason))
			continue
		}
		onRoster[claim.Add.YahooPlayerID] = true
		active++
		if claim.DropYahooPlayerID != 0 {
			delete(onRoster, claim.DropYahooPlayerID)
			if !isReserve(slotOf[claim.DropYahooPlayerID]) {
				active--
			}
		}
		applicable = append(applicable, claim)
	}
	return applicable, issues
}

func (c Constraints) claimProblem(claim PendingClaim, onRoster map[int]bool, slotOf map[int]string, active int) string {
	switch {
	case claim.ProcessDate.IsZero():
		return "no process date"
	case onRoster[claim.Add.YahooPlayerID]:
		return "the player is already on the roster or claimed"
	case claim.DropYahooPlayerID != 0 && !onRoster[claim.DropYahooPlayerID]:
		return fmt.Sprintf("the dropped player (Yahoo %d) is not on the roster", claim.DropYahooPlayerID)
	}
	after := active + 1
	if claim.DropYahooPlayerID != 0 && !isReserve(slotOf[claim.DropYahooPlayerID]) {
		after--
	}
	if after > c.ActiveRosterSize() {
		return fmt.Sprintf("the active roster would hold %d players, over its %d seats", after, c.ActiveRosterSize())
	}
	return ""
}

func rosterSlots(roster []RosterPlayer) map[int]string {
	slots := make(map[int]string, len(roster))
	for _, player := range roster {
		slots[player.YahooPlayerID] = player.Slot
	}
	return slots
}

// ApplicableClaims returns the claims that can process, in process date
// order, and why each other claim cannot: no process date, a player already
// on the roster or claimed twice, a drop that is not on the roster, or an
// add that would overfill the active roster once the claims before it
// processed. Callers weighing hypothetical adds (matchup scenarios) use it
// as AvailableStarts does for pending claims.
func (c Constraints) ApplicableClaims(roster []RosterPlayer, claims []PendingClaim) ([]PendingClaim, []string) {
	return c.applicableClaims(roster, claims)
}

// RosterOnDay returns the roster on day once every claim processed by then
// did: each dropped player leaves, each claimed player joins the bench.
// The claims should be ApplicableClaims' result.
func RosterOnDay(roster []RosterPlayer, claims []PendingClaim, day time.Time) []RosterPlayer {
	return rosterWithClaims(roster, claims, truncateDay(day))
}
