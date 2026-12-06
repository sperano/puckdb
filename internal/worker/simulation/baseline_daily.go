package simulation

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// streamerReason / baselineLineupReason are the reasoning the baseline
// records with its actions.
const (
	streamerReason       = "baseline streamer: the free agent with the most games over the next 7 days"
	baselineLineupReason = "baseline: players with a game today fill the active slots, best season-to-date first; the others go to BN"
)

// baselineDailyTurn runs one daily turn of a policy over the turn's input
// only (ManageRosterInput: roster, free agents and their stats from games
// before the sim date, and the schedule):
//
//  1. streamer only: at most one add_player (StreamerAdd).
//  2. in a LineupModeAgent pool, one set_lineup reaching the lineup
//     autopilot's rule over the roster after step 1 (a LineupModeAutopilot
//     pool's autopilot sets it after the turn).
//
// best-available and punt-goalies never add or drop.
func baselineDailyTurn(ctx context.Context, turn *baselineTurn, policy BaselinePolicy, in ManageRosterInput) string {
	roster := newBaselineRoster(in)
	var did []string
	if policy == BaselineStreamer {
		if add, ok := StreamerAdd(in); ok && turn.call(ctx, ToolAddPlayer, add) {
			roster.add(add)
			did = append(did, fmt.Sprintf("added %d", add.PlayerID))
		}
	}
	if !in.PoolConfig.Autopilot() {
		moves, err := roster.lineupMoves()
		switch {
		case err != nil:
			did = append(did, fmt.Sprintf("no lineup: %v", err))
		case len(moves) > 0 && turn.call(ctx, ToolSetLineup, SetLineupArgs{Moves: moves, Reason: baselineLineupReason}):
			did = append(did, fmt.Sprintf("set %d lineup moves", len(moves)))
		}
	}
	if len(did) == 0 {
		return fmt.Sprintf("baseline %s: no change", policy)
	}
	return fmt.Sprintf("baseline %s: %s", policy, strings.Join(did, "; "))
}

// baselineRoster is the turn's roster as the policy tracks it: the
// placements (updated after an accepted add) and, per player, whether
// they play today and their season-to-date lineup score.
type baselineRoster struct {
	in         ManageRosterInput
	placements map[int64]RosterSlot
	players    map[int64]baselinePlayer
}

// baselinePlayer is what the policy knows of one roster player or free
// agent from the turn's input.
type baselinePlayer struct {
	playsToday bool
	gamesAhead int
	// score is the lineup autopilot's key from games before the sim
	// date: skaters G + A + PPP, goalies W.
	score  int
	skater bool
}

func newBaselineRoster(in ManageRosterInput) *baselineRoster {
	players := make(map[int64]baselinePlayer, len(in.DailyPrompt.YourRoster))
	for _, row := range in.DailyPrompt.YourRoster {
		score, skater := seasonScore(row.Season)
		players[row.ID] = baselinePlayer{playsToday: row.PlaysToday, gamesAhead: row.GamesNext7Days, score: score, skater: skater}
	}
	return &baselineRoster{in: in, placements: maps.Clone(in.Roster.Placements), players: players}
}

// seasonScore returns a roster row's season-to-date lineup score and
// whether the row is a skater's. RosterRow.Season holds a SkaterStats or
// a GoalieStats when built, but a map once the input crossed an activity
// boundary as JSON, so the stats are read back through their JSON form:
// a goalie's carry W, a skater's G.
func seasonScore(stats any) (int, bool) {
	raw, err := json.Marshal(stats)
	if err != nil {
		return 0, false
	}
	var probe struct {
		W   *int `json:"W"`
		G   *int `json:"G"`
		A   int  `json:"A"`
		PPP int  `json:"PPP"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return 0, false
	}
	switch {
	case probe.W != nil:
		return *probe.W, false
	case probe.G != nil:
		return skaterCompositeScore(SkaterStats{G: *probe.G, A: probe.A, PPP: probe.PPP}), true
	default:
		return 0, false
	}
}

// add applies an accepted add: the player lands on BN, the drop leaves.
func (r *baselineRoster) add(args AddPlayerArgs) {
	if args.DropPlayerID != nil {
		delete(r.placements, *args.DropPlayerID)
	}
	r.placements[args.PlayerID] = SlotBN
	for _, fa := range r.in.DailyPrompt.TopFreeAgents.Skaters {
		if fa.ID == args.PlayerID {
			r.players[fa.ID] = baselinePlayer{playsToday: fa.PlaysToday, gamesAhead: fa.GamesNext7Days,
				score: skaterCompositeScore(fa.Season), skater: true}
		}
	}
}

// lineupMoves returns the set_lineup moves to the lineup autopilot's
// lineup (SelectAutopilotLineup, PlanAutopilotMoves), none when the
// roster is already there.
func (r *baselineRoster) lineupMoves() ([]LineupMoveArg, error) {
	ids := slices.Sorted(maps.Keys(r.placements))
	candidates := make([]LineupCandidate, 0, len(ids))
	for _, id := range ids {
		p := r.players[id]
		candidates = append(candidates, LineupCandidate{
			PlayerID:   id,
			Position:   r.in.Positions[id],
			Slot:       r.placements[id],
			PlaysToday: p.playsToday,
			Score:      p.score,
		})
	}
	limits := r.in.Roster.Limits
	target, err := SelectAutopilotLineup(candidates, limits)
	if err != nil {
		return nil, err
	}
	moves, _, err := PlanAutopilotMoves(r.placements, target, limits, FixedLineupPlayers(candidates))
	return moves, err
}

// StreamerAdd returns the streamer's add for this turn, if any. The
// candidate is the best free-agent skater of the turn's top_free_agents
// (the list a model sees) by games over the next 7 days, then recent
// G + A + PPP, then season G + A + PPP, then lower ID, and it needs at
// least one game ahead. With room on BN it is added without a drop.
// With BN full the drop is the bench skater outside the core (the roster's
// best skaters by season G + A + PPP, as many as the active skater slots)
// with the fewest games ahead (then lower season score, then lower ID),
// and only when the candidate has strictly more games ahead.
func StreamerAdd(in ManageRosterInput) (AddPlayerArgs, bool) {
	best, ok := bestStreamCandidate(in)
	if !ok {
		return AddPlayerArgs{}, false
	}
	add := AddPlayerArgs{PlayerID: best.ID, Reason: streamerReason}
	if checkAcquisitionCapacity(in.Roster, nil) == nil {
		return add, true
	}
	drop, ok := streamerDrop(in)
	if !ok || drop.GamesNext7Days >= best.GamesNext7Days {
		return AddPlayerArgs{}, false
	}
	add.DropPlayerID = &drop.ID
	return add, true
}

// bestStreamCandidate is StreamerAdd's candidate: a free agent with a
// skater position and a game ahead.
func bestStreamCandidate(in ManageRosterInput) (FreeAgentSkaterCandidate, bool) {
	free := setOf(in.FreeAgents)
	var out []FreeAgentSkaterCandidate
	for _, fa := range in.DailyPrompt.TopFreeAgents.Skaters {
		if _, ok := free[fa.ID]; !ok || fa.GamesNext7Days == 0 || !isSkaterPosition(in.Positions[fa.ID]) {
			continue
		}
		out = append(out, fa)
	}
	if len(out) == 0 {
		return FreeAgentSkaterCandidate{}, false
	}
	return slices.MinFunc(out, func(a, b FreeAgentSkaterCandidate) int {
		return cmp.Or(
			cmp.Compare(b.GamesNext7Days, a.GamesNext7Days),
			cmp.Compare(b.RecentScore, a.RecentScore),
			cmp.Compare(skaterCompositeScore(b.Season), skaterCompositeScore(a.Season)),
			cmp.Compare(a.ID, b.ID),
		)
	}), true
}

// streamerDrop is StreamerAdd's drop: a bench skater outside the core.
func streamerDrop(in ManageRosterInput) (RosterRow, bool) {
	var skaters []RosterRow
	for _, row := range in.DailyPrompt.YourRoster {
		if _, isSkater := seasonScore(row.Season); isSkater && isSkaterPosition(in.Positions[row.ID]) {
			skaters = append(skaters, row)
		}
	}
	slices.SortFunc(skaters, func(a, b RosterRow) int {
		sa, _ := seasonScore(a.Season)
		sb, _ := seasonScore(b.Season)
		return cmp.Or(cmp.Compare(sb, sa), cmp.Compare(a.ID, b.ID))
	})
	core := min(activeSkaterSlots(in.Roster.Limits), len(skaters))
	var bench []RosterRow
	for _, row := range skaters[core:] {
		if in.Roster.Placements[row.ID] == SlotBN {
			bench = append(bench, row)
		}
	}
	if len(bench) == 0 {
		return RosterRow{}, false
	}
	return slices.MinFunc(bench, func(a, b RosterRow) int {
		sa, _ := seasonScore(a.Season)
		sb, _ := seasonScore(b.Season)
		return cmp.Or(cmp.Compare(a.GamesNext7Days, b.GamesNext7Days), cmp.Compare(sa, sb), cmp.Compare(a.ID, b.ID))
	}), true
}

// activeSkaterSlots counts the active slots a skater may fill.
func activeSkaterSlots(limits map[RosterSlot]int) int {
	return limits[SlotC] + limits[SlotLW] + limits[SlotRW] + limits[SlotD] + limits[SlotUtil]
}

// isSkaterPosition reports whether position is one of the four skater
// positions the simulator slots.
func isSkaterPosition(position sqlcdb.PlayerPosition) bool {
	switch position {
	case sqlcdb.PlayerPositionC, sqlcdb.PlayerPositionLW, sqlcdb.PlayerPositionRW, sqlcdb.PlayerPositionD:
		return true
	default:
		return false
	}
}
