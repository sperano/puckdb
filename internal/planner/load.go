package planner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ErrNoRoster means the team has no imported roster on or before the
// window's first day.
var ErrNoRoster = errors.New("no imported roster")

// playableScheduleStates are the game schedule states of a game that is
// still to be, or was, played.
var playableScheduleStates = []sqlcdb.GameScheduleState{
	sqlcdb.GameScheduleStateOK, sqlcdb.GameScheduleStateTBD, sqlcdb.GameScheduleStateCOMPLETED,
}

// Queries is the database access LoadTeamWeek needs.
type Queries interface {
	draft.Queries
	GetYahooTeam(ctx context.Context, arg sqlcdb.GetYahooTeamParams) (sqlcdb.YahooTeam, error)
	GetLatestYahooTeamRosterDateOnOrBefore(ctx context.Context, arg sqlcdb.GetLatestYahooTeamRosterDateOnOrBeforeParams) (pgtype.Date, error)
	GetYahooTeamRoster(ctx context.Context, arg sqlcdb.GetYahooTeamRosterParams) ([]sqlcdb.YahooTeamRoster, error)
	ListPlannerPlayerClubs(ctx context.Context, yahooPlayerIDs []int64) ([]sqlcdb.ListPlannerPlayerClubsRow, error)
	ListPlannerTeamGames(ctx context.Context, arg sqlcdb.ListPlannerTeamGamesParams) ([]sqlcdb.ListPlannerTeamGamesRow, error)
	GetSeasonTeams(ctx context.Context, season int32) ([]sqlcdb.SeasonTeam, error)
	CountYahooTeamAddsSince(ctx context.Context, arg sqlcdb.CountYahooTeamAddsSinceParams) (int32, error)
}

// TeamWeekRequest names one team of an imported league and a window.
type TeamWeekRequest struct {
	Season, LeagueID, TeamID int
	// From and To are the window's first and last fantasy days.
	From, To time.Time
	Now      time.Time
	// ExtraClubs are NHL clubs whose window games are loaded besides the
	// roster's: the clubs of the players the caller may add.
	ExtraClubs []int64
}

// TeamWeek is what the database holds for planning one team's window.
type TeamWeek struct {
	Constraints Constraints
	// RosterDate is the date of the imported roster the input uses, the
	// latest on or before From; an earlier date means slots and statuses
	// may have changed since.
	RosterDate time.Time
	// Input holds the roster and games; pending claims are not imported
	// (Yahoo shows them only to the team), so the caller adds them.
	Input StartsInput
	// Schedule says where the games came from: the clubs' cached schedules
	// and the imported days.
	Schedule ScheduleCoverage
	// SeasonAdds is Yahoo's season move count of the team; WeekAdds counts
	// its free-agent and waiver adds since WeekStart.
	SeasonAdds int
	WeekAdds   int
	// WeekStart is the Monday fantasy day on or before From.
	WeekStart time.Time
	Budget    AddBudget
}

// LoadTeamWeek reads one team's constraints, roster, games and adds for a
// window. The games are the roster clubs' and req.ExtraClubs' games in the
// cached schedules (mergeGames), so a window past the last imported day has
// them too. A
// league whose rules block planning still loads, so the caller can show the
// issues; AvailableStarts refuses it.
func LoadTeamWeek(ctx context.Context, q Queries, schedules ScheduleSource, req TeamWeekRequest) (TeamWeek, error) {
	snapshot, err := draft.LoadRulesSnapshot(ctx, q, req.Season, req.LeagueID)
	if err != nil {
		return TeamWeek{}, err
	}
	week := TeamWeek{Constraints: ConstraintsFor(snapshot), WeekStart: weekStart(req.From)}
	week.Input = StartsInput{From: truncateDay(req.From), To: truncateDay(req.To), Now: req.Now}
	if week.RosterDate, week.Input.Roster, err = loadRoster(ctx, q, req); err != nil {
		return TeamWeek{}, err
	}
	if week.Input.Games, week.Schedule, err = loadGames(ctx, q, schedules, week.Constraints, req.Season, week.Input, req.ExtraClubs); err != nil {
		return TeamWeek{}, err
	}
	if err := week.loadAdds(ctx, q, req); err != nil {
		return TeamWeek{}, err
	}
	week.Budget = week.Constraints.RemainingAdds(week.SeasonAdds, week.WeekAdds)
	return week, nil
}

func loadRoster(ctx context.Context, q Queries, req TeamWeekRequest) (time.Time, []RosterPlayer, error) {
	date, err := q.GetLatestYahooTeamRosterDateOnOrBefore(ctx, sqlcdb.GetLatestYahooTeamRosterDateOnOrBeforeParams{
		LeagueID: int32(req.LeagueID), TeamID: int32(req.TeamID), OnOrBefore: pgDate(req.From),
	})
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("find roster date of league %d team %d: %w", req.LeagueID, req.TeamID, err)
	}
	if !date.Valid {
		return time.Time{}, nil, fmt.Errorf("league %d team %d on or before %s: %w",
			req.LeagueID, req.TeamID, truncateDay(req.From).Format(time.DateOnly), ErrNoRoster)
	}
	rows, err := q.GetYahooTeamRoster(ctx, sqlcdb.GetYahooTeamRosterParams{
		LeagueID: int32(req.LeagueID), TeamID: int32(req.TeamID), Date: date,
	})
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("load roster of league %d team %d: %w", req.LeagueID, req.TeamID, err)
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, int64(row.PlayerID))
	}
	clubs, err := q.ListPlannerPlayerClubs(ctx, ids)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("load NHL clubs of league %d team %d: %w", req.LeagueID, req.TeamID, err)
	}
	return date.Time, rosterPlayers(rows, clubs), nil
}

func rosterPlayers(rows []sqlcdb.YahooTeamRoster, clubs []sqlcdb.ListPlannerPlayerClubsRow) []RosterPlayer {
	clubOf := make(map[int32]int64, len(clubs))
	for _, club := range clubs {
		clubOf[club.YahooPlayerID] = club.NHLTeamID
	}
	players := make([]RosterPlayer, 0, len(rows))
	for _, row := range rows {
		players = append(players, RosterPlayer{
			YahooPlayerID: int(row.PlayerID), EligiblePositions: row.EligiblePositions,
			Slot: row.SelectedPosition, Availability: rosterAvailability(row), NHLTeamID: clubOf[row.PlayerID],
		})
	}
	return players
}

// rosterAvailability reads a roster row's status: a row without eligible
// positions came from a roster file without player details, so its NULL
// status says nothing; with details, a NULL status means none.
func rosterAvailability(row sqlcdb.YahooTeamRoster) Availability {
	return AvailabilityFromYahoo(row.PlayerStatus.String, row.PlayerStatus.Valid || len(row.EligiblePositions) > 0)
}

func loadGames(ctx context.Context, q Queries, schedules ScheduleSource, c Constraints, season int, in StartsInput, extra []int64) ([]Game, ScheduleCoverage, error) {
	var teams []int64
	for _, player := range in.Roster {
		teams = append(teams, player.NHLTeamID)
	}
	return LoadGames(ctx, q, schedules, c, season, append(teams, extra...), in.From, in.To)
}

// ScheduleQueries is the database access LoadGames needs.
type ScheduleQueries interface {
	GameQueries
	GetSeasonTeams(ctx context.Context, season int32) ([]sqlcdb.SeasonTeam, error)
}

// LoadGames returns the games of the listed NHL clubs (0 and repeats
// ignored) whose NHL date is from from to to: the clubs' cached schedules
// merged with the imported games no schedule lists (mergeGames), and which
// clubs' games came from a schedule.
func LoadGames(ctx context.Context, q ScheduleQueries, schedules ScheduleSource, c Constraints, season int, clubs []int64, from, to time.Time) ([]Game, ScheduleCoverage, error) {
	var teams []int64
	for _, team := range clubs {
		if team != 0 && !slices.Contains(teams, team) {
			teams = append(teams, team)
		}
	}
	if len(teams) == 0 {
		return nil, ScheduleCoverage{}, nil
	}
	imported, err := loadImportedGames(ctx, q, c, teams, from, to)
	if err != nil {
		return nil, ScheduleCoverage{}, err
	}
	scheduled, coverage, err := loadSchedules(ctx, q, schedules, season, teams)
	if err != nil {
		return nil, ScheduleCoverage{}, err
	}
	return mergeGames(c, from, to, imported, scheduled), coverage, nil
}

// GameQueries is the database access LoadClubGames needs.
type GameQueries interface {
	ListPlannerTeamGames(ctx context.Context, arg sqlcdb.ListPlannerTeamGamesParams) ([]sqlcdb.ListPlannerTeamGamesRow, error)
}

// LoadClubGames reads the imported regular-season games (the games table,
// not the cached schedules) of the listed NHL clubs whose NHL game date is
// from from to to, each placed on its fantasy day.
func LoadClubGames(ctx context.Context, q GameQueries, c Constraints, teams []int64, from, to time.Time) ([]Game, error) {
	if len(teams) == 0 {
		return nil, nil
	}
	imported, err := loadImportedGames(ctx, q, c, teams, from, to)
	if err != nil {
		return nil, err
	}
	games := make([]Game, 0, len(imported))
	for _, game := range imported {
		games = append(games, game.Game)
	}
	return games, nil
}

func loadImportedGames(ctx context.Context, q GameQueries, c Constraints, teams []int64, from, to time.Time) ([]importedGame, error) {
	rows, err := q.ListPlannerTeamGames(ctx, sqlcdb.ListPlannerTeamGamesParams{
		TeamIds: teams, FromDate: pgDate(from), ToDate: pgDate(to),
	})
	if err != nil {
		return nil, fmt.Errorf("load games %s to %s: %w", from.Format(time.DateOnly), to.Format(time.DateOnly), err)
	}
	games := make([]importedGame, 0, len(rows))
	for _, row := range rows {
		game := Game{
			ID: row.ID, HomeTeamID: row.HomeTeamID, AwayTeamID: row.AwayTeamID, Day: row.GameDate.Time,
			Playable: slices.Contains(playableScheduleStates, row.GameScheduleState),
		}
		if row.StartTimeUTC.Valid {
			game.Start = row.StartTimeUTC.Time
			game.Day = c.FantasyDay(game.Start)
		}
		games = append(games, importedGame{Game: game, Date: truncateDay(row.GameDate.Time)})
	}
	return games, nil
}

func (w *TeamWeek) loadAdds(ctx context.Context, q Queries, req TeamWeekRequest) error {
	team, err := q.GetYahooTeam(ctx, sqlcdb.GetYahooTeamParams{LeagueID: int32(req.LeagueID), ID: int32(req.TeamID)})
	if err != nil {
		return fmt.Errorf("load league %d team %d: %w", req.LeagueID, req.TeamID, err)
	}
	w.SeasonAdds = int(team.NumberOfMoves)
	weekStartAt := time.Date(w.WeekStart.Year(), w.WeekStart.Month(), w.WeekStart.Day(), 0, 0, 0, 0, w.Constraints.DayZone)
	adds, err := q.CountYahooTeamAddsSince(ctx, sqlcdb.CountYahooTeamAddsSinceParams{
		LeagueID: int32(req.LeagueID), TeamKey: team.TeamKey, SinceUnix: weekStartAt.Unix(),
	})
	if err != nil {
		return fmt.Errorf("count week adds of league %d team %d: %w", req.LeagueID, req.TeamID, err)
	}
	w.WeekAdds = int(adds)
	return nil
}

// weekStart is the Monday on or before day: Yahoo's NHL fantasy weeks run
// Monday to Sunday.
func weekStart(day time.Time) time.Time {
	day = truncateDay(day)
	sinceMonday := (int(day.Weekday()) - int(time.Monday) + daysPerWeek) % daysPerWeek
	return day.AddDate(0, 0, -sinceMonday)
}

const daysPerWeek = 7

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: truncateDay(t), Valid: true}
}
