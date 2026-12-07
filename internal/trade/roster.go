package trade

import (
	"maps"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
)

// Change is what the trade does to a player of a team.
type Change string

const (
	ChangeKept     Change = "kept"
	ChangeSent     Change = "sent"
	ChangeReceived Change = "received"
	ChangeDropped  Change = "dropped"
)

// Stint is a player's time on one team over the horizon.
type Stint struct {
	YahooPlayerID int
	Change        Change
	// OnTeam is false when the player spends no horizon day on the team;
	// From and To are then zero.
	OnTeam   bool
	From, To time.Time
	// Games counts his club's playable games on those days, up to the
	// imported schedule's end; meaningful only when ClubKnown.
	Games     int
	ClubKnown bool
	// Reserve is true for a player held in an IR, IR+ or NA slot, whose
	// games are never starts.
	Reserve bool
}

// TeamScenario is one team's rosters before and after the trade.
type TeamScenario struct {
	TeamID int
	// Before is the current roster; After the roster once the trade and
	// its drops processed, received players on the bench.
	Before, After []planner.RosterPlayer
	// Sent, Received and Dropped are Yahoo player IDs; Sent and Dropped
	// hold only players actually on the roster.
	Sent, Received, Dropped []int
	// ActiveSeats are the league's starting and bench seats; ActiveBefore
	// and ActiveAfter count the players outside reserve slots.
	ActiveSeats, ActiveBefore, ActiveAfter int
	// RequiredDrops counts the active players the team must release to fit
	// what it receives; OpenSeats the active seats left empty after it.
	RequiredDrops, OpenSeats int
	// UnfilledBefore and UnfilledAfter count, per starting slot, the seats
	// no active player is eligible for (whatever the schedule).
	UnfilledBefore, UnfilledAfter map[string]int
	// BeforeGames are every current player's games over the whole horizon
	// with no trade; AfterGames each player's games on the team with the
	// trade (sent and dropped players until the processing day or the
	// horizon's end, received ones from it). AfterGames is nil when the processing day is unknown.
	BeforeGames, AfterGames []Stint
	// Budget is the team's remaining adds; AddsAllowed the replacements it
	// may add, the smaller of OpenSeats and a stated budget.
	Budget       planner.AddBudget
	AddsAllowed  int
	Replacements []Replacement
	// ReplacementPool counts every replacement that could join within the
	// horizon; Replacements lists at most MaxReplacements of them, and
	// ReplacementCandidates all of them in the same order (for an
	// evaluation choosing among them).
	ReplacementPool       int
	ReplacementCandidates []Replacement
}

// team builds side i's scenario, recording its problems.
func (b *builder) team(i int) TeamScenario {
	side, other := b.in.Sides[i], b.in.Sides[1-i]
	t := TeamScenario{
		TeamID: side.TeamID, Before: slices.Clone(side.Roster), ActiveSeats: b.c.ActiveRosterSize(), Budget: side.Budget,
		ActiveBefore: activeCount(side.Roster),
	}
	b.checkBefore(side)
	sent := b.sentPlayers(side)
	received := onRoster(other)
	for _, player := range received {
		t.Received = append(t.Received, player.YahooPlayerID)
		b.checkTraded(side.TeamID, player)
	}
	dropped := b.drops(side)
	staying := slices.DeleteFunc(slices.Clone(side.Roster), func(p planner.RosterPlayer) bool {
		return containsPlayer(sent, p.YahooPlayerID) || containsPlayer(dropped, p.YahooPlayerID)
	})
	t.Sent, t.Dropped = playerIDs(sent), playerIDs(dropped)
	t.After = append(staying, benched(received)...)
	t.ActiveAfter = activeCount(t.After)
	t.RequiredDrops = max(activeCount(side.Roster)-activeCount(sent)+len(received)-t.ActiveSeats, 0)
	b.checkCapacity(side.TeamID, t.RequiredDrops, len(dropped))
	t.OpenSeats = max(t.ActiveSeats-t.ActiveAfter, 0)
	t.UnfilledBefore = b.unfilled(side.Roster)
	t.UnfilledAfter = b.unfilled(t.After)
	t.BeforeGames = b.stints(side.Roster, nil, nil, nil)
	if !b.scenario.ProcessDay.IsZero() {
		t.AfterGames = b.stints(staying, sent, dropped, received)
	}
	b.replacements(&t)
	return t
}

// checkBefore flags a current roster that already breaks the seat limits.
func (b *builder) checkBefore(side Side) {
	active, reserve := activeCount(side.Roster), len(side.Roster)-activeCount(side.Roster)
	reserveSeats := 0
	for _, slot := range b.c.ReserveSlots {
		reserveSeats += slot.Count
	}
	if active > b.c.ActiveRosterSize() {
		b.infeasible(ProblemIllegalRoster, side.TeamID, 0, "%d players outside reserve slots, over the %d starting and bench seats",
			active, b.c.ActiveRosterSize())
	}
	if reserve > reserveSeats {
		b.infeasible(ProblemIllegalRoster, side.TeamID, 0, "%d players in reserve slots, over the %d reserve seats", reserve, reserveSeats)
	}
}

// sentPlayers returns the side's sent players found on its roster and flags
// the others.
func (b *builder) sentPlayers(side Side) []planner.RosterPlayer {
	byID := playersByID(side.Roster)
	var sent []planner.RosterPlayer
	for _, id := range side.Sends {
		player, ok := byID[id]
		if !ok {
			b.infeasible(ProblemNotOnRoster, side.TeamID, id, "Yahoo player %d is not on team %d's roster", id, side.TeamID)
			continue
		}
		sent = append(sent, player)
	}
	return sent
}

// onRoster returns the side's sent players found on its roster, without
// recording anything (the sender's own pass flags the others).
func onRoster(side Side) []planner.RosterPlayer {
	byID := playersByID(side.Roster)
	var players []planner.RosterPlayer
	for _, id := range side.Sends {
		if player, ok := byID[id]; ok {
			players = append(players, player)
		}
	}
	return players
}

// checkTraded flags a received player whose eligibility or club is unknown.
func (b *builder) checkTraded(team int, player planner.RosterPlayer) {
	if !resolved(player) {
		b.unknown(ProblemEligibilityUnknown, team, player.YahooPlayerID,
			"Yahoo player %d has no Yahoo base position, so where he fits is unknown", player.YahooPlayerID)
	}
	if player.NHLTeamID == 0 {
		b.unknown(ProblemClubUnknown, team, player.YahooPlayerID,
			"Yahoo player %d has no known NHL club, so his games are unknown", player.YahooPlayerID)
	}
}

// drops returns the side's valid drops, active players on its roster, and
// flags the others (validate already refused a drop that is also traded).
func (b *builder) drops(side Side) []planner.RosterPlayer {
	byID := playersByID(side.Roster)
	var dropped []planner.RosterPlayer
	for _, id := range side.Drops {
		player, ok := byID[id]
		switch {
		case !ok:
			b.infeasible(ProblemDropNotOnTeam, side.TeamID, id, "dropped Yahoo player %d is not on team %d's roster", id, side.TeamID)
		case isReserve(player.Slot):
			b.infeasible(ProblemUnneededDrop, side.TeamID, id,
				"Yahoo player %d holds a reserve slot; dropping him frees no active seat", id)
		default:
			dropped = append(dropped, player)
		}
	}
	if len(side.Drops) > 0 && !b.rules.CantCutVerifiable() {
		b.unknown(ProblemCantCutUnverified, side.TeamID, 0,
			"the league's %s (%q) is not imported, so team %d's drops cannot be checked against it", RuleCantCutList, b.rules.CantCut, side.TeamID)
	}
	return dropped
}

// checkCapacity compares the active drops given with the ones required.
func (b *builder) checkCapacity(team, required, given int) {
	switch {
	case given < required:
		b.infeasible(ProblemOverCapacity, team, 0,
			"team %d must drop %d active players to fit what it receives; %d given", team, required, given)
	case given > required:
		b.infeasible(ProblemUnneededDrop, team, 0,
			"team %d drops %d active players; the trade requires %d", team, given, required)
	}
}

// unfilled counts the starting seats no active player is eligible for.
func (b *builder) unfilled(roster []planner.RosterPlayer) map[string]int {
	var players []draft.RosterPlayer
	for _, player := range roster {
		if !isReserve(player.Slot) {
			players = append(players, draft.RosterPlayer{YahooPlayerID: player.YahooPlayerID, EligiblePositions: player.EligiblePositions})
		}
	}
	open := draft.CheckRoster(b.c.StartingSlots, players).OpenSlots
	maps.DeleteFunc(open, func(_ string, n int) bool { return n == 0 })
	return open
}

// stints lists each player's games on the team: the staying ones over the
// whole horizon, the sent and dropped ones until the processing day (or the
// horizon's end, when it comes first), the received ones from it.
func (b *builder) stints(staying, sent, dropped, received []planner.RosterPlayer) []Stint {
	h := b.scenario.Horizon
	process := b.scenario.ProcessDay
	var stints []Stint
	add := func(players []planner.RosterPlayer, change Change, from, to time.Time) {
		for _, player := range players {
			stints = append(stints, b.stint(player, change, from, to))
		}
	}
	add(staying, ChangeKept, h.From, h.To)
	leaving := earlierDay(process.AddDate(0, 0, -1), h.To)
	add(sent, ChangeSent, h.From, leaving)
	add(dropped, ChangeDropped, h.From, leaving)
	add(received, ChangeReceived, laterDay(h.From, process), h.To)
	return stints
}

func (b *builder) stint(player planner.RosterPlayer, change Change, from, to time.Time) Stint {
	s := Stint{YahooPlayerID: player.YahooPlayerID, Change: change, ClubKnown: player.NHLTeamID != 0, Reserve: isReserve(player.Slot)}
	if to.Before(from) {
		return s
	}
	s.OnTeam, s.From, s.To = true, from, to
	s.Games = b.gamesOn(player.NHLTeamID, from, to)
	return s
}

// benched returns the players placed on the bench, as received players
// arrive.
func benched(players []planner.RosterPlayer) []planner.RosterPlayer {
	moved := slices.Clone(players)
	for i := range moved {
		moved[i].Slot = draft.SlotBench
	}
	return moved
}

func activeCount(roster []planner.RosterPlayer) int {
	n := 0
	for _, player := range roster {
		if !isReserve(player.Slot) {
			n++
		}
	}
	return n
}

func resolved(player planner.RosterPlayer) bool {
	return draft.RosterPlayer{EligiblePositions: player.EligiblePositions}.Resolved()
}

func playersByID(players []planner.RosterPlayer) map[int]planner.RosterPlayer {
	byID := make(map[int]planner.RosterPlayer, len(players))
	for _, player := range players {
		byID[player.YahooPlayerID] = player
	}
	return byID
}

func containsPlayer(players []planner.RosterPlayer, id int) bool {
	return slices.ContainsFunc(players, func(p planner.RosterPlayer) bool { return p.YahooPlayerID == id })
}

func playerIDs(players []planner.RosterPlayer) []int {
	var ids []int
	for _, player := range players {
		ids = append(ids, player.YahooPlayerID)
	}
	return ids
}
