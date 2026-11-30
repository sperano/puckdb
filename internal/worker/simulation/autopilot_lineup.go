package simulation

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ============================================================================
// Lineup autopilot — the pure selection rule (wiki puckdb/simulation.md >
// "Lineup autopilot").
//
// SelectAutopilotLineup decides where each roster player goes today;
// PlanAutopilotMoves turns that target into set_lineup moves the
// ordinary validator (ValidateAndResolveLineup) accepts. Neither reads
// the database: SetAutopilotLineups feeds them from it.
// ============================================================================

// activeSlotOrder is the order the autopilot fills active slots in.
var activeSlotOrder = []RosterSlot{SlotC, SlotLW, SlotRW, SlotD, SlotUtil, SlotG}

// LineupCandidate is one roster player as the lineup autopilot sees it.
type LineupCandidate struct {
	PlayerID int64
	// Position is the player's NHL position. A player whose position
	// has no slot table (NULL, F) is never moved.
	Position sqlcdb.PlayerPosition
	// Slot is the player's current slot.
	Slot RosterSlot
	// PlaysToday: the player's team has a regular-season game scheduled
	// on the sim date.
	PlaysToday bool
	// Score is the season-to-date ranking key (stats strictly before the
	// sim date): skaters G + A + PPP, goalies W. Skaters and goalies
	// never compete for a slot, so the two scales never meet.
	Score int
}

// SelectAutopilotLineup returns every candidate's slot for today:
//
//   - IR players, and players whose position fits no slot, stay put.
//   - Players who play today, best Score first (ties by lower player
//     ID), take active slots (their position's slot or Util for
//     skaters, G for goalies). Each one is placed if any rearrangement
//     of the players already placed makes room for them, so a better
//     player is never left out for a worse one.
//   - Everyone else goes to BN; when BN is full, the rest take the
//     active slots left over (they have no game, so they score nothing
//     there either).
//
// A player keeps their current slot whenever that is one of the slots
// the rule allows, so an unchanged situation produces no move. The
// result is deterministic: no map iteration order reaches it.
func SelectAutopilotLineup(candidates []LineupCandidate, limits map[RosterSlot]int) (map[int64]RosterSlot, error) {
	m := newLineupMatcher(limits)
	var playing, resting []LineupCandidate
	for _, c := range candidates {
		if lineupFixed(c) {
			m.assign(c.PlayerID, c.Slot)
			continue
		}
		eligible, _ := EligibleSlots(c.Position) // lineupFixed checked it
		active := activeSlots(eligible, c.Slot)
		if c.PlaysToday {
			m.allowed[c.PlayerID] = active
			playing = append(playing, c)
		} else {
			m.allowed[c.PlayerID] = append([]RosterSlot{SlotBN}, active...)
			resting = append(resting, c)
		}
	}

	slices.SortFunc(playing, bestFirst)
	unplaced := m.placeAll(candidateIDs(playing))
	// A playing player left without an active slot sits on BN.
	for _, id := range unplaced {
		m.allowed[id] = []RosterSlot{SlotBN}
	}

	slices.SortFunc(resting, benchFirst)
	rest := append(candidateIDs(resting), unplaced...)
	// A player left without a slot here means the roster holds more
	// players than its slots fit: a playing player moved to BN would
	// only trade an active slot for the BN place the player could
	// already take, so no other lineup makes room.
	if failed := m.placeAll(rest); len(failed) > 0 {
		return nil, fmt.Errorf("simulation: autopilot: no legal slot for players %v: %w", failed, ErrSlotCapacityExceeded)
	}
	return m.assigned, nil
}

// lineupFixed reports whether the autopilot never moves c: an IR
// player, or one whose position has no slot table (NULL, F), whom
// ValidateAndResolveLineup cannot move.
func lineupFixed(c LineupCandidate) bool {
	if c.Slot == SlotIR {
		return true
	}
	_, err := EligibleSlots(c.Position)
	return err != nil
}

// FixedLineupPlayers returns the candidates the autopilot never moves
// (lineupFixed), for PlanAutopilotMoves.
func FixedLineupPlayers(candidates []LineupCandidate) map[int64]bool {
	out := make(map[int64]bool)
	for _, c := range candidates {
		if lineupFixed(c) {
			out[c.PlayerID] = true
		}
	}
	return out
}

// bestFirst orders candidates by Score, highest first, then by lower
// player ID.
func bestFirst(a, b LineupCandidate) int {
	if a.Score != b.Score {
		return cmp.Compare(b.Score, a.Score)
	}
	return cmp.Compare(a.PlayerID, b.PlayerID)
}

// benchFirst puts players already on BN first, so they keep their BN
// places and an active player without a game moves out only when BN has
// room; then lower player ID.
func benchFirst(a, b LineupCandidate) int {
	if inA, inB := a.Slot == SlotBN, b.Slot == SlotBN; inA != inB {
		if inA {
			return -1
		}
		return 1
	}
	return cmp.Compare(a.PlayerID, b.PlayerID)
}

func candidateIDs(candidates []LineupCandidate) []int64 {
	out := make([]int64, len(candidates))
	for i, c := range candidates {
		out[i] = c.PlayerID
	}
	return out
}

// activeSlots returns the active slots among eligible, the current slot
// first when it is one of them.
func activeSlots(eligible []RosterSlot, current RosterSlot) []RosterSlot {
	out := make([]RosterSlot, 0, len(eligible))
	for _, s := range eligible {
		if s == current && s != SlotBN && s != SlotIR {
			out = append(out, s)
		}
	}
	for _, s := range activeSlotOrder {
		if s != current && slices.Contains(eligible, s) {
			out = append(out, s)
		}
	}
	return out
}

// lineupMatcher assigns players to slots of bounded capacity. place
// finds room for one more player by moving already-placed players among
// the slots they allow (an augmenting path), never unplacing anyone.
type lineupMatcher struct {
	limits    map[RosterSlot]int
	allowed   map[int64][]RosterSlot
	assigned  map[int64]RosterSlot
	occupants map[RosterSlot][]int64 // sorted by player ID
}

func newLineupMatcher(limits map[RosterSlot]int) *lineupMatcher {
	return &lineupMatcher{
		limits:    limits,
		allowed:   make(map[int64][]RosterSlot),
		assigned:  make(map[int64]RosterSlot),
		occupants: make(map[RosterSlot][]int64),
	}
}

// room reports whether slot takes one more player. A slot absent from
// limits has no cap, as in the set_lineup validator.
func (m *lineupMatcher) room(slot RosterSlot) bool {
	limit, capped := m.limits[slot]
	return !capped || len(m.occupants[slot]) < limit
}

// assign puts id in slot, out of its previous slot if any.
func (m *lineupMatcher) assign(id int64, slot RosterSlot) {
	if prev, ok := m.assigned[id]; ok {
		m.occupants[prev] = slices.DeleteFunc(m.occupants[prev], func(o int64) bool { return o == id })
	}
	m.assigned[id] = slot
	occ := append(m.occupants[slot], id)
	slices.Sort(occ)
	m.occupants[slot] = occ
}

// placeAll places each id in order and returns the ones that found no
// slot.
func (m *lineupMatcher) placeAll(ids []int64) []int64 {
	var failed []int64
	for _, id := range ids {
		if !m.place(id) {
			failed = append(failed, id)
		}
	}
	return failed
}

// place finds id a slot: a free one when there is one, else through
// moving placed players.
func (m *lineupMatcher) place(id int64) bool {
	return m.tryPlace(id, make(map[RosterSlot]bool))
}

// tryPlace moves id into one of its allowed slots, preferring a slot
// with room, else freeing one by moving one of its occupants elsewhere.
// visited holds the slots this search already tried.
//
// When id is an occupant being moved out, its current slot is already
// in visited, so it can only land somewhere else.
func (m *lineupMatcher) tryPlace(id int64, visited map[RosterSlot]bool) bool {
	for _, s := range m.allowed[id] {
		if !visited[s] && m.room(s) {
			m.assign(id, s)
			return true
		}
	}
	for _, s := range m.allowed[id] {
		if visited[s] {
			continue
		}
		visited[s] = true
		for _, occupant := range slices.Clone(m.occupants[s]) {
			if m.tryPlace(occupant, visited) {
				m.assign(id, s)
				return true
			}
		}
	}
	return false
}

// PlanAutopilotMoves orders the moves from the current placements to
// target so that ValidateAndResolveLineup accepts them and leaves every
// player in their target slot. Moves into a slot with room go first;
// when every remaining move is blocked, a BN player displaces an
// occupant of their target slot (who goes to BN, as set_lineup's
// displacement does; one who must stay is moved straight back), and
// players who only trade active slots among themselves keep their
// slots instead (their target is changed, the active set is not).
// fixed lists the players who must never move (FixedLineupPlayers):
// when the validator would displace one of them first, the BN player
// stays on BN and an occupant planned for BN keeps the slot instead.
//
// It returns the moves and the final placements, which equal target
// except for those kept slots.
func PlanAutopilotMoves(current, target map[int64]RosterSlot, limits map[RosterSlot]int, fixed map[int64]bool) ([]LineupMoveArg, map[int64]RosterSlot, error) {
	p := newLineupPlanner(current, target, limits, fixed)
	maxSteps := (len(current) + 1) * (len(current) + 1)
	for step := 0; ; step++ {
		if step > maxSteps {
			return nil, nil, fmt.Errorf("simulation: autopilot: lineup plan did not converge")
		}
		p.freeMoves()
		misplaced := p.misplaced()
		if len(misplaced) == 0 {
			return p.moves, p.target, nil
		}
		if q, ok := p.blockedBenchPlayer(misplaced); ok {
			if err := p.swapIn(q); err != nil {
				return nil, nil, err
			}
			continue
		}
		if err := p.keepCycle(misplaced[0]); err != nil {
			return nil, nil, err
		}
	}
}

// lineupPlanner simulates ValidateAndResolveLineup over the moves it
// emits: work is the working placement, batchPlaced the players a move
// already placed (never displaced again).
type lineupPlanner struct {
	work        map[int64]RosterSlot
	target      map[int64]RosterSlot
	limits      map[RosterSlot]int
	ids         []int64
	batchPlaced map[int64]bool
	fixed       map[int64]bool
	moves       []LineupMoveArg
}

func newLineupPlanner(current, target map[int64]RosterSlot, limits map[RosterSlot]int, fixed map[int64]bool) *lineupPlanner {
	p := &lineupPlanner{
		work:        make(map[int64]RosterSlot, len(current)),
		target:      make(map[int64]RosterSlot, len(target)),
		limits:      limits,
		fixed:       fixed,
		batchPlaced: make(map[int64]bool),
	}
	for id, s := range current {
		p.work[id] = s
		p.ids = append(p.ids, id)
		p.target[id] = s
	}
	for id, s := range target {
		p.target[id] = s
	}
	slices.Sort(p.ids)
	return p
}

// full mirrors needsDisplacement.
func (p *lineupPlanner) full(slot RosterSlot) bool {
	return needsDisplacement(p.work, slot, p.limits)
}

func (p *lineupPlanner) misplaced() []int64 {
	var out []int64
	for _, id := range p.ids {
		if p.work[id] != p.target[id] {
			out = append(out, id)
		}
	}
	return out
}

// move emits one move of id into slot and applies it, with the
// validator's displacement when slot is full. It returns the displaced
// player (0 for none).
func (p *lineupPlanner) move(id int64, slot RosterSlot) (int64, error) {
	var displaced int64
	if p.full(slot) {
		displaced = pickDisplacement(p.work, slot, batchPlacedSet(p.batchPlaced))
		if displaced == 0 {
			return 0, fmt.Errorf("simulation: autopilot: no player to displace from %s: %w", slot, ErrSlotCapacityExceeded)
		}
		p.work[displaced] = SlotBN
		p.batchPlaced[displaced] = true
	}
	p.moves = append(p.moves, LineupMoveArg{PlayerID: id, Slot: slot})
	p.work[id] = slot
	p.batchPlaced[id] = true
	return displaced, nil
}

func batchPlacedSet(placed map[int64]bool) map[int64]struct{} {
	out := make(map[int64]struct{}, len(placed))
	for id := range placed {
		out[id] = struct{}{}
	}
	return out
}

// freeMoves moves every misplaced player whose target slot has room,
// until none is left.
func (p *lineupPlanner) freeMoves() {
	for moved := true; moved; {
		moved = false
		for _, id := range p.ids {
			if t := p.target[id]; p.work[id] != t && !p.full(t) {
				_, _ = p.move(id, t) // a slot with room displaces no one
				moved = true
			}
		}
	}
}

// blockedBenchPlayer returns the first misplaced BN player; their
// target is a full active slot (freeMoves ran).
func (p *lineupPlanner) blockedBenchPlayer(misplaced []int64) (int64, bool) {
	for _, id := range misplaced {
		if p.work[id] == SlotBN {
			return id, true
		}
	}
	return 0, false
}

// swapIn moves BN player q into their full target slot. The validator
// displaces the slot's lowest-ID original occupant to BN; while that is
// a player who belongs in the slot, they are moved straight back, which
// displaces the next original occupant. q coming from BN leaves BN's
// count unchanged, and so does each move back.
func (p *lineupPlanner) swapIn(q int64) error {
	slot := p.target[q]
	if p.swapDisplacesFixed(slot) {
		return p.keepOnBench(q, slot)
	}
	displaced, err := p.move(q, slot)
	for err == nil && p.target[displaced] == slot {
		displaced, err = p.move(displaced, slot)
	}
	return err
}

// swapDisplacesFixed reports whether swapIn into slot would displace a
// fixed player: the validator displaces the slot's original occupants
// lowest ID first, and swapIn stops at the first one leaving the slot.
func (p *lineupPlanner) swapDisplacesFixed(slot RosterSlot) bool {
	for _, id := range p.ids {
		if p.work[id] != slot || p.batchPlaced[id] {
			continue
		}
		if p.fixed[id] {
			return true
		}
		if p.target[id] != slot {
			return false
		}
	}
	return false
}

// keepOnBench gives up moving BN player q into slot: q stays on BN and
// the lowest-ID occupant of slot planned for BN keeps slot instead, so
// every slot count stays as planned.
func (p *lineupPlanner) keepOnBench(q int64, slot RosterSlot) error {
	for _, id := range p.ids {
		if p.work[id] == slot && p.target[id] == SlotBN {
			p.target[q] = SlotBN
			p.target[id] = slot
			return nil
		}
	}
	return fmt.Errorf("simulation: autopilot: moving player %d into %s would displace a player who cannot move: %w",
		q, slot, ErrSlotCapacityExceeded)
}

// keepCycle handles the case where every misplaced player sits in an
// active slot and targets a full one: following, from start, each
// blocked slot to one of its misplaced occupants ends in a cycle of
// players who only trade active slots. They keep their current slots
// instead; each slot of the cycle loses and gains one player, so the
// target stays within every limit.
func (p *lineupPlanner) keepCycle(start int64) error {
	seen := make(map[RosterSlot]int)
	var chain []int64
	for id := start; ; {
		slot := p.work[id]
		if at, ok := seen[slot]; ok {
			for _, member := range chain[at:] {
				p.target[member] = p.work[member]
			}
			return nil
		}
		seen[slot] = len(chain)
		chain = append(chain, id)
		next, ok := p.misplacedIn(p.target[id])
		if !ok {
			return fmt.Errorf("simulation: autopilot: slot %s blocks player %d with no misplaced occupant: %w",
				p.target[id], id, ErrSlotCapacityExceeded)
		}
		id = next
	}
}

// misplacedIn returns the lowest-ID player in slot whose target is
// another slot.
func (p *lineupPlanner) misplacedIn(slot RosterSlot) (int64, bool) {
	for _, id := range p.ids {
		if p.work[id] == slot && p.target[id] != slot {
			return id, true
		}
	}
	return 0, false
}
