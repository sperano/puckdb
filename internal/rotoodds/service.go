package rotoodds

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Errors of a request the service cannot answer.
var (
	ErrInvalidRequest = errors.New("invalid roto odds request")
	// ErrNoSeasonDates means the imported league has no start or end date,
	// so its scoring period is unknown.
	ErrNoSeasonDates = errors.New("league has no season dates")
	// ErrSeasonNotOver means a backtest's league season has not ended.
	ErrSeasonNotOver = errors.New("league season is not over")
)

// Queries is the database access Service needs; *sqlcdb.Queries satisfies
// it.
type Queries interface {
	planner.Queries
	GetYahooLeague(ctx context.Context, id int32) (sqlcdb.YahooLeague, error)
	GetYahooTeamsByLeague(ctx context.Context, leagueID int32) ([]sqlcdb.YahooTeam, error)
	ListYahooLeagueRosterDailyProduction(ctx context.Context, arg sqlcdb.ListYahooLeagueRosterDailyProductionParams) ([]sqlcdb.ListYahooLeagueRosterDailyProductionRow, error)
	ListMatchupOddsPlayers(ctx context.Context, yahooPlayerIDs []int64) ([]sqlcdb.ListMatchupOddsPlayersRow, error)
	ListNHLDayImportDates(ctx context.Context, arg sqlcdb.ListNHLDayImportDatesParams) ([]pgtype.Date, error)
	ListRegularSeasonGameStates(ctx context.Context, arg sqlcdb.ListRegularSeasonGameStatesParams) ([]sqlcdb.ListRegularSeasonGameStatesRow, error)
}

// Service computes a rotisserie league's final standings odds from the
// database, the cached club schedules and the in-season forecast.
type Service struct {
	Queries   Queries
	Forecasts matchupodds.ForecastSource
	// Schedules gives the clubs' future games; nil leaves the games of
	// imported days only (TeamReport.Schedule says so).
	Schedules planner.ScheduleSource
	// Projection is the config of the preseason projection the forecast
	// starts from.
	Projection projection.Config
}

// Request names one imported league, the clock, the forecast's draws and
// seed and, optionally, the games limit per slot replacing the league's
// (0: no limit).
type Request struct {
	Season, LeagueID int
	Now              time.Time
	MaxGamesPerSlot  *int
	Draws            int
	Seed             uint64
}

// Standings rebuilds the league's season-to-date totals and simulates the
// rest of its season. A league that is not scored by rotisserie categories
// fails with ErrUnsupportedFormat.
func (s Service) Standings(ctx context.Context, req Request) (Report, error) {
	c, report, err := s.prepare(ctx, req)
	if err != nil {
		return Report{}, err
	}
	if err := s.loadCurrent(ctx, req, &report); err != nil {
		return Report{}, err
	}
	in := Input{Rules: report.Rules, Draws: req.Draws}
	for _, team := range report.Teams {
		in.Teams = append(in.Teams, Team{TeamID: team.TeamID, Current: team.Current, Used: team.Used})
	}
	if !report.Remaining() {
		in.Draws = 1
		if report.Odds, err = Simulate(in, forecast.GameDraws{Draws: in.Draws}); err != nil {
			return Report{}, err
		}
	} else if report.Odds, err = s.simulateRemaining(ctx, c, req, &report, in); err != nil {
		return Report{}, err
	}
	report.Warnings = report.warnings()
	return report, nil
}

// prepare validates the request and reads the league's rules, season
// dates and teams.
func (s Service) prepare(ctx context.Context, req Request) (planner.Constraints, Report, error) {
	if err := validateRequest(req); err != nil {
		return planner.Constraints{}, Report{}, err
	}
	snapshot, err := draft.LoadRulesSnapshot(ctx, s.Queries, req.Season, req.LeagueID)
	if err != nil {
		return planner.Constraints{}, Report{}, err
	}
	c := planner.ConstraintsFor(snapshot)
	rules, err := RulesFor(c, snapshot.Rules.Settings, req.MaxGamesPerSlot)
	if err != nil {
		return planner.Constraints{}, Report{}, err
	}
	report := Report{Season: req.Season, LeagueID: req.LeagueID, LeagueKey: rules.LeagueKey, Rules: rules,
		Now: req.Now, Today: c.FantasyDay(req.Now), Draws: req.Draws, Seed: req.Seed}
	if err := s.loadLeague(ctx, req, &report); err != nil {
		return planner.Constraints{}, Report{}, err
	}
	return c, report, nil
}

func validateRequest(req Request) error {
	switch {
	case req.Season <= 0 || req.LeagueID <= 0:
		return fmt.Errorf("%w: season and league are required", ErrInvalidRequest)
	case req.Now.IsZero():
		return fmt.Errorf("%w: no current time", ErrInvalidRequest)
	case req.Draws <= 0 || req.Draws > forecast.MaxDraws:
		return fmt.Errorf("%w: draws must be in [1, %d], got %d", ErrInvalidRequest, forecast.MaxDraws, req.Draws)
	case req.MaxGamesPerSlot != nil && *req.MaxGamesPerSlot < 0:
		return fmt.Errorf("%w: games limit per slot must not be negative, got %d", ErrInvalidRequest, *req.MaxGamesPerSlot)
	}
	return nil
}

// loadLeague reads the league's name, scoring period and teams.
func (s Service) loadLeague(ctx context.Context, req Request, report *Report) error {
	league, err := s.Queries.GetYahooLeague(ctx, int32(req.LeagueID))
	if err != nil {
		return fmt.Errorf("load league %d: %w", req.LeagueID, err)
	}
	if int(league.Season) != req.Season {
		return fmt.Errorf("%w: league %d is imported for season %d, not %d", ErrInvalidRequest, req.LeagueID, league.Season, req.Season)
	}
	if !league.StartDate.Valid || !league.EndDate.Valid {
		return fmt.Errorf("league %d: %w", req.LeagueID, ErrNoSeasonDates)
	}
	report.LeagueName = league.Name
	report.SeasonStart, report.SeasonEnd = league.StartDate.Time, league.EndDate.Time
	teams, err := s.Queries.GetYahooTeamsByLeague(ctx, int32(req.LeagueID))
	if err != nil {
		return fmt.Errorf("load teams of league %d: %w", req.LeagueID, err)
	}
	for _, team := range teams {
		report.Teams = append(report.Teams, TeamReport{TeamID: int(team.ID), Name: team.Name, Used: map[string]int64{}})
	}
	return nil
}

func truncateDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: truncateDay(t), Valid: true}
}
