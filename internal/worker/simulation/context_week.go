package simulation

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// gamesAheadDays is the window of the daily context's games_next_7_days:
// the sim date and the 6 days after it, i.e. until a weekly pool's next
// turn (WeeklyTurnIntervalDays).
const gamesAheadDays = WeeklyTurnIntervalDays

// playerSchedule is one player's schedule as of a sim date: whether
// their team plays that day, and how many games it has in the
// gamesAheadDays days starting that day.
type playerSchedule struct {
	playsToday bool
	gamesAhead int
}

// loadSchedule returns the schedule of each player among ids whose team
// is known (wiki puckdb/simulation.md > "Player team"); a player without
// an earlier box score has no entry (no game today, none ahead).
func loadSchedule(ctx context.Context, q playsTodayQueries, season int32, simDate pgtype.Date, ids []int64) (map[int64]playerSchedule, error) {
	out := make(map[int64]playerSchedule, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListSimPlayersPlayingOnDate(ctx, sqlcdb.ListSimPlayersPlayingOnDateParams{
		Season: season, SimDate: simDate, PlayerIds: ids, HorizonDays: gamesAheadDays,
	})
	if err != nil {
		return nil, fmt.Errorf("list players playing on date: %w", err)
	}
	for _, r := range rows {
		out[r.PlayerID] = playerSchedule{playsToday: r.PlaysToday, gamesAhead: int(r.GamesAhead)}
	}
	return out, nil
}

// skaterStatsFromRow splits one stats row into its last-7-day and
// season-to-date blocks.
func skaterStatsFromRow(r sqlcdb.ListSimFreeAgentSkaterStatsRow) (last7, season SkaterStats) {
	last7 = SkaterStats{
		G: int(r.RecentGoals), A: int(r.RecentAssists), PlusMinus: int(r.RecentPlusMinus),
		PIM: int(r.RecentPim), PPP: int(r.RecentPpp), SOG: int(r.RecentSog),
	}
	season = SkaterStats{
		G: int(r.SeasonGoals), A: int(r.SeasonAssists), PlusMinus: int(r.SeasonPlusMinus),
		PIM: int(r.SeasonPim), PPP: int(r.SeasonPpp), SOG: int(r.SeasonSog),
	}
	return last7, season
}

// goalieStatsFromRow splits one stats row into its last-7-day and
// season-to-date blocks, GAA derived from the GA and TOI components.
func goalieStatsFromRow(r sqlcdb.ListSimFreeAgentGoalieStatsRow) (last7, season GoalieStats) {
	last7 = GoalieStats{
		W: int(r.RecentWins), GA: int(r.RecentGa),
		GAA: goalsAgainstAverage(int(r.RecentGa), int(r.RecentToi)),
	}
	season = GoalieStats{
		W: int(r.SeasonWins), GA: int(r.SeasonGa),
		GAA: goalsAgainstAverage(int(r.SeasonGa), int(r.SeasonToi)),
	}
	return last7, season
}

// fillRosterStats sets each roster row's last_7 (the 7 days before the
// sim date: since the previous turn of a weekly pool) and season blocks,
// from regular-season games strictly before the sim date. A player
// without a game gets zeroed blocks of their kind (skater or goalie).
func fillRosterStats(ctx context.Context, q seasonScoreQueries, scope TurnScope, rows []RosterRow, players map[int64]sqlcdb.Player) error {
	var skaterIDs, goalieIDs []int64
	for _, r := range rows {
		if isGoalie(players[r.ID]) {
			goalieIDs = append(goalieIDs, r.ID)
		} else {
			skaterIDs = append(skaterIDs, r.ID)
		}
	}
	season := int32(scope.PoolConfig.Season)
	skaters := map[int64]sqlcdb.ListSimFreeAgentSkaterStatsRow{}
	if len(skaterIDs) > 0 {
		got, err := q.ListSimFreeAgentSkaterStats(ctx, sqlcdb.ListSimFreeAgentSkaterStatsParams{
			PlayerIds: skaterIDs, Season: season, GameDate: scope.SimDate,
		})
		if err != nil {
			return fmt.Errorf("list roster skater stats: %w", err)
		}
		for _, r := range got {
			skaters[r.PlayerID] = r
		}
	}
	goalies := map[int64]sqlcdb.ListSimFreeAgentGoalieStatsRow{}
	if len(goalieIDs) > 0 {
		got, err := q.ListSimFreeAgentGoalieStats(ctx, sqlcdb.ListSimFreeAgentGoalieStatsParams{
			PlayerIds: goalieIDs, Season: season, GameDate: scope.SimDate,
		})
		if err != nil {
			return fmt.Errorf("list roster goalie stats: %w", err)
		}
		for _, r := range got {
			goalies[r.PlayerID] = r
		}
	}
	for i := range rows {
		if isGoalie(players[rows[i].ID]) {
			rows[i].Last7, rows[i].Season = goalieStatsFromRow(goalies[rows[i].ID])
		} else {
			rows[i].Last7, rows[i].Season = skaterStatsFromRow(skaters[rows[i].ID])
		}
	}
	return nil
}

// fillFreeAgentSchedule sets plays_today and games_next_7_days on the
// ranked free agents, with one schedule read for both lists.
func fillFreeAgentSchedule(ctx context.Context, q playsTodayQueries, scope TurnScope, top *TopFreeAgents) error {
	ids := make([]int64, 0, len(top.Skaters)+len(top.Goalies))
	for _, c := range top.Skaters {
		ids = append(ids, c.ID)
	}
	for _, c := range top.Goalies {
		ids = append(ids, c.ID)
	}
	sched, err := loadSchedule(ctx, q, int32(scope.PoolConfig.Season), scope.SimDate, ids)
	if err != nil {
		return err
	}
	for i := range top.Skaters {
		s := sched[top.Skaters[i].ID]
		top.Skaters[i].PlaysToday, top.Skaters[i].GamesNext7Days = s.playsToday, s.gamesAhead
	}
	for i := range top.Goalies {
		s := sched[top.Goalies[i].ID]
		top.Goalies[i].PlaysToday, top.Goalies[i].GamesNext7Days = s.playsToday, s.gamesAhead
	}
	return nil
}

// loadResolvedClaims returns the agent's claims resolved since its
// previous turn: after the day one turn interval before the sim date
// (yesterday in a daily pool, 7 days ago in a weekly one), up to the sim
// date. ProcessWaivers runs before the day's turns, so a claim resolved
// on the previous turn's day was shown at that turn.
func (b rosterContextActivity) loadResolvedClaims(ctx context.Context, scope TurnScope) ([]ResolvedClaimRow, error) {
	rows, err := b.q.ListSimWaiverClaimsResolvedByAgent(ctx, sqlcdb.ListSimWaiverClaimsResolvedByAgentParams{
		PoolID:  scope.PoolID,
		AgentID: scope.AgentID,
		Since:   addDays(scope.SimDate, -scope.PoolConfig.TurnIntervalDays()),
		SimDate: scope.SimDate,
	})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rows)*2)
	for _, r := range rows {
		ids = append(ids, r.PlayerID)
		if r.DropPlayerID.Valid {
			ids = append(ids, r.DropPlayerID.Int64)
		}
	}
	players, err := loadPlayersByIDs(ctx, b.q, ids)
	if err != nil {
		return nil, fmt.Errorf("batch load resolved-claim players: %w", err)
	}
	out := make([]ResolvedClaimRow, 0, len(rows))
	for _, r := range rows {
		p, ok := players[r.PlayerID]
		if !ok {
			return nil, fmt.Errorf("get claimed player %d: not found", r.PlayerID)
		}
		row := ResolvedClaimRow{
			Player:     p.FirstName + " " + p.LastName,
			ID:         r.PlayerID,
			Status:     r.Status,
			ResolvedOn: pgconv.FormatDate(r.ResolvedAt),
		}
		if r.DropPlayerID.Valid {
			dp, ok := players[r.DropPlayerID.Int64]
			if !ok {
				return nil, fmt.Errorf("get claim drop player %d: not found", r.DropPlayerID.Int64)
			}
			row.DropPlayer = dp.FirstName + " " + dp.LastName
		}
		out = append(out, row)
	}
	return out, nil
}
