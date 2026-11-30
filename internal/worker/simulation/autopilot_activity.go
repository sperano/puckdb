package simulation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"go.temporal.io/sdk/activity"
)

// ============================================================================
// SetAutopilotLineups — the lineup autopilot of a LineupModeAutopilot pool
// (wiki puckdb/simulation.md > "Lineup autopilot").
//
// Runs once per simulated day, after every agent's turn and before
// CollectDayStats. For each agent, in one transaction:
//
//  1. Insert the autopilot_lineup_done marker for (pool, agent, day)
//     first. A retry of an attempt that committed, or an overlapping
//     attempt, fails here on ux_sim_transactions_autopilot_lineup_done and
//     writes nothing (the daily_turn_done pattern, wiki
//     puckdb/simulation-turn-idempotency.md).
//  2. Read the roster, who plays today (ListSimPlayersPlayingOnDate: the
//     schedule, never today's results) and the season-to-date stats
//     before the day.
//  3. SelectAutopilotLineup, PlanAutopilotMoves, then
//     ValidateAndResolveLineup — the set_lineup validator.
//  4. Write one lineup_set transaction with its sim_lineup_moves when a
//     player moves; none when nobody does.
// ============================================================================

// AutopilotLineupReasoning is the reasoning of every lineup_set row the
// autopilot writes, which tells it apart from an agent's set_lineup.
const AutopilotLineupReasoning = "autopilot: players with a game today fill the active slots, best season-to-date first; the others go to BN"

// autopilotLineupMarkerIndex is the unique index on (pool_id, agent_id,
// date) of the autopilot_lineup_done rows.
const autopilotLineupMarkerIndex = "ux_sim_transactions_autopilot_lineup_done"

// SetAutopilotLineupsInput is one pool day of the lineup autopilot.
type SetAutopilotLineupsInput struct {
	PoolID     int32       `json:"pool_id"`
	SimDate    pgtype.Date `json:"sim_date"`
	PoolConfig PoolConfig  `json:"pool_config"`
	AgentIDs   []int32     `json:"agent_ids"`
}

// SetAutopilotLineupsResult counts what the day's autopilot did.
type SetAutopilotLineupsResult struct {
	// AgentsChanged: agents whose lineup changed (one lineup_set each).
	AgentsChanged int `json:"agents_changed"`
	// AlreadySet: agents whose marker for the day was already committed.
	AlreadySet int `json:"already_set"`
}

// SetAutopilotLineups is the Temporal-activity entry point.
func (a *Activities) SetAutopilotLineups(ctx context.Context, in SetAutopilotLineupsInput) (SetAutopilotLineupsResult, error) {
	return autopilotActivity{
		tx: narrowTx(a.Tx, func(q SimQueries) autopilotQueries { return q }),
	}.SetAutopilotLineups(ctx, in)
}

// autopilotQueries is SetAutopilotLineups' query group: the marker, the
// roster and its players, who plays today, the season-to-date stats and
// the lineup_set write.
type autopilotQueries interface {
	InsertSimTransactionAutopilotLineupDone(ctx context.Context, arg sqlcdb.InsertSimTransactionAutopilotLineupDoneParams) error
	ListSimRosterByAgent(ctx context.Context, arg sqlcdb.ListSimRosterByAgentParams) ([]sqlcdb.SimRoster, error)
	playsTodayQueries
	seasonScoreQueries
	playerLookupQueries
	lineupWriteQueries
}

// playsTodayQueries tells whose team plays on the sim date (loadPlaysToday).
type playsTodayQueries interface {
	ListSimPlayersPlayingOnDate(ctx context.Context, arg sqlcdb.ListSimPlayersPlayingOnDateParams) ([]sqlcdb.ListSimPlayersPlayingOnDateRow, error)
}

// seasonScoreQueries reads season-to-date stats before the sim date
// (loadSeasonScores).
type seasonScoreQueries interface {
	ListSimFreeAgentSkaterStats(ctx context.Context, arg sqlcdb.ListSimFreeAgentSkaterStatsParams) ([]sqlcdb.ListSimFreeAgentSkaterStatsRow, error)
	ListSimFreeAgentGoalieStats(ctx context.Context, arg sqlcdb.ListSimFreeAgentGoalieStatsParams) ([]sqlcdb.ListSimFreeAgentGoalieStatsRow, error)
}

// autopilotActivity runs SetAutopilotLineups over its own transactor.
type autopilotActivity struct {
	tx Transactor[autopilotQueries]
}

// SetAutopilotLineups is (*Activities).SetAutopilotLineups' body.
func (p autopilotActivity) SetAutopilotLineups(ctx context.Context, in SetAutopilotLineupsInput) (SetAutopilotLineupsResult, error) {
	logger := activity.GetLogger(ctx)
	var res SetAutopilotLineupsResult
	for _, agentID := range in.AgentIDs {
		changed, err := p.setAgentLineup(ctx, in, agentID)
		switch {
		case isMarkerConflict(err, autopilotLineupMarkerIndex):
			res.AlreadySet++
		case err != nil:
			return res, fmt.Errorf("simulation: autopilot lineup (agent %d): %w", agentID, err)
		case changed:
			res.AgentsChanged++
		}
	}
	logger.Debug("SetAutopilotLineups complete",
		"pool_id", in.PoolID, "sim_date", in.SimDate.Time,
		"agents_changed", res.AgentsChanged, "already_set", res.AlreadySet)
	return res, nil
}

// setAgentLineup runs one agent's autopilot commit and reports whether
// a player moved.
func (p autopilotActivity) setAgentLineup(ctx context.Context, in SetAutopilotLineupsInput, agentID int32) (bool, error) {
	changed := false
	err := p.tx.InTx(ctx, func(q autopilotQueries) error {
		if err := q.InsertSimTransactionAutopilotLineupDone(ctx, sqlcdb.InsertSimTransactionAutopilotLineupDoneParams{
			PoolID: in.PoolID, AgentID: agentID, Date: in.SimDate,
		}); err != nil {
			return err
		}
		resolved, err := autopilotMoves(ctx, q, in, agentID)
		if err != nil || len(resolved) == 0 {
			return err
		}
		scope := TurnScope{PoolID: in.PoolID, AgentID: agentID, SimDate: in.SimDate}
		if _, err := applyLineupSet(ctx, q, scope, AutopilotLineupReasoning, resolved); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed, err
}

// autopilotMoves reads one agent's roster and returns the validated
// moves to today's autopilot lineup (none when it already is).
func autopilotMoves(ctx context.Context, q autopilotQueries, in SetAutopilotLineupsInput, agentID int32) ([]ResolvedLineupMove, error) {
	roster, err := q.ListSimRosterByAgent(ctx, sqlcdb.ListSimRosterByAgentParams{PoolID: in.PoolID, AgentID: agentID})
	if err != nil {
		return nil, fmt.Errorf("list roster: %w", err)
	}
	candidates, positions, err := loadLineupCandidates(ctx, q, in, roster)
	if err != nil {
		return nil, err
	}
	limits := in.PoolConfig.RosterPositions
	target, err := SelectAutopilotLineup(candidates, limits)
	if err != nil {
		return nil, err
	}
	current := make(map[int64]RosterSlot, len(roster))
	for _, r := range roster {
		current[r.PlayerID] = RosterSlot(r.Slot)
	}
	moves, final, err := PlanAutopilotMoves(current, target, limits, FixedLineupPlayers(candidates))
	if err != nil {
		return nil, err
	}
	resolved, err := ValidateAndResolveLineup(SetLineupArgs{Moves: moves},
		RosterState{Placements: current, Limits: limits}, positions)
	if err != nil {
		return nil, err
	}
	if err := checkResolvedLineup(current, resolved, final); err != nil {
		return nil, err
	}
	return resolved, nil
}

// errAutopilotPlanMismatch marks moves that the validator accepted but
// that do not lead to the planned lineup: a planner bug, never written.
var errAutopilotPlanMismatch = errors.New("simulation: autopilot: validated moves do not reach the planned lineup")

// checkResolvedLineup replays resolved over current and checks every
// player ends in their planned slot.
func checkResolvedLineup(current map[int64]RosterSlot, resolved []ResolvedLineupMove, planned map[int64]RosterSlot) error {
	got := make(map[int64]RosterSlot, len(current))
	for id, s := range current {
		got[id] = s
	}
	for _, m := range resolved {
		got[m.PlayerID] = m.ToSlot
		if m.DisplacedPlayerID != 0 {
			got[m.DisplacedPlayerID] = SlotBN
		}
	}
	for id, s := range planned {
		if got[id] != s {
			return fmt.Errorf("%w: player %d in %s, planned %s", errAutopilotPlanMismatch, id, got[id], s)
		}
	}
	return nil
}

// loadLineupCandidates builds the autopilot's view of a roster and the
// position catalog the validator checks it against. A player with a
// NULL position stays out of the catalog (and keeps their slot).
func loadLineupCandidates(ctx context.Context, q autopilotQueries, in SetAutopilotLineupsInput, roster []sqlcdb.SimRoster) ([]LineupCandidate, mapPositionCatalog, error) {
	ids := make([]int64, 0, len(roster))
	for _, r := range roster {
		ids = append(ids, r.PlayerID)
	}
	players, err := loadPlayersByIDs(ctx, q, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("load roster players: %w", err)
	}
	season := int32(in.PoolConfig.Season)
	plays, err := loadPlaysToday(ctx, q, season, in.SimDate, ids)
	if err != nil {
		return nil, nil, err
	}
	scores, err := loadSeasonScores(ctx, q, season, in.SimDate, ids)
	if err != nil {
		return nil, nil, err
	}
	positions := make(mapPositionCatalog, len(roster))
	out := make([]LineupCandidate, 0, len(roster))
	for _, r := range roster {
		p, ok := players[r.PlayerID]
		if !ok {
			return nil, nil, fmt.Errorf("roster player %d: not found", r.PlayerID)
		}
		c := LineupCandidate{
			PlayerID:   r.PlayerID,
			Slot:       RosterSlot(r.Slot),
			PlaysToday: plays[r.PlayerID],
			Score:      scores[r.PlayerID],
		}
		if p.Position.Valid {
			c.Position = p.Position.PlayerPosition
			positions[r.PlayerID] = c.Position
		}
		out = append(out, c)
	}
	return out, positions, nil
}

// loadPlaysToday returns the players among ids whose team has a
// regular-season game of season scheduled on simDate (wiki
// puckdb/simulation.md > "Player team" for how the team is found).
func loadPlaysToday(ctx context.Context, q playsTodayQueries, season int32, simDate pgtype.Date, ids []int64) (map[int64]bool, error) {
	out := make(map[int64]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListSimPlayersPlayingOnDate(ctx, sqlcdb.ListSimPlayersPlayingOnDateParams{
		Season: season, SimDate: simDate, PlayerIds: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("list players playing on date: %w", err)
	}
	for _, r := range rows {
		if r.PlaysToday {
			out[r.PlayerID] = true
		}
	}
	return out, nil
}

// loadSeasonScores returns each player's season-to-date autopilot score
// from regular-season games strictly before simDate: G + A + PPP for a
// skater, W for a goalie. A player without a game scores 0.
func loadSeasonScores(ctx context.Context, q seasonScoreQueries, season int32, simDate pgtype.Date, ids []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	skaters, err := q.ListSimFreeAgentSkaterStats(ctx, sqlcdb.ListSimFreeAgentSkaterStatsParams{
		PlayerIds: ids, Season: season, GameDate: simDate,
	})
	if err != nil {
		return nil, fmt.Errorf("list skater season stats: %w", err)
	}
	for _, r := range skaters {
		out[r.PlayerID] += skaterCompositeScore(SkaterStats{
			G: int(r.SeasonGoals), A: int(r.SeasonAssists), PPP: int(r.SeasonPpp),
		})
	}
	goalies, err := q.ListSimFreeAgentGoalieStats(ctx, sqlcdb.ListSimFreeAgentGoalieStatsParams{
		PlayerIds: ids, Season: season, GameDate: simDate,
	})
	if err != nil {
		return nil, fmt.Errorf("list goalie season stats: %w", err)
	}
	for _, r := range goalies {
		out[r.PlayerID] += int(r.SeasonWins)
	}
	return out, nil
}
