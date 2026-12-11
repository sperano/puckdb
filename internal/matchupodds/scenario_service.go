package matchupodds

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Scenarios simulates the rest of the team's matchup week once, as Odds
// does, and plays each scenario on the same draws: a scenario's change
// against the baseline is paired draw by draw, so it measures the moves,
// not sampling luck, and comes with its Monte Carlo standard error. The
// forecast also keeps the draws of every player a scenario adds, so the
// baseline may differ from Odds' within simulation noise. A week with no
// day left fails with ErrWeekOver; a scenario that breaks a rule is
// returned with its problems, not simulated.
func (s Service) Scenarios(ctx context.Context, req ScenarioRequest) (ScenarioReport, error) {
	if err := validateScenarios(req.Scenarios); err != nil {
		return ScenarioReport{}, err
	}
	c, report, err := s.prepare(ctx, req.Request)
	if err != nil {
		return ScenarioReport{}, err
	}
	if !report.Remaining() {
		return ScenarioReport{}, fmt.Errorf("%w: it ended %s", ErrWeekOver, report.WeekEnd.Format(dateLayout))
	}
	pool, err := s.loadPickups(ctx, c, req)
	if err != nil {
		return ScenarioReport{}, err
	}
	extra := slices.SortedFunc(maps.Values(pool), func(a, b planner.RosterPlayer) int { return cmp.Compare(a.YahooPlayerID, b.YahooPlayerID) })
	in, rem, err := s.load(ctx, c, req.Request, &report, extra)
	if err != nil {
		return ScenarioReport{}, err
	}
	for _, p := range extra {
		if _, ok := report.Players[p.YahooPlayerID]; !ok {
			report.Players[p.YahooPlayerID] = p.Name
		}
	}
	odds, draws, err := simulate(in, true)
	if err != nil {
		return ScenarioReport{}, err
	}
	report.Odds = odds
	report.Warnings = report.warnings()
	out := ScenarioReport{Report: report,
		PointsStdErr: meanStdErr(len(draws.overall), func(d int) float64 { return points(draws.overall[d]) })}
	base := scenarioBase{c: c, rem: rem, in: in, draws: draws, report: &out.Report, pool: pool, now: req.Now}
	for _, scenario := range req.Scenarios {
		result, err := base.evaluate(scenario)
		if err != nil {
			return ScenarioReport{}, err
		}
		out.Scenarios = append(out.Scenarios, result)
	}
	return out, nil
}

// loadPickups reads the players the scenarios add among the league's pool
// players on no team's roster on the league's latest roster day by today;
// a requested player who is not one is left out (the scenario reports it).
func (s Service) loadPickups(ctx context.Context, c planner.Constraints, req ScenarioRequest) (map[int]planner.RosterPlayer, error) {
	wanted := map[int]bool{}
	for _, scenario := range req.Scenarios {
		for _, p := range scenario.Pickups {
			wanted[p.AddYahooPlayerID] = true
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	date, err := s.Queries.GetLatestYahooLeagueRosterDateOnOrBefore(ctx, sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams{
		LeagueID: int32(req.LeagueID), OnOrBefore: pgtype.Date{Time: c.FantasyDay(req.Now), Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("find roster date of league %d: %w", req.LeagueID, err)
	}
	if !date.Valid {
		return nil, fmt.Errorf("league %d: %w", req.LeagueID, planner.ErrNoRoster)
	}
	rows, err := s.Queries.ListTradeReplacementPlayers(ctx, sqlcdb.ListTradeReplacementPlayersParams{
		LeagueKey: c.LeagueKey, LeagueID: int32(req.LeagueID), RosterDate: date,
	})
	if err != nil {
		return nil, fmt.Errorf("load unrostered players of league %s: %w", c.LeagueKey, err)
	}
	pool := map[int]planner.RosterPlayer{}
	for _, row := range rows {
		id := int(row.YahooPlayerID)
		if !wanted[id] {
			continue
		}
		pool[id] = planner.RosterPlayer{
			YahooPlayerID: id, Name: row.FullName, EligiblePositions: row.EligiblePositions, Slot: draft.SlotBench,
			Availability: planner.AvailabilityFromYahoo(row.Status, true), NHLTeamID: row.NHLTeamID,
		}
	}
	return pool, nil
}
