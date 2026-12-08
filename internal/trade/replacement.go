package trade

import (
	"cmp"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
)

// Replacement is a player a team could add to fill a seat the trade opens.
type Replacement struct {
	Player planner.RosterPlayer
	// JoinDay is the first fantasy day he can play for the team: the latest
	// of the processing day (today when unknown), his own availability and
	// the horizon's first day.
	JoinDay time.Time
	// Fills lists the starting slots left unfilled after the trade that he
	// is eligible for.
	Fills []string
	// Games counts his club's games from JoinDay to the horizon's end,
	// up to the imported schedule's end (0 when none is imported);
	// meaningful only when ClubKnown.
	Games     int
	ClubKnown bool
}

// replacements lists who could fill the active seats left open after the
// trade, when the team has any and adds left to fill them.
func (b *builder) replacements(t *TeamScenario) {
	t.AddsAllowed = t.OpenSeats
	if t.Budget.Limited {
		t.AddsAllowed = min(t.AddsAllowed, t.Budget.Remaining)
	}
	if t.AddsAllowed == 0 {
		return
	}
	start := b.scenario.ProcessDay
	if start.IsZero() {
		start = b.today
	}
	rostered := b.rostered()
	var pool []Replacement
	for _, candidate := range b.in.Replacements {
		player := candidate.Player
		if rostered[player.YahooPlayerID] || candidate.AvailableFrom.IsZero() || !resolved(player) {
			continue
		}
		join := laterDay(laterDay(truncateDay(candidate.AvailableFrom), start), b.scenario.Horizon.From)
		if join.After(b.scenario.Horizon.To) {
			continue
		}
		pool = append(pool, Replacement{
			Player: player, JoinDay: join, Fills: fills(t.UnfilledAfter, player.EligiblePositions),
			Games: b.gamesOn(player.NHLTeamID, join, b.scenario.Horizon.To), ClubKnown: player.NHLTeamID != 0,
		})
	}
	slices.SortStableFunc(pool, compareReplacements)
	t.ReplacementPool = len(pool)
	t.ReplacementCandidates = pool
	t.Replacements = pool[:min(len(pool), MaxReplacements)]
}

// rostered marks every player on either team before the trade: none of them
// is a replacement, dropped players included (they go to waivers).
func (b *builder) rostered() map[int]bool {
	ids := map[int]bool{}
	for _, side := range b.in.Sides {
		for _, player := range side.Roster {
			ids[player.YahooPlayerID] = true
		}
	}
	return ids
}

// fills returns the unfilled starting slots, in name order, a player with
// these positions may fill.
func fills(unfilled map[string]int, eligible []string) []string {
	var slots []string
	for slot := range unfilled {
		if draft.SlotAccepts(slot, eligible) {
			slots = append(slots, slot)
		}
	}
	slices.Sort(slots)
	return slots
}

// compareReplacements puts players filling an unfilled starting slot first,
// then the earliest join day, the most games and the lowest Yahoo ID.
func compareReplacements(a, b Replacement) int {
	if aFills, bFills := len(a.Fills) > 0, len(b.Fills) > 0; aFills != bFills {
		if aFills {
			return -1
		}
		return 1
	}
	return cmp.Or(
		a.JoinDay.Compare(b.JoinDay),
		cmp.Compare(b.Games, a.Games),
		cmp.Compare(a.Player.YahooPlayerID, b.Player.YahooPlayerID),
	)
}
