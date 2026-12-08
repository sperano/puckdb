package trade

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Queries is the database access Load needs.
type Queries interface {
	planner.Queries
	GetLatestYahooLeagueRosterDateOnOrBefore(ctx context.Context, arg sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams) (pgtype.Date, error)
	ListTradeReplacementPlayers(ctx context.Context, arg sqlcdb.ListTradeReplacementPlayersParams) ([]sqlcdb.ListTradeReplacementPlayersRow, error)
	GetLatestRegularSeasonGameDate(ctx context.Context, season int32) (pgtype.Date, error)
}

// TeamRequest is one team of a requested trade.
type TeamRequest struct {
	TeamID int
	Sends  []int
	Drops  []int
}

// Request names a trade between two teams of an imported league.
type Request struct {
	Season, LeagueID int
	Teams            [2]TeamRequest
	// From and To are the evaluation horizon's first and last fantasy days.
	From, To time.Time
	Now      time.Time
	// Schedules gives the clubs' future games; nil, or a source without a
	// club's schedule, leaves that club the games of imported days only.
	Schedules planner.ScheduleSource
}

// Loaded is what the database holds for building a trade's scenario.
type Loaded struct {
	Constraints planner.Constraints
	Rules       Rules
	// RosterDates are each team's imported roster date, the latest on or
	// before the current fantasy day.
	RosterDates [2]time.Time
	// ReplacementRosterDate is the league roster day the unrostered players
	// are read against; zero when no roster is imported.
	ReplacementRosterDate time.Time
	// Schedule says which clubs' games came from a cached schedule.
	Schedule planner.ScheduleCoverage
	Input    Input
}

// replacementAssumption is stated because the imported pool does not say
// which unrostered players are free agents and which are on waivers.
const replacementAssumption = "every unrostered player of the league's imported pool is taken to be on waivers: " +
	"he can play from the claim's processing day (the pool does not tell free agents from waiver players)"

// Load reads the league's rules, both teams' current rosters and add
// budgets, the unrostered players of the league's pool and the horizon's
// games. A league whose rules block planning still loads; Build refuses it.
func Load(ctx context.Context, q Queries, req Request) (Loaded, error) {
	snapshot, err := draft.LoadRulesSnapshot(ctx, q, req.Season, req.LeagueID)
	if err != nil {
		return Loaded{}, err
	}
	loaded := Loaded{Constraints: planner.ConstraintsFor(snapshot), Rules: RulesFor(snapshot)}
	today := loaded.Constraints.FantasyDay(req.Now)
	loaded.Input = Input{Now: req.Now, From: truncateDay(req.From), To: truncateDay(req.To), Assumptions: []string{replacementAssumption}}
	for i, team := range req.Teams {
		week, err := planner.LoadTeamWeek(ctx, q, noSchedules{}, planner.TeamWeekRequest{
			Season: req.Season, LeagueID: req.LeagueID, TeamID: team.TeamID, From: today, To: today, Now: req.Now,
		})
		if err != nil {
			return Loaded{}, err
		}
		loaded.RosterDates[i] = week.RosterDate
		loaded.Input.Sides[i] = Side{
			TeamID: team.TeamID, Roster: week.Input.Roster, Budget: week.Budget, Sends: team.Sends, Drops: team.Drops,
		}
	}
	if loaded.ReplacementRosterDate, loaded.Input.Replacements, err = loadReplacements(ctx, q, loaded.Constraints, req, today); err != nil {
		return Loaded{}, err
	}
	if err := loaded.loadSchedule(ctx, q, req); err != nil {
		return Loaded{}, err
	}
	return loaded, nil
}

// noSchedules is the schedule source of the LoadTeamWeek calls, which Load
// reads only for rosters and add budgets: the horizon's games come from
// loadSchedule, so no cached club schedule is read for a discarded week.
// It is also the source of a request without Schedules.
type noSchedules struct{}

func (noSchedules) ClubSchedule(context.Context, int, string) (planner.ClubSchedule, error) {
	return planner.ClubSchedule{}, planner.ErrNoSchedule
}

// loadReplacements reads the league's pool players on no team's roster on
// the league's latest roster day by today, and that day; none when no
// roster is imported.
func loadReplacements(ctx context.Context, q Queries, c planner.Constraints, req Request, today time.Time) (time.Time, []planner.Candidate, error) {
	date, err := q.GetLatestYahooLeagueRosterDateOnOrBefore(ctx, sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams{
		LeagueID: int32(req.LeagueID), OnOrBefore: pgtype.Date{Time: today, Valid: true},
	})
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("find roster date of league %d: %w", req.LeagueID, err)
	}
	if !date.Valid {
		return time.Time{}, nil, nil
	}
	rows, err := q.ListTradeReplacementPlayers(ctx, sqlcdb.ListTradeReplacementPlayersParams{
		LeagueKey: c.LeagueKey, LeagueID: int32(req.LeagueID), RosterDate: date,
	})
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("load replacement players of league %s: %w", c.LeagueKey, err)
	}
	// A blocking waiver rule makes Build refuse the league, so an unknown
	// processing day leaves the candidates without one.
	available, err := c.ClaimProcessDate(req.Now)
	if err != nil {
		available = time.Time{}
	}
	candidates := make([]planner.Candidate, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, planner.Candidate{
			Player: planner.RosterPlayer{
				YahooPlayerID: int(row.YahooPlayerID), Name: row.FullName, EligiblePositions: row.EligiblePositions,
				Availability: planner.AvailabilityFromYahoo(row.Status, true), NHLTeamID: row.NHLTeamID,
			},
			AvailableFrom: available,
		})
	}
	return date.Time, candidates, nil
}

// loadSchedule reads the horizon's games of every club involved, from the
// cached schedules when the request has them, and how far the schedule
// reaches: the season's last imported regular-season game, or the cached
// schedules' end when every club's schedule was read.
func (l *Loaded) loadSchedule(ctx context.Context, q Queries, req Request) error {
	var clubs []int64
	for _, side := range l.Input.Sides {
		for _, player := range side.Roster {
			clubs = append(clubs, player.NHLTeamID)
		}
	}
	for _, candidate := range l.Input.Replacements {
		clubs = append(clubs, candidate.Player.NHLTeamID)
	}
	schedules := req.Schedules
	if schedules == nil {
		schedules = noSchedules{}
	}
	games, coverage, err := planner.LoadGames(ctx, q, schedules, l.Constraints, req.Season, clubs, l.Input.From, l.Input.To)
	if err != nil {
		return err
	}
	l.Input.Games, l.Schedule = games, coverage
	through, err := q.GetLatestRegularSeasonGameDate(ctx, int32(draft.NHLSeasonID(req.Season)))
	if err != nil {
		return fmt.Errorf("find the end of season %d's imported schedule: %w", req.Season, err)
	}
	if through.Valid {
		l.Input.ScheduledThrough = through.Time
	}
	if len(coverage.MissingClubs) == 0 && coverage.Through.After(l.Input.ScheduledThrough) {
		l.Input.ScheduledThrough = coverage.Through
	}
	return nil
}
