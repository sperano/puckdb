package matchupodds

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Errors of a request the service cannot answer.
var (
	ErrInvalidRequest = errors.New("invalid matchup odds request")
	// ErrNoMatchup means no imported matchup of the team, with its week's
	// dates, covers the current fantasy day.
	ErrNoMatchup = errors.New("no matchup with week dates covers the day")
)

// Queries is the database access Service needs; *sqlcdb.Queries satisfies
// it.
type Queries interface {
	planner.Queries
	GetYahooTeamMatchupOnDate(ctx context.Context, arg sqlcdb.GetYahooTeamMatchupOnDateParams) (sqlcdb.YahooMatchup, error)
	ListYahooLeagueRosterDailyProduction(ctx context.Context, arg sqlcdb.ListYahooLeagueRosterDailyProductionParams) ([]sqlcdb.ListYahooLeagueRosterDailyProductionRow, error)
	ListMatchupOddsPlayers(ctx context.Context, yahooPlayerIDs []int64) ([]sqlcdb.ListMatchupOddsPlayersRow, error)
	ListNHLDayImportDates(ctx context.Context, arg sqlcdb.ListNHLDayImportDatesParams) ([]pgtype.Date, error)
	ListRegularSeasonGameStates(ctx context.Context, arg sqlcdb.ListRegularSeasonGameStatesParams) ([]sqlcdb.ListRegularSeasonGameStatesRow, error)
	GetLatestYahooLeagueRosterDateOnOrBefore(ctx context.Context, arg sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams) (pgtype.Date, error)
	ListTradeReplacementPlayers(ctx context.Context, arg sqlcdb.ListTradeReplacementPlayersParams) ([]sqlcdb.ListTradeReplacementPlayersRow, error)
}

// ForecastSource loads the forecast's inputs; *forecast.PGStore satisfies
// it.
type ForecastSource interface {
	LoadPrior(ctx context.Context, cfg projection.Config, season int) (projection.Snapshot, error)
	LoadSeason(ctx context.Context, season int) (forecast.SeasonData, error)
}

// Service computes a team's current matchup odds from the database, the
// cached club schedules and the in-season forecast.
type Service struct {
	Queries   Queries
	Forecasts ForecastSource
	// Schedules gives the clubs' future games; nil leaves the games of
	// imported days only (TeamReport.Schedule says so).
	Schedules planner.ScheduleSource
	// Projection is the config of the preseason projection the forecast
	// starts from.
	Projection projection.Config
}

// Week names a matchup by hand: the opponent and the week's first and last
// fantasy days, for a matchup whose week dates are not imported.
type Week struct {
	OpponentTeamID int
	Start, End     time.Time
}

// Request names one team of an imported league, the clock, and the
// forecast's draws and seed.
type Request struct {
	Season, LeagueID, TeamID int
	Now                      time.Time
	// Week, when set, replaces the imported matchup covering the day.
	Week  *Week
	Draws int
	Seed  uint64
}

// Odds loads the team's matchup covering the current fantasy day and
// simulates the rest of its week. A league that is not scored by
// head-to-head categories fails with ErrUnsupportedFormat.
func (s Service) Odds(ctx context.Context, req Request) (Report, error) {
	c, report, err := s.prepare(ctx, req)
	if err != nil {
		return Report{}, err
	}
	in, _, err := s.load(ctx, c, req, &report, nil)
	if err != nil {
		return Report{}, err
	}
	if report.Odds, err = Simulate(in); err != nil {
		return Report{}, err
	}
	report.Warnings = report.warnings()
	return report, nil
}

// prepare validates the request and reads the league's rules and the
// matchup's week.
func (s Service) prepare(ctx context.Context, req Request) (planner.Constraints, Report, error) {
	if err := validateRequest(req); err != nil {
		return planner.Constraints{}, Report{}, err
	}
	snapshot, err := draft.LoadRulesSnapshot(ctx, s.Queries, req.Season, req.LeagueID)
	if err != nil {
		return planner.Constraints{}, Report{}, err
	}
	c := planner.ConstraintsFor(snapshot)
	rules, err := RulesFor(c)
	if err != nil {
		return planner.Constraints{}, Report{}, err
	}
	report := Report{Season: req.Season, LeagueID: req.LeagueID, LeagueKey: rules.LeagueKey, Rules: rules,
		Now: req.Now, Today: c.FantasyDay(req.Now), Draws: req.Draws, Seed: req.Seed}
	if err := s.loadWeek(ctx, req, &report); err != nil {
		return planner.Constraints{}, Report{}, err
	}
	return c, report, nil
}

func validateRequest(req Request) error {
	switch {
	case req.Season <= 0 || req.LeagueID <= 0 || req.TeamID <= 0:
		return fmt.Errorf("%w: season, league and team are required", ErrInvalidRequest)
	case req.Now.IsZero():
		return fmt.Errorf("%w: no current time", ErrInvalidRequest)
	case req.Draws <= 0 || req.Draws > forecast.MaxDraws:
		return fmt.Errorf("%w: draws must be in [1, %d], got %d", ErrInvalidRequest, forecast.MaxDraws, req.Draws)
	}
	if w := req.Week; w != nil {
		switch {
		case w.OpponentTeamID <= 0 || w.OpponentTeamID == req.TeamID:
			return fmt.Errorf("%w: opponent %d", ErrInvalidRequest, w.OpponentTeamID)
		case w.Start.IsZero() || w.End.Before(w.Start):
			return fmt.Errorf("%w: week %s to %s", ErrInvalidRequest, w.Start.Format(time.DateOnly), w.End.Format(time.DateOnly))
		}
	}
	return nil
}

// loadWeek sets the matchup: the requested week, else the imported matchup
// of the team covering today.
func (s Service) loadWeek(ctx context.Context, req Request, report *Report) error {
	report.Teams[0].TeamID = req.TeamID
	if req.Week != nil {
		report.Teams[1].TeamID = req.Week.OpponentTeamID
		report.WeekStart, report.WeekEnd = truncateDay(req.Week.Start), truncateDay(req.Week.End)
		report.WeekSource = WeekRequested
		return nil
	}
	row, err := s.Queries.GetYahooTeamMatchupOnDate(ctx, sqlcdb.GetYahooTeamMatchupOnDateParams{
		LeagueID: int32(req.LeagueID), TeamID: int32(req.TeamID), OnDate: pgDate(report.Today),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("league %d team %d on %s: %w", req.LeagueID, req.TeamID, report.Today.Format(time.DateOnly), ErrNoMatchup)
	}
	if err != nil {
		return fmt.Errorf("load matchup of league %d team %d: %w", req.LeagueID, req.TeamID, err)
	}
	report.Week = int(row.Week)
	report.Teams[1].TeamID = int(row.Team1ID)
	if int(row.Team1ID) == req.TeamID {
		report.Teams[1].TeamID = int(row.Team2ID)
	}
	report.WeekStart, report.WeekEnd = row.WeekStart.Time, row.WeekEnd.Time
	report.WeekSource = WeekImported
	return nil
}

func truncateDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: truncateDay(t), Valid: true}
}
